package scoring

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Model 2026.12.5 (D257, D468 step 4): the selection rule of chooseHRV, pinned case by case, and its effect against
// model 2026.12.4 on synthetic accounts. No database: the PostgreSQL cases are in night_metric_test.go and
// cmd/ingest/overnight_metric_db_test.go. `go test -v -run TestOvernightMetricEffect` prints the tables the PR reports.

func hrvDays(sdnn, rmssd, legacy int) []store.History {
	var out []store.History
	v := 50.0
	for range sdnn {
		out = append(out, store.History{HRV: &v, HRVMetric: model.HRVSDNN})
	}
	for range rmssd {
		out = append(out, store.History{HRV: &v, HRVMetric: model.HRVRMSSD})
	}
	for range legacy {
		out = append(out, store.History{HRV: &v}) // a row scored before the label: SDNN
	}
	return out
}

func choose(sdnn, rmssd []model.Sample, hist []store.History) overnight {
	var n overnight
	n.chooseHRV(sdnn, rmssd, hist)
	return n
}

var (
	ruleNight = time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC)
	ruleSDNN  = []model.Sample{{Type: model.SampleHRVSDNN, Source: effectWatch, Start: ruleNight.Add(time.Hour), End: ruleNight.Add(time.Hour), Value: 42}}
	ruleRMSSD = []model.Sample{{Type: model.SampleHRVRMSSD, Source: effectGarmin, Start: ruleNight, End: ruleNight.Add(8 * time.Hour), Value: 61}}
)

// The rule: one available method wins by itself; with both, the method scored on more days of the 30 calendar
// days before (ScoreHistory's window) wins, and RMSSD on a tie; a row without a label counts as SDNN; a row
// without an HRV counts for neither.
func TestOvernightMetricSelectionRule(t *testing.T) {
	zero := 0.0
	for _, c := range []struct {
		name        string
		sdnn, rmssd []model.Sample
		hist        []store.History
		want        string
		value       float64
	}{
		{"both, SDNN scored more often", ruleSDNN, ruleRMSSD, hrvDays(5, 3, 0), model.HRVSDNN, 42},
		{"both, RMSSD scored more often", ruleSDNN, ruleRMSSD, hrvDays(2, 4, 0), model.HRVRMSSD, 61},
		{"both, tie: RMSSD", ruleSDNN, ruleRMSSD, hrvDays(3, 3, 0), model.HRVRMSSD, 61},
		{"both, no history: a tie at zero, RMSSD", ruleSDNN, ruleRMSSD, nil, model.HRVRMSSD, 61},
		{"both, unlabelled rows are SDNN", ruleSDNN, ruleRMSSD, hrvDays(0, 2, 3), model.HRVSDNN, 42},
		{"both, rows without HRV count for neither", ruleSDNN, ruleRMSSD,
			append(hrvDays(0, 1, 0), store.History{}, store.History{HRV: &zero}, store.History{HRV: &zero, HRVMetric: model.HRVSDNN}),
			model.HRVRMSSD, 61},
		{"SDNN alone wins against an RMSSD history", ruleSDNN, nil, hrvDays(0, 9, 0), model.HRVSDNN, 42},
		{"RMSSD alone wins against an SDNN history", nil, ruleRMSSD, hrvDays(9, 0, 0), model.HRVRMSSD, 61},
	} {
		n := choose(c.sdnn, c.rmssd, c.hist)
		if n.hrvMetric != c.want || n.hrv == nil || *n.hrv != c.value {
			t.Errorf("%s: %s %v, want %s %v", c.name, n.hrvMetric, n.hrv, c.want, c.value)
		}
	}
}

