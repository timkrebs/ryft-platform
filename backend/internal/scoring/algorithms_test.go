package scoring

import (
	"math"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

func f(v float64) *float64 { return &v }
func i(v int) *int         { return &v }

func lnBase(vals ...float64) Baseline {
	out := make([]float64, len(vals))
	for k, v := range vals {
		out[k] = math.Log(v)
	}
	return NewBaseline(out, fallbackSDlnHRV)
}

func TestRecoveryAtBaselineIsMid(t *testing.T) {
	hist := []float64{48, 50, 52, 49, 51, 50, 50, 49, 51, 50}
	r := Recovery(RecoveryInputs{
		HRVms: f(50), LnHRVBase: lnBase(hist...),
		RHR: f(50), RHRBase: NewBaseline([]float64{49, 50, 51, 50, 50, 49, 51, 50, 50, 50}, fallbackSDRHR),
		SleepPerformance: i(50),
	})
	if r.Score < 45 || r.Score > 55 {
		t.Fatalf("at-baseline recovery should be ~50, got %d (%v)", r.Score, r.Components)
	}
	if r.Calibrating {
		t.Fatal("10 days of history should not be calibrating")
	}
}

func TestRecoveryRespondsToHRV(t *testing.T) {
	hist := []float64{48, 50, 52, 49, 51, 50, 50, 49, 51, 50}
	base := RecoveryInputs{LnHRVBase: lnBase(hist...), RHR: f(50),
		RHRBase: NewBaseline([]float64{49, 50, 51, 50, 50, 49, 51, 50, 50, 50}, fallbackSDRHR), SleepPerformance: i(85)}

	high := base
	high.HRVms = f(65)
	low := base
	low.HRVms = f(35)
	if Recovery(high).Score <= Recovery(low).Score {
		t.Fatalf("higher HRV must yield higher recovery: high=%d low=%d", Recovery(high).Score, Recovery(low).Score)
	}
	if Recovery(high).Score < 70 {
		t.Fatalf("HRV 30%% above baseline + good sleep should be green, got %d", Recovery(high).Score)
	}
	if Recovery(low).Score > 40 {
		t.Fatalf("HRV 30%% below baseline should be red, got %d", Recovery(low).Score)
	}
}

func TestRecoveryCalibratingWithShortHistory(t *testing.T) {
	r := Recovery(RecoveryInputs{HRVms: f(50), LnHRVBase: lnBase(50, 51), RHR: f(50),
		RHRBase: NewBaseline([]float64{50, 51}, fallbackSDRHR)})
	if !r.Calibrating {
		t.Fatal("2 days of history must be calibrating")
	}
}

func TestRecoveryNoData(t *testing.T) {
	if s := Recovery(RecoveryInputs{}).Score; s != 0 {
		t.Fatalf("no inputs should give 0, got %d", s)
	}
}

func hrSeries(start time.Time, mins int, bpm float64) []HRPoint {
	pts := make([]HRPoint, 0, mins)
	for m := 0; m <= mins; m++ {
		pts = append(pts, HRPoint{T: start.Add(time.Duration(m) * time.Minute), BPM: bpm})
	}
	return pts
}

func TestStrainScale(t *testing.T) {
	start := time.Date(2026, 10, 18, 8, 0, 0, 0, time.UTC)
	const rhr, maxHR = 50.0, 190.0

	rest := Strain(hrSeries(start, 600, 60), rhr, maxHR, ptrTo("male"))  // 10h at ~7% HRR
	tempo := Strain(hrSeries(start, 60, 155), rhr, maxHR, ptrTo("male")) // 60 min at 75% HRR
	race := Strain(hrSeries(start, 120, 170), rhr, maxHR, ptrTo("male")) // 2h at 86% HRR

	if rest.Score > 0.5 {
		t.Fatalf("sitting all day should be ~0 strain, got %.1f", rest.Score)
	}
	walk := Strain(hrSeries(start, 60, 100), rhr, maxHR, ptrTo("male")) // 60-min brisk walk at ~36% HRR
	if walk.Score < 1 || walk.Score > 4 {
		t.Fatalf("an hour's walk should register as light strain, got %.1f", walk.Score)
	}
	if tempo.Score < 12 || tempo.Score > 16 {
		t.Fatalf("60-min tempo run should land around 14, got %.1f (TRIMP %.0f)", tempo.Score, tempo.TRIMP)
	}
	if race.Score < 18 || race.Score > 21 {
		t.Fatalf("2h race effort should be 18+, got %.1f", race.Score)
	}
	if race.ZoneMinutes[3] < 110 {
		t.Fatalf("race minutes should fall in zone 4 (80-90%%), got %v", race.ZoneMinutes)
	}
}

// TestStrainCalibrationSentences pins the calibration sentences of ARCHITECTURE.md → Strain and the science page
// ("sitting all day ≈ 0, an hour's brisk walk ≈ 2, a 60-min run at 75 % HRR ≈ 14, a two-hour race effort ≈ 20") to
// the exact values the production function gives today, plus the 5-minute gap credit (RFT-173, A-03, A-17).
// Resting HR 60, max HR 190 (reserve 130 bpm), one sample a minute; bpm = 60 + HRR · 130.
//   - sitting: 16 h at 70 bpm (HRR 0.077, below the 0.25 floor) → TRIMP 0 → 0.0
//   - walk: 60 min at 112 bpm (HRR 0.40) → i = 0.2, 60 · 0.2 · 0.64 · e^0.384 = 11.28 → 21(1 − e^(−11.29/80)) = 2.8
//     ("≈ 2" in the docs names no intensity; at 35 % HRR it is 1.7)
//   - run: 60 min at 157.5 bpm (HRR 0.75) → i = 0.667, 60 · 0.667 · 0.64 · e^1.28 = 92.07 → 14.4
//   - race: 120 min at 170.5 bpm (HRR 0.85) → i = 0.8, 120 · 0.8 · 0.64 · e^1.536 = 285.4 → 20.4
//   - gap: two samples 10 min apart at HRR 0.75 → the first is credited for min(10, 5) = 5 min, TRIMP 7.67 → 1.9
//     (the docs' "gaps > 5 min credit nothing" is A-03; the code credits up to 5 min of every gap, as intended)
func TestStrainCalibrationSentences(t *testing.T) {
	start := time.Date(2026, 10, 18, 8, 0, 0, 0, time.UTC)
	const rhr, maxHR = 60.0, 190.0
	bpm := func(hrr float64) float64 { return rhr + hrr*(maxHR-rhr) }
	cases := []struct {
		name    string
		pts     []HRPoint
		strain  float64
		minutes float64
	}{
		{"sitting all day", hrSeries(start, 16*60, bpm(0.077)), 0.0, 960},
		{"an hour's walk at 40 % HRR", hrSeries(start, 60, bpm(0.40)), 2.8, 60},
		{"a 60-min run at 75 % HRR", hrSeries(start, 60, bpm(0.75)), 14.4, 60},
		{"a two-hour race at 85 % HRR", hrSeries(start, 120, bpm(0.85)), 20.4, 120},
		{"two samples 10 min apart at 75 % HRR", []HRPoint{{start, bpm(0.75)}, {start.Add(10 * time.Minute), bpm(0.75)}}, 1.9, 5},
	}
	for _, c := range cases {
		r := Strain(c.pts, rhr, maxHR, ptrTo("male"))
		if r.Score != c.strain || math.Abs(r.Minutes-c.minutes) > 1e-9 {
			t.Errorf("%s: strain %.1f over %.1f min, want %.1f over %.0f min (TRIMP %.2f)", c.name, r.Score, r.Minutes, c.strain, c.minutes, r.TRIMP)
		}
	}
}

func TestStrainIgnoresGaps(t *testing.T) {
	start := time.Date(2026, 10, 18, 8, 0, 0, 0, time.UTC)
	pts := []HRPoint{{start, 160}, {start.Add(3 * time.Hour), 160}} // watch off for 3h
	r := Strain(pts, 50, 190, nil)
	if r.Minutes > 5 {
		t.Fatalf("a 3h gap must credit at most 5 min, credited %.1f", r.Minutes)
	}
}

func TestStrainFromAverageMatchesIntegration(t *testing.T) {
	start := time.Date(2026, 10, 18, 8, 0, 0, 0, time.UTC)
	integrated := Strain(hrSeries(start, 60, 155), 50, 190, nil).Score
	avg := StrainFromAverage(155, 50, 190, 60*time.Minute, nil)
	if math.Abs(integrated-avg) > 0.5 {
		t.Fatalf("average-based estimate %.1f should match integrated %.1f", avg, integrated)
	}
}

func TestSleepSummaryAndNeed(t *testing.T) {
	bed := time.Date(2026, 10, 17, 22, 30, 0, 0, time.UTC)
	segs := []model.SleepSegment{
		{Start: bed, End: bed.Add(8 * time.Hour), Stage: model.SleepInBed},
		{Start: bed.Add(10 * time.Minute), End: bed.Add(100 * time.Minute), Stage: model.SleepCore},
		{Start: bed.Add(100 * time.Minute), End: bed.Add(160 * time.Minute), Stage: model.SleepDeep},
		{Start: bed.Add(160 * time.Minute), End: bed.Add(170 * time.Minute), Stage: model.SleepAwake},
		{Start: bed.Add(170 * time.Minute), End: bed.Add(260 * time.Minute), Stage: model.SleepREM},
		{Start: bed.Add(260 * time.Minute), End: bed.Add(460 * time.Minute), Stage: model.SleepCore},
	}
	s := SummarizeSleep(segs)
	if s.AsleepMin != 440 || s.DeepMin != 60 || s.REMMin != 90 || s.AwakeMin != 10 || !s.HasStages {
		t.Fatalf("unexpected totals: %+v", s)
	}

	need := SleepNeed(460, 14, 40) // base 7h40, hard day yesterday, 40 min debt
	if need != 460+42+12 {
		t.Fatalf("need = %d", need)
	}
	if p := SleepPerformance(s.AsleepMin, need); p != 86 {
		t.Fatalf("performance = %d", p)
	}
	if d := SleepDebt([]int{480, 480, 480}, []int{420, 480, 400}); d != 60+0+39 {
		t.Fatalf("debt = %d", d)
	}
}

func TestSleepFallbackWithoutStages(t *testing.T) {
	bed := time.Date(2026, 10, 17, 22, 30, 0, 0, time.UTC)
	s := SummarizeSleep([]model.SleepSegment{{Start: bed, End: bed.Add(8 * time.Hour), Stage: model.SleepInBed}})
	if s.AsleepMin != 432 || s.HasStages {
		t.Fatalf("inbed-only should estimate 90%% asleep: %+v", s)
	}
}

func TestReadiness(t *testing.T) {
	// Brand board: recovery 82 % after a 87 % night and a moderate day → 84.
	if r := Readiness(82, 87, 12.4); r != 84 {
		t.Fatalf("brand-board readiness = %d, want 84", r)
	}
	cases := []struct {
		name       string
		rec, sleep int
		strain     float64
		want       int
	}{
		{"no penalty at strain 14", 40, 80, 14, 56},
		{"no penalty when recovery supports it", 60, 80, 21, 68},
		{"half penalty at strain 17.5", 40, 80, 17.5, 51},
		{"full penalty at strain 21", 40, 80, 21, 46},
		{"clamped at 1", 1, 0, 21, 1},
		{"clamped at 100", 100, 100, 0, 100},
	}
	for _, c := range cases {
		if got := Readiness(c.rec, c.sleep, c.strain); got != c.want {
			t.Errorf("%s: Readiness(%d, %d, %.1f) = %d, want %d", c.name, c.rec, c.sleep, c.strain, got, c.want)
		}
	}
}

func TestReadinessState(t *testing.T) {
	cases := []struct {
		readiness   *int
		calibrating bool
		want        string
	}{
		{i(67), false, model.StateBalanced},
		{i(66), false, model.StateStrained},
		{i(34), false, model.StateStrained},
		{i(33), false, model.StateDepleted},
		{i(90), true, model.StateCalibrating},
		{nil, false, model.StateCalibrating},
	}
	for _, c := range cases {
		if got := ReadinessState(c.readiness, c.calibrating); got != c.want {
			t.Errorf("ReadinessState(%v, %v) = %q, want %q", c.readiness, c.calibrating, got, c.want)
		}
	}
}

// TestSummarizeSleepInBedUnion pins InBedUnionMin (D339, review A2): RYFT Age reads an in-bed-only night as the union
// of its in-bed intervals, so overlapping records of one source count once. InBedMin, AsleepMin and every Sleep and
// Recovery total keep the sum (the other scores stay the same). 23:00–05:00 and 00:00–06:00 sum to 720 minutes but
// cover 23:00–06:00, 420; the asleep estimate stays 0.9 × 720 = 648. A disjoint pair (23:00–01:00, 02:00–06:00) is
// 120 + 240 = 360 both ways; a nested pair is the outer one; a night with stages has no in-bed records, so 0.
func TestSummarizeSleepInBedUnion(t *testing.T) {
	// at(h, m) is h:m on 2026-12-01; h ≥ 24 is the next morning.
	at := func(h, m int) time.Time { return time.Date(2026, 12, 1, h, m, 0, 0, time.UTC) }
	bed := func(from, to time.Time) model.SleepSegment {
		return model.SleepSegment{Start: from, End: to, Stage: model.SleepInBed, Source: "watch"}
	}
	for _, tc := range []struct {
		name                 string
		segments             []model.SleepSegment
		inBed, union, asleep int
	}{
		{"overlapping", []model.SleepSegment{bed(at(23, 0), at(29, 0)), bed(at(24, 0), at(30, 0))}, 720, 420, 648},
		{"overlapping, later first", []model.SleepSegment{bed(at(24, 0), at(30, 0)), bed(at(23, 0), at(29, 0))}, 720, 420, 648},
		{"disjoint", []model.SleepSegment{bed(at(23, 0), at(25, 0)), bed(at(26, 0), at(30, 0))}, 360, 360, 324},
		{"nested", []model.SleepSegment{bed(at(23, 0), at(30, 0)), bed(at(24, 0), at(25, 0))}, 480, 420, 432},
		{"touching", []model.SleepSegment{bed(at(23, 0), at(26, 0)), bed(at(26, 0), at(30, 0))}, 420, 420, 378},
		{"staged", []model.SleepSegment{{Start: at(23, 0), End: at(30, 0), Stage: model.SleepCore}}, 0, 0, 420},
		{"no night", nil, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sleep := SummarizeSleep(tc.segments)
			if sleep.InBedMin != tc.inBed || sleep.InBedUnionMin != tc.union || sleep.AsleepMin != tc.asleep {
				t.Fatalf("in bed %d, union %d, asleep %d; want %d, %d, %d",
					sleep.InBedMin, sleep.InBedUnionMin, sleep.AsleepMin, tc.inBed, tc.union, tc.asleep)
			}
			row := scoreRow(dayScore{loc: time.UTC, night: overnight{sleep: sleep}})
			got, present := row.Details["sleep_in_bed_union_min"]
			if present != sleep.InBedOnly || (present && got != tc.union) {
				t.Fatalf("sleep_in_bed_union_min = %v (present %t), want %d only on an in-bed-only night (%t)",
					got, present, tc.union, sleep.InBedOnly)
			}
		})
	}
}

