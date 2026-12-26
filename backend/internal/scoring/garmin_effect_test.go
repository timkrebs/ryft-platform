package scoring

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The effect of D468 step 3 (Garmin sleep and HRV applied behind CONNECT_GARMIN_APPLY), on a synthetic account,
// without a database: effectAccount holds the rows as sleep_segments and samples would, read the way
// SleepEndingBetween and SamplesBetween read them (start, end, stage or value, source: neither origin nor vendor),
// and scores 28 days in order through computeDay's pure steps, each day against the rows scored before it as
// ScoreHistory returns them. That is a full rescore of the account (what the walk's 30-day cascade converges to).
// Strain is not recomputed: the apply adds no heart rate, workout or resting HR, and strain reads only those
// (compute_steps.go → strain); the account's strain is a fixed series, the same in every variant, so yesterday's
// strain (need, readiness penalty) is realistic and equal. The learned sleep base (LearnBaseline) is not run: 28
// days hold too few qualifying nights for it to move.
//
// The account (Europe/Berlin, November 2026, no clock change): an Apple Watch night every day but four (k%7 == 5,
// the watch charging), staged core/deep/REM with a few awake minutes, bed around 23:00 and wake around 07:00 with
// ±20 min of jitter; SDNN hourly through the night (39–53 ms), a breathing rate every two hours, a resting HR each
// morning (54–59). Garmin direct, from day 14 (connected two weeks ago): its own staged night for the same sleep,
// bed ±12 min and wake ±9 min against the watch, more awake minutes (as two trackers disagree), on the watch's
// four missing nights too; with the HRV variant, Garmin's lastNightAvg as one hrv_rmssd sample over the night and
// its 5-minute values as points (push.go → hrv). `go test -v -run TestGarminEffect` prints the tables
// docs/work/2026-12-26-garmin-step3/effect.md reports.

var (
	effectLoc, _ = time.LoadLocation("Europe/Berlin")
	effectFirst  = DayStartIn(2026, time.November, 1, effectLoc)
)

const (
	effectDays      = 28
	effectFromDay   = 14  // the first day with a Garmin direct night
	effectSleepBase = 460 // users.sleep_base_min's default (0001_init.sql)
	effectWatch     = "Apple Watch"
	effectGarminHK  = "Garmin Connect" // Garmin's own app writing to Apple Health: vendor garmin, origin healthkit
)

var effectGarmin = connect.SourceName("garmin") // ryft-direct-garmin, what storeDirect writes

func watchMissing(k int) bool { return k%7 == 5 }

// effectAccount is one account's stored rows.
type effectAccount struct {
	sleep   []model.SleepSegment
	samples []model.Sample
}