// A missing night: no HRV, never a zero, and the calibration keeps the newest scored method (hist is newest first).
func TestOvernightMetricMissingNight(t *testing.T) {
	v := 50.0
	for _, c := range []struct {
		name string
		hist []store.History
		want string
	}{
		{"no history", nil, model.HRVSDNN},
		{"newest RMSSD, more SDNN before", append([]store.History{{}, {HRV: &v, HRVMetric: model.HRVRMSSD}}, hrvDays(5, 0, 0)...), model.HRVRMSSD},
		{"newest SDNN, more RMSSD before", append(hrvDays(1, 0, 0), hrvDays(0, 5, 0)...), model.HRVSDNN},
		{"newest unlabelled", append(hrvDays(0, 0, 1), hrvDays(0, 5, 0)...), model.HRVSDNN},
	} {
		n := choose(nil, nil, c.hist)
		if n.hrv != nil || n.hrvMetric != c.want {
			t.Errorf("%s: %v %s, want no HRV and %s", c.name, n.hrv, n.hrvMetric, c.want)
		}
	}
	// A night of only zero readings is a missing night too.
	if n := choose([]model.Sample{{Source: effectWatch, Value: 0}}, []model.Sample{{Source: effectGarmin, Start: ruleNight, End: ruleNight.Add(time.Hour)}}, nil); n.hrv != nil {
		t.Fatalf("zero readings gave %v", *n.hrv)
	}
}

// The nightly mean and the 5-minute points never count twice: a direct Garmin night is its summary alone, whatever
// the points say and however many there are; points without their summary (it arrives later) are no reading.
func TestOvernightMetricSummaryAndPointsCountOnce(t *testing.T) {
	points := func(n int, v float64) []model.Sample {
		var out []model.Sample
		for i := range n {
			at := ruleNight.Add(time.Duration(5*i) * time.Minute)
			out = append(out, model.Sample{Type: model.SampleHRVRMSSD, Source: effectGarmin, Start: at, End: at, Value: v})
		}
		return out
	}
	garmin := effectGarmin
	for _, count := range []int{1, 96, 599} {
		n := choose(nil, append(slices.Clone(ruleRMSSD), points(count, 120)...), nil)
		if n.hrv == nil || *n.hrv != 61 {
			t.Fatalf("%d points moved the summary: %v", count, n.hrv)
		}
		n.sleepSource = &garmin
		n.chooseHRV(nil, append(points(count, 120), ruleRMSSD...), nil)
		if n.hrv == nil || *n.hrv != 61 {
			t.Fatalf("%d points moved the summary with Garmin's night: %v", count, n.hrv)
		}
	}
	// Late delivery: the points first, then the summary.
	if n := choose(nil, points(96, 70), hrvDays(0, 3, 0)); n.hrv != nil || n.hrvMetric != model.HRVRMSSD {
		t.Fatalf("points alone gave %v %s", n.hrv, n.hrvMetric)
	}
	// Garmin's points never outvote another device either: the summary is one reading of its source.
	other := []model.Sample{{Type: model.SampleHRVRMSSD, Source: "Oura", Start: ruleNight, End: ruleNight.Add(7 * time.Hour), Value: 48}}
	other = append(other, model.Sample{Type: model.SampleHRVRMSSD, Source: "Oura", Start: ruleNight.Add(time.Hour), End: ruleNight.Add(8 * time.Hour), Value: 52})
	if n := choose(nil, append(append(slices.Clone(ruleRMSSD), points(96, 120)...), other...), nil); n.hrv == nil || *n.hrv != 50 {
		t.Fatalf("Garmin's points voted for its summary: %v", n.hrv)
	}
	// Instants from any other source are readings (an hrv_rmssd sample from POST /v1/sync).
	at := ruleNight.Add(2 * time.Hour)
	synced := []model.Sample{{Type: model.SampleHRVRMSSD, Source: "Polar", Start: at, End: at, Value: 30}, {Type: model.SampleHRVRMSSD, Source: "Polar", Start: at.Add(time.Hour), End: at.Add(time.Hour), Value: 40}}
	if n := choose(nil, synced, nil); n.hrv == nil || *n.hrv != 35 || n.hrvMetric != model.HRVRMSSD {
		t.Fatalf("synced RMSSD instants: %v", n.hrv)
	}
}