func TestSummarizeSleepInBedOnly(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	end := start.Add(390 * time.Minute)
	bed := model.SleepSegment{Start: start, End: end, Stage: model.SleepInBed}
	for _, tc := range []struct {
		name      string
		segments  []model.SleepSegment
		asleep    int
		inBedOnly bool
	}{
		{"in bed only", []model.SleepSegment{bed}, 351, true},
		{"un-staged asleep", []model.SleepSegment{bed, {Start: start, End: end, Stage: model.SleepAsleep}}, 390, false},
		{"staged asleep", []model.SleepSegment{bed, {Start: start, End: end, Stage: model.SleepCore}}, 390, false},
		{"no night", nil, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sleep := SummarizeSleep(tc.segments)
			if sleep.AsleepMin != tc.asleep || sleep.InBedOnly != tc.inBedOnly {
				t.Fatalf("asleep=%d in-bed-only=%t, want %d and %t", sleep.AsleepMin, sleep.InBedOnly, tc.asleep, tc.inBedOnly)
			}
			row := scoreRow(dayScore{loc: time.UTC, night: overnight{sleep: sleep}})
			flag, present := row.Details["sleep_in_bed_only"]
			if present != tc.inBedOnly || (present && flag != true) {
				t.Fatalf("sleep_in_bed_only = %v, present=%t, want present=%t", flag, present, tc.inBedOnly)
			}
			if tc.inBedOnly && (row.Sleep.InBedMin == nil || *row.Sleep.InBedMin != 390 ||
				row.SleepActualMin == nil || *row.SleepActualMin != 351) {
				t.Fatal("the sleep columns must still store 390 min in bed and 351 min estimated asleep")
			}
		})
	}
}