func (a *effectAccount) sleepEnding(from, to time.Time) []model.SleepSegment {
	var out []model.SleepSegment
	for _, s := range a.sleep {
		if !s.End.Before(from) && s.End.Before(to) {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(x, y model.SleepSegment) int { return x.Start.Compare(y.Start) })
	return out
}

func (a *effectAccount) between(typ string, from, to time.Time) []model.Sample {
	var out []model.Sample
	for _, x := range a.samples {
		if x.Type == typ && !x.Start.Before(from) && x.Start.Before(to) {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(x, y model.Sample) int { return x.Start.Compare(y.Start) })
	return out
}

// night is Engine.loadNight and restingHR on the account's rows, step for step.
func (a *effectAccount) night(d time.Time) overnight {
	from, _ := DaySleepWindow(scoringDayOffset(d, -1))
	_, to := DaySleepWindow(d)
	n := splitSleep(a.sleepEnding(from, to), d)
	from, to = overnightWindow(n.sleep, d)
	n.hrv = overnightMean(a.between(nightHRVType, from, to), n.sleepSource)
	n.resp = overnightMean(a.between(model.SampleRespiratoryRate, from, to), n.sleepSource)
	n.spo2 = overnightMean(a.between(model.SampleSpO2, from, to), n.sleepSource)
	dayStart, dayEnd := localDay(d)
	if n.rhr = lastRestingHR(a.between(model.SampleRestingHR, dayStart, dayEnd)); n.rhr == nil {
		n.rhr = lastRestingHR(a.between(model.SampleRestingHR, scoringDayOffset(dayStart, -1), dayStart))
		n.rhrCarried = n.rhr != nil
	}
	return n
}

func effectStrain(k int) float64 { return 6 + float64((k*5)%9) } // 6–14, every day

// score scores the 28 days in order, each against the rows before it (scoreSteps without the store).
func (a *effectAccount) score() []store.ScoreRow {
	var rows []store.ScoreRow
	for k := range effectDays {
		d := scoringDayOffset(effectFirst, k)
		day := d.Format(dayLayout)
		hist := effectHistory(rows, day)
		p := dayScore{day: day, loc: effectLoc, night: a.night(d)}
		p.base = baselines(hist, p.night.sleep, d)
		p.sleep = sleepNeed(effectSleepBase, hist, p.base, p.night, d)
		p.rec = recoveryOf(p.night, p.base, p.sleep.performance)
		row := scoreRow(p)
		strain := effectStrain(k)
		row.Strain = &strain
		rows = append(rows, row)
	}
	return rows
}

// effectHistory is ScoreHistory over rows: [day−30, day), newest first, the columns it selects.
func effectHistory(rows []store.ScoreRow, day string) []store.History {
	first := addDays(day, -baselineDays)
	var out []store.History
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.Day >= day || r.Day < first {
			continue
		}
		carried, _ := r.Details["rhr_carried"].(bool)
		inBedOnly, _ := r.Details["sleep_in_bed_only"].(bool)
		h := store.History{Day: r.Day, HRV: r.HRVms, RHR: r.RHR, RHRCarried: carried, RespRate: r.RespRate, Strain: r.Strain,
			SleepNeedMin: r.SleepNeedMin, SleepActualMin: r.SleepActualMin, SleepInBedOnly: inBedOnly, Recovery: r.Recovery,
			NapMin: r.NapMin, SleepStart: r.Sleep.Start, SleepEnd: r.Sleep.End}
		if r.Sleep.InBedMin != nil && *r.Sleep.InBedMin > 0 && r.SleepActualMin != nil {
			e := int(math.Round(100 * float64(min(*r.SleepActualMin, *r.Sleep.InBedMin)) / float64(*r.Sleep.InBedMin)))
			h.Efficiency = &e
		}
		h.HasData = r.HRVms != nil || (r.RHR != nil && !carried) || r.RespRate != nil || r.Strain != nil ||
			(!inBedOnly && r.SleepActualMin != nil && *r.SleepActualMin > 0)
		out = append(out, h)
	}
	return out
}

// A night of 90-minute cycles of pattern (deep only in the first three, core after), an awake spell of awakeMin
// after every awakeEvery-th cycle, cut at wake.
type stagePart struct {
	stage string
	min   int
}

func cycledNight(source string, bed, wake time.Time, pattern []stagePart, awakeEvery, awakeMin int) []model.SleepSegment {
	var out []model.SleepSegment
	at := bed
	add := func(stage string, m int) {
		end := at.Add(time.Duration(m) * time.Minute)
		if end.After(wake) {
			end = wake
		}
		if end.After(at) {
			out = append(out, model.SleepSegment{Start: at, End: end, Stage: stage, Source: source})
		}
		at = end
	}
	for c := 1; at.Before(wake); c++ {
		for _, p := range pattern {
			stage := p.stage
			if stage == model.SleepDeep && c > 3 {
				stage = model.SleepCore
			}
			add(stage, p.min)
		}
		if c%awakeEvery == 0 {
			add(model.SleepAwake, awakeMin)
		}
	}
	return out
}

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }

// watchBedWake is the night that ends on the morning of day k.
func watchBedWake(k int) (bed, wake time.Time) {
	d := scoringDayOffset(effectFirst, k)
	bed = scoringDayOffset(d, -1).Add(23*time.Hour + minutes((k*17)%41-20))
	wake = d.Add(7*time.Hour + minutes((k*11)%31-15))
	return bed, wake
}

// garminBedWake is the same sleep as Garmin times it.
func garminBedWake(k int) (bed, wake time.Time) {
	bed, wake = watchBedWake(k)
	return bed.Add(minutes((k*7)%25 - 12)), wake.Add(minutes((k*5)%19 - 9))
}

var (
	watchPattern  = []stagePart{{model.SleepCore, 40}, {model.SleepDeep, 20}, {model.SleepCore, 15}, {model.SleepREM, 15}}
	garminPattern = []stagePart{{model.SleepCore, 45}, {model.SleepDeep, 25}, {model.SleepCore, 5}, {model.SleepREM, 15}}
)

func watchNight(k int) []model.SleepSegment {
	bed, wake := watchBedWake(k)
	return cycledNight(effectWatch, bed, wake, watchPattern, 2, 4)
}

func garminNight(source string, k int) []model.SleepSegment {
	bed, wake := garminBedWake(k)
	return cycledNight(source, bed, wake, garminPattern, 1, 3)
}