// Overlapping sources: within a method, the night's sleep source wins, then the source with more readings (the
// existing overnightMean rule); the two methods never average with each other.
func TestOvernightMetricOverlappingSources(t *testing.T) {
	oura := []model.Sample{{Type: model.SampleHRVRMSSD, Source: "Oura", Start: ruleNight.Add(30 * time.Minute), End: ruleNight.Add(7 * time.Hour), Value: 48}}
	for _, c := range []struct {
		source string
		want   float64
	}{{effectGarmin, 61}, {"Oura", 48}} {
		src := c.source
		n := overnight{sleepSource: &src}
		n.chooseHRV(ruleSDNN, append(slices.Clone(ruleRMSSD), oura...), nil)
		if n.hrv == nil || *n.hrv != c.want || n.hrvMetric != model.HRVRMSSD {
			t.Errorf("sleep source %s: %v %s, want %v", c.source, n.hrv, n.hrvMetric, c.want)
		}
	}
	n := choose(ruleSDNN, ruleRMSSD, hrvDays(4, 0, 0))
	if n.hrv == nil || *n.hrv != 42 {
		t.Fatalf("SDNN night averaged with RMSSD: %v", n.hrv)
	}
}

// Different start times: the summary counts for the night it overlaps when it starts inside the overnight window
// (from an hour before the night's sleep starts to two hours after it ends, overnightWindow), as every HRV sample
// does; SamplesBetween selects by start. A summary that starts more than an hour before the sleep is not that night's.
func TestOvernightMetricDifferentStartTimes(t *testing.T) {
	const k = 20
	d := scoringDayOffset(effectFirst, k)
	bed, wake := garminBedWake(k)
	for _, c := range []struct {
		name  string
		start time.Time
		found bool
	}{
		{"with the sleep", bed, true},
		{"45 minutes before the sleep", bed.Add(-45 * time.Minute), true},
		{"3 hours after the sleep starts", bed.Add(3 * time.Hour), true},
		{"75 minutes before the sleep", bed.Add(-75 * time.Minute), false},
	} {
		a := &effectAccount{sleep: garminNight(effectGarmin, k),
			samples: []model.Sample{{Type: model.SampleHRVRMSSD, Source: effectGarmin, Start: c.start, End: wake, Value: 57, Unit: "ms"}}}
		n := a.night(d, nil)
		if (n.hrv != nil) != c.found || c.found && *n.hrv != 57 {
			t.Errorf("%s: %v, want found=%v", c.name, n.hrv, c.found)
		}
	}
	// Two devices whose nights start at different times: the watch's SDNN and Garmin's RMSSD both lie in the night
	// of the winning sleep, and the rule (not the clock) picks the method.
	a := hkAccount().withGarminNights(effectGarmin).withGarminHRV()
	hist := hrvDays(6, 0, 0)
	if n := a.night(d, hist); n.hrvMetric != model.HRVSDNN || n.hrv == nil {
		t.Fatalf("SDNN history: %v %s", n.hrv, n.hrvMetric)
	}
	if n := a.night(d, nil); n.hrvMetric != model.HRVRMSSD || n.hrv == nil || *n.hrv != float64(55+(k*7)%13-6) {
		t.Fatalf("no history: %v %s", n.hrv, n.hrvMetric)
	}
}