func TestStrainSexCalibration(t *testing.T) {
	start := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	const rhr, maxHR, runBPM = 60, 190, 157.5
	cases := []struct {
		name                          string
		sex                           *string
		trimp                         float64
		sitting, walk, run, race, gap float64
		rated                         float64
	}{
		{"male", ptrTo("male"), 92.07, 0, 2.8, 14.4, 20.4, 1.9, 115.1},
		{"female", ptrTo("female"), 104.73, 0, 3.5, 15.3, 20.6, 2.2, 128.8},
		{"unspecified", ptrTo("unspecified"), 99.27, 0, 3.1, 14.9, 20.5, 2.1, 123.1},
		{"absent", nil, 99.27, 0, 3.1, 14.9, 20.5, 2.1, 123.1},
		{"other", ptrTo("other"), 99.27, 0, 3.1, 14.9, 20.5, 2.1, 123.1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := Strain(hrSeries(start, 60, runBPM), rhr, maxHR, tc.sex)
			avg := LoadFromAverage(runBPM, rhr, maxHR, time.Hour, tc.sex)
			for _, load := range []StrainResult{run, avg} {
				if math.Round(load.TRIMP*100)/100 != tc.trimp || load.Score != tc.run || load.Minutes != 60 {
					t.Errorf("run TRIMP/strain/minutes = %.2f/%.1f/%.0f, want %.2f/%.1f/60",
						load.TRIMP, load.Score, load.Minutes, tc.trimp, tc.run)
				}
			}
			for _, cal := range []struct {
				name   string
				points []HRPoint
				want   float64
			}{
				{"sitting", hrSeries(start, 16*60, 70), tc.sitting},
				{"walk", hrSeries(start, 60, 112), tc.walk},
				{"race", hrSeries(start, 120, 170.5), tc.race},
				{"gap", []HRPoint{{start, runBPM}, {start.Add(10 * time.Minute), runBPM}}, tc.gap},
			} {
				if got := Strain(cal.points, rhr, maxHR, tc.sex).Score; got != cal.want {
					t.Errorf("%s strain = %.1f, want %.1f", cal.name, got, cal.want)
				}
			}
			if got := math.Round(RatedWorkoutTRIMP(60, 8, tc.sex)*10) / 10; got != tc.rated {
				t.Errorf("60-minute RPE 8 TRIMP = %.1f, want %.1f", got, tc.rated)
			}
		})
	}
}