// hkAccount: the Apple Watch alone, what an account has before the switch.
func hkAccount() *effectAccount {
	a := &effectAccount{}
	for k := range effectDays {
		d := scoringDayOffset(effectFirst, k)
		a.samples = append(a.samples, model.Sample{Type: model.SampleRestingHR, Start: d.Add(9*time.Hour + 30*time.Minute),
			End: d.Add(9*time.Hour + 30*time.Minute), Value: float64(54 + (k*3)%6), Unit: "count/min", Source: effectWatch})
		if watchMissing(k) {
			continue
		}
		a.sleep = append(a.sleep, watchNight(k)...)
		bed, wake := watchBedWake(k)
		for h, at := 0, bed.Add(30*time.Minute); at.Before(wake); h, at = h+1, at.Add(time.Hour) {
			a.samples = append(a.samples, model.Sample{Type: model.SampleHRVSDNN, Start: at, End: at,
				Value: float64(46 + (k*7+h*3)%15 - 7), Unit: "ms", Source: effectWatch})
		}
		for at := bed.Add(time.Hour); at.Before(wake); at = at.Add(2 * time.Hour) {
			a.samples = append(a.samples, model.Sample{Type: model.SampleRespiratoryRate, Start: at, End: at,
				Value: 14.2 + 0.2*float64(k%5), Unit: "count/min", Source: effectWatch})
		}
	}
	return a
}

func (a *effectAccount) withGarminNights(source string) *effectAccount {
	return a.withGarminNightsOn(source, func(int) bool { return true })
}

// withGarminNightsOn adds the Garmin nights of the days from effectFromDay that on accepts.
func (a *effectAccount) withGarminNightsOn(source string, on func(k int) bool) *effectAccount {
	b := &effectAccount{sleep: slices.Clone(a.sleep), samples: slices.Clone(a.samples)}
	for k := effectFromDay; k < effectDays; k++ {
		if on(k) {
			b.sleep = append(b.sleep, garminNight(source, k)...)
		}
	}
	return b
}

// withGarminHRV adds push.go's hrv rows: lastNightAvg over the night, the 5-minute values as points (start == end).
func (a *effectAccount) withGarminHRV() *effectAccount {
	b := &effectAccount{sleep: slices.Clone(a.sleep), samples: slices.Clone(a.samples)}
	for k := effectFromDay; k < effectDays; k++ {
		bed, wake := garminBedWake(k)
		avg := float64(55 + (k*7)%13 - 6)
		b.samples = append(b.samples, model.Sample{Type: model.SampleHRVRMSSD, Start: bed, End: wake, Value: avg, Unit: "ms", Source: effectGarmin})
		for i, at := 0, bed; !at.After(wake); i, at = i+1, at.Add(5*time.Minute) {
			b.samples = append(b.samples, model.Sample{Type: model.SampleHRVRMSSD, Start: at, End: at,
				Value: avg + float64((i*7)%11-5), Unit: "ms", Source: effectGarmin})
		}
	}
	return b
}

// sameVendorAccount: a Garmin wearer without an Apple Watch whose Garmin app writes every night to Apple Health,
// with its resting HR; no SDNN (Garmin's app writes none to Apple Health in this model).
func sameVendorAccount() *effectAccount {
	a := &effectAccount{}
	for k := range effectDays {
		d := scoringDayOffset(effectFirst, k)
		a.sleep = append(a.sleep, garminNight(effectGarminHK, k)...)
		a.samples = append(a.samples, model.Sample{Type: model.SampleRestingHR, Start: d.Add(9 * time.Hour),
			End: d.Add(9 * time.Hour), Value: float64(52 + (k*3)%6), Unit: "count/min", Source: effectGarminHK})
	}
	return a
}

// effectOutput is one stored output, as a number (nil: absent).
type effectOutput struct {
	name, unit string
	get        func(store.ScoreRow) *float64
}

func fromInt(p *int) *float64 {
	if p == nil {
		return nil
	}
	v := float64(*p)
	return &v
}