// Separate baselines: only the night's method feeds the log-HRV baseline and baseline_hrv_days; unlabelled rows are
// SDNN; the RHR baseline never depends on the method.
func TestOvernightMetricSeparateBaselines(t *testing.T) {
	d := scoringDayOffset(effectFirst, 20)
	sd, rm, rhr := 40.0, 80.0, 55.0
	var hist []store.History
	for i := range 12 {
		h := store.History{Day: scoringDayOffset(d, -1-i).Format(dayLayout), RHR: &rhr, HasData: true}
		switch i % 3 {
		case 0:
			h.HRV, h.HRVMetric = &rm, model.HRVRMSSD
		case 1:
			h.HRV, h.HRVMetric = &sd, model.HRVSDNN
		default:
			h.HRV = &sd // unlabelled
		}
		hist = append(hist, h)
	}
	s, r := metricBaselines(hist, SleepTotals{}, d, model.HRVSDNN), metricBaselines(hist, SleepTotals{}, d, model.HRVRMSSD)
	if len(s.lnHRV) != 8 || len(r.lnHRV) != 4 {
		t.Fatalf("SDNN %d days, RMSSD %d days; want 8 and 4", len(s.lnHRV), len(r.lnHRV))
	}
	for _, x := range s.lnHRV {
		if x != math.Log(sd) {
			t.Fatal("an RMSSD value in the SDNN baseline")
		}
	}
	for _, x := range r.lnHRV {
		if x != math.Log(rm) {
			t.Fatal("an SDNN value in the RMSSD baseline")
		}
	}
	if !reflect.DeepEqual(s.rhrBase, r.rhrBase) || !reflect.DeepEqual(s.respBase, r.respBase) {
		t.Fatal("the RHR or breathing baseline moved with the HRV method")
	}
	if b := baselines(hist, SleepTotals{}, d); !reflect.DeepEqual(b, s) {
		t.Fatal("baselines must be the SDNN baseline (rows scored before the label)")
	}
}

// ---- the effect, model 2026.12.4 → 2026.12.5 ----------------------------------------------------------------

func (a *effectAccount) asModel(legacy bool) *effectAccount {
	return &effectAccount{sleep: slices.Clone(a.sleep), samples: slices.Clone(a.samples), legacy: legacy}
}

// garminHRVFrom: push.go's hrv rows for the nights from day `from`.
func (a *effectAccount) garminHRVFrom(from int) *effectAccount {
	b := a.asModel(a.legacy)
	for k := from; k < effectDays; k++ {
		bed, wake := garminBedWake(k)
		avg := float64(55 + (k*7)%13 - 6)
		b.samples = append(b.samples, model.Sample{Type: model.SampleHRVRMSSD, Start: bed, End: wake, Value: avg, Unit: "ms", Source: effectGarmin})
		for i, at := 0, bed; !at.After(wake); i, at = i+1, at.Add(5*time.Minute) {
			b.samples = append(b.samples, model.Sample{Type: model.SampleHRVRMSSD, Start: at, End: at, Value: avg + float64((i*7)%11-5), Unit: "ms", Source: effectGarmin})
		}
	}
	return b
}

// garminOnlyAccount: a Garmin wearer connected directly from day 0, nights and HRV, nothing through Apple Health.
func garminOnlyAccount() *effectAccount {
	a := &effectAccount{}
	for k := range effectDays {
		a.sleep = append(a.sleep, garminNight(effectGarmin, k)...)
	}
	return a.garminHRVFrom(0)
}

// switchAccount: the Apple Watch until day 13, then a Garmin connected directly and the watch left in the drawer.
func switchAccount() *effectAccount {
	hk := hkAccount()
	a := &effectAccount{}
	for _, s := range hk.sleep {
		if s.End.Before(scoringDayOffset(effectFirst, effectFromDay)) {
			a.sleep = append(a.sleep, s)
		}
	}
	for _, x := range hk.samples {
		if x.Start.Before(scoringDayOffset(effectFirst, effectFromDay-1).Add(20 * time.Hour)) {
			a.samples = append(a.samples, x)
		}
	}
	for k := effectFromDay; k < effectDays; k++ {
		a.sleep = append(a.sleep, garminNight(effectGarmin, k)...)
	}
	return a.garminHRVFrom(effectFromDay)
}

// hrvTrend is Store.hrvTrend over rows (a 30-day range holds all 28): model 2026.12.4 charted every hrv_ms, model
// 2026.12.5 the days of the newest measured day's method.
func hrvTrend(rows []store.ScoreRow, legacy bool) map[string]float64 {
	method := ""
	for i := len(rows) - 1; i >= 0 && !legacy; i-- {
		if rows[i].HRVms != nil {
			method = model.HRVSDNN
			if rows[i].Coverage != nil {
				method = rows[i].Coverage.HRVMetric
			}
			break
		}
	}
	out := map[string]float64{}
	for _, r := range rows {
		if r.HRVms == nil {
			continue
		}
		m := model.HRVSDNN
		if r.Coverage != nil {
			m = r.Coverage.HRVMetric
		}
		if legacy || m == method {
			out[r.Day] = *r.HRVms
		}
	}
	return out
}

func trendLine(old, new map[string]float64) string {
	var moved, dev, maxDev float64
	var added, gone int
	for day, v := range old {
		w, ok := new[day]
		switch {
		case !ok:
			gone++
		case w != v:
			moved++
			dev += math.Abs(w - v)
			maxDev = max(maxDev, math.Abs(w-v))
		}
	}
	for day := range new {
		if _, ok := old[day]; !ok {
			added++
		}
	}
	mean := 0.0
	if moved > 0 {
		mean = dev / moved
	}
	return fmt.Sprintf("| hrv trend (30 d) points | %d | %d / %d | %.1f ms | %.1f ms |\n", int(moved)+added+gone, added, gone, mean, maxDev)
}

// The effect of 2026.12.5 against 2026.12.4 on the same rows. Pinned: an Apple Watch account does not move at all; on
// the others the days before the first RMSSD night do not move, strain and sleep never move, and every day that keeps
// SDNN keeps its hrv_ms.
func TestOvernightMetricEffect(t *testing.T) {
	accounts := []struct {
		title string
		a     *effectAccount
		from  int
	}{
		{"Apple Watch only", hkAccount(), effectDays},
		{"Apple Watch + Garmin direct nights and HRV from day 14 (the #488 account)", hkAccount().withGarminNights(effectGarmin).garminHRVFrom(effectFromDay), effectFromDay},
		{"Garmin direct only, nights and HRV from day 0", garminOnlyAccount(), 0},
		{"Apple Watch until day 13, then Garmin direct only (a switch)", switchAccount(), effectFromDay},
	}
	var report strings.Builder
	for _, c := range accounts {
		old, now := c.a.asModel(true).score(), c.a.asModel(false).score()
		for i := range min(c.from, effectDays) {
			o, n := old[i], now[i]
			n.Coverage = nil // the label on an SDNN day is stored as NULL (UpsertDailyScore)
			if !reflect.DeepEqual(o, n) {
				t.Fatalf("%s: %s moved before the first RMSSD night", c.title, o.Day)
			}
		}
		stats := compareRows(old, now)
		for _, name := range []string{"strain", "sleep_actual_min", "sleep_performance", "sleep_need_min", "rhr", "resp_rate"} {
			if stats[name].affected != 0 {
				t.Fatalf("%s: %s moved on %d days", c.title, name, stats[name].affected)
			}
		}
		for i := range now {
			if old[i].HRVms != nil && (now[i].Coverage == nil || now[i].Coverage.HRVMetric == model.HRVSDNN) && (now[i].HRVms == nil || *now[i].HRVms != *old[i].HRVms) {
				t.Fatalf("%s: %s kept SDNN but its hrv_ms moved", c.title, now[i].Day)
			}
		}
		report.WriteString(effectTable(c.title, stats))
		report.WriteString(trendLine(hrvTrend(old, true), hrvTrend(now, false)))
	}
	if testing.Verbose() {
		t.Log("model 2026.12.4 → 2026.12.5, 28 days each, a full rescore (affected days; value appeared / gone; deviation over the days with a value in both)" + report.String())
	}
}