var effectOutputs = []effectOutput{
	{"sleep_actual_min", "min", func(r store.ScoreRow) *float64 { return fromInt(r.SleepActualMin) }},
	{"sleep deep_min", "min", func(r store.ScoreRow) *float64 { return fromInt(r.Sleep.DeepMin) }},
	{"sleep rem_min", "min", func(r store.ScoreRow) *float64 { return fromInt(r.Sleep.REMMin) }},
	{"sleep awake_min", "min", func(r store.ScoreRow) *float64 { return fromInt(r.Sleep.AwakeMin) }},
	{"sleep_performance", "pts", func(r store.ScoreRow) *float64 { return fromInt(r.SleepPerformance) }},
	{"sleep_quality", "pts", func(r store.ScoreRow) *float64 { return fromInt(r.SleepQuality) }},
	{"sleep_consistency", "pts", func(r store.ScoreRow) *float64 { return fromInt(r.SleepConsistency) }},
	{"sleep_need_min", "min", func(r store.ScoreRow) *float64 { return fromInt(r.SleepNeedMin) }},
	{"sleep_debt_min", "min", func(r store.ScoreRow) *float64 { return fromInt(r.SleepDebtMin) }},
	{"recovery", "pts", func(r store.ScoreRow) *float64 { return fromInt(r.Recovery) }},
	{"readiness", "pts", func(r store.ScoreRow) *float64 { return fromInt(r.Readiness) }},
	{"hrv_ms", "ms", func(r store.ScoreRow) *float64 { return r.HRVms }},
	{"hrv_baseline_ms", "ms", func(r store.ScoreRow) *float64 { return r.HRVBaselineMS }},
	{"resp_rate", "/min", func(r store.ScoreRow) *float64 { return r.RespRate }},
	{"rhr", "bpm", func(r store.ScoreRow) *float64 { return r.RHR }},
	{"strain", "", func(r store.ScoreRow) *float64 { return r.Strain }},
	{"calibrating", "", func(r store.ScoreRow) *float64 {
		v := 0.0
		if r.Calibrating {
			v = 1
		}
		return &v
	}},
}

// effectStat: the days an output differs on (a value appearing or going counts), and the absolute deviation over
// the days with a value in both.
type effectStat struct {
	affected, appeared, gone int
	sum, max                 float64
	both                     int
}

func (s effectStat) mean() float64 {
	if s.both == 0 {
		return 0
	}
	return s.sum / float64(s.both)
}

func compareRows(base, variant []store.ScoreRow) map[string]effectStat {
	out := map[string]effectStat{}
	for _, o := range effectOutputs {
		var s effectStat
		for i := range base {
			a, b := o.get(base[i]), o.get(variant[i])
			switch {
			case a == nil && b == nil:
			case a == nil:
				s.affected++
				s.appeared++
			case b == nil:
				s.affected++
				s.gone++
			case *a != *b:
				d := math.Abs(*a - *b)
				s.affected++
				s.both++
				s.sum += d
				s.max = max(s.max, d)
			}
		}
		out[o.name] = s
	}
	return out
}

func effectTable(title string, stats map[string]effectStat) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s\n| output | affected days | value appeared / gone | mean dev | max dev |\n|---|---|---|---|---|\n", title)
	for _, o := range effectOutputs {
		s := stats[o.name]
		fmt.Fprintf(&b, "| %s | %d | %d / %d | %.1f %s | %.1f %s |\n", o.name, s.affected, s.appeared, s.gone, s.mean(), o.unit, s.max, o.unit)
	}
	return b.String()
}

// The table effect.md reports, and what it rests on: the days before the first Garmin night do not move (history
// only looks back), strain never moves, and the watch's missing nights gain a night, a sleep score and a recovery.
func TestGarminEffectOnSyntheticAccount(t *testing.T) {
	hk := hkAccount()
	base, nights, both := hk.score(), hk.withGarminNights(effectGarmin).score(), hk.withGarminNights(effectGarmin).withGarminHRV().score()
	for i := range effectFromDay {
		if !reflect.DeepEqual(base[i], nights[i]) {
			t.Fatalf("%s: a day before the first Garmin night moved", base[i].Day)
		}
	}
	stats := compareRows(base, nights)
	if s := stats["strain"]; s.affected != 0 {
		t.Fatalf("strain moved on %d days: the apply adds no heart rate", s.affected)
	}
	for k := effectFromDay; k < effectDays; k++ {
		if !watchMissing(k) {
			continue
		}
		if base[k].SleepActualMin != nil || base[k].Recovery != nil {
			t.Fatalf("%s: the watch's missing night has a night before the apply", base[k].Day)
		}
		if nights[k].SleepActualMin == nil || nights[k].SleepPerformance == nil || nights[k].Recovery == nil {
			t.Fatalf("%s: a Garmin-only night must become the day's night (sleep, performance, recovery)", nights[k].Day)
		}
		if nights[k].HRVms != nil {
			t.Fatalf("%s: a Garmin-only night has no SDNN, so no hrv_ms", nights[k].Day)
		}
	}
	if t.Failed() || !testing.Verbose() {
		return
	}
	var won, lost, alone int
	for k := effectFromDay; k < effectDays; k++ {
		switch {
		case watchMissing(k):
			alone++
		case nights[k].SleepActualMin != nil && *nights[k].SleepActualMin != *base[k].SleepActualMin:
			won++
		default:
			lost++
		}
	}
	t.Logf("Garmin nights %d: Garmin only %d, Garmin longer (wins) %d, watch longer or tie (wins) %d", effectDays-effectFromDay, alone, won, lost)
	t.Log(effectTable("HealthKit only → + Garmin direct nights (days 14–27)", stats))
	t.Log(effectTable("HealthKit only → + Garmin direct nights only where the watch has one (case c alone)",
		compareRows(base, hk.withGarminNightsOn(effectGarmin, func(k int) bool { return !watchMissing(k) }).score())))
	t.Log(effectTable("HealthKit only → + Garmin direct nights only where the watch has none (case a alone)",
		compareRows(base, hk.withGarminNightsOn(effectGarmin, watchMissing).score())))
	t.Log(effectTable("HealthKit only → + Garmin direct nights + Garmin hrv_rmssd", compareRows(base, both)))
	same := sameVendorAccount()
	t.Log(effectTable("Garmin via Apple Health only → + the same nights direct", compareRows(same.score(), same.withGarminNights(effectGarmin).score())))
}

// One night, one source: on a day with both, the night is the watch's or Garmin's whole, never their sum, and the
// one with more minutes asleep wins (DedupSleepSources). The same vendor's Apple Health copy of a night is a source of
// its own: an identical copy ties, and the tie goes to the name that sorts first ("Garmin Connect" before
// "ryft-direct-garmin"), so the HealthKit copy stays and nothing moves. Nothing prefers a direct night yet: the rule
// "a direct night beats the same vendor's Apple Health night" (docs/API.md, connect/scoring) is not in the code.
func TestGarminDirectNightIsOneSourceNeverSummed(t *testing.T) {
	rows := hkAccount().withGarminNights(effectGarmin).score()
	for k := effectFromDay; k < effectDays; k++ {
		g := SummarizeSleep(garminNight(effectGarmin, k)).AsleepMin
		want := g
		if !watchMissing(k) {
			want = max(want, SummarizeSleep(watchNight(k)).AsleepMin)
		}
		if got := rows[k].SleepActualMin; got == nil || *got != want {
			t.Fatalf("%s: sleep_actual_min %v, want the longer night's %d (never the sum)", rows[k].Day, got, want)
		}
	}
	same := sameVendorAccount()
	before, after := same.score(), same.withGarminNights(effectGarmin).score()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("an identical direct copy of the same vendor's Apple Health night must change nothing")
	}
	if src := splitSleep(same.withGarminNights(effectGarmin).sleep, scoringDayOffset(effectFirst, effectFromDay)).sleepSource; src == nil || *src != effectGarminHK {
		t.Fatalf("the tie goes to the source that sorts first, the Apple Health copy: %v", src)
	}
}

// Calibration statement for D468 step 3, to be changed on purpose by step 4 (HRV per metric, D257): the night's
// HRV is read from SDNN only, so Garmin's hrv_rmssd rows are stored and move nothing. Not recovery, not hrv_ms or
// its baseline, not readiness, not the calibrating state, not on a night where the watch measured no SDNN either.
func TestGarminRMSSDDoesNotMoveRecoveryWhileSDNNPath(t *testing.T) {
	if nightHRVType != model.SampleHRVSDNN {
		t.Fatalf("the night's HRV reads %s: step 4 changes this test, the model version and SCORING.md together", nightHRVType)
	}
	nights := hkAccount().withGarminNights(effectGarmin)
	without, with := nights.score(), nights.withGarminHRV().score()
	if !reflect.DeepEqual(without, with) {
		for i := range without {
			if !reflect.DeepEqual(without[i], with[i]) {
				t.Fatalf("%s: hrv_rmssd moved the day: recovery %v → %v, hrv_ms %v → %v", without[i].Day,
					without[i].Recovery, with[i].Recovery, without[i].HRVms, with[i].HRVms)
			}
		}
	}
	// The Garmin-only nights have a Garmin RMSSD and no SDNN: still no HRV.
	for k := effectFromDay; k < effectDays; k++ {
		if watchMissing(k) && with[k].HRVms != nil {
			t.Fatalf("%s: hrv_ms %v from a hrv_rmssd sample", with[k].Day, *with[k].HRVms)
		}
	}
}
