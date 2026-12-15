package scoring

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// HasNight: any one of a sleep segment, an overnight HRV or an overnight
// breathing rate is a night; a resting HR or an SpO2 alone is not (D434).
func TestHasNight(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	staged := SummarizeSleep([]model.SleepSegment{seg("watch", model.SleepCore, day.Add(-7*time.Hour), 420)})
	inBed := SummarizeSleep([]model.SleepSegment{seg("phone", model.SleepInBed, day.Add(-7*time.Hour), 420)})
	for _, tc := range []struct {
		name      string
		sleep     SleepTotals
		hrv, resp *float64
		want      bool
	}{
		{"nothing", SleepTotals{}, nil, nil, false},
		{"staged sleep", staged, nil, nil, true},
		{"time in bed only", inBed, nil, nil, true},
		{"overnight hrv only", SleepTotals{}, ptrTo(55.0), nil, true},
		{"overnight breathing rate only", SleepTotals{}, nil, ptrTo(14.2), true},
		{"zero readings are no readings", SleepTotals{}, ptrTo(0.0), ptrTo(0.0), false},
		{"a zero-length segment is no sleep", SummarizeSleep([]model.SleepSegment{seg("watch", model.SleepCore, day, 0)}), nil, nil, false},
	} {
		if got := HasNight(tc.sleep, tc.hrv, tc.resp); got != tc.want {
			t.Errorf("%s: HasNight = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// A day without a night has no recovery and no readiness, whatever resting HR
// it has: a daytime resting HR far above a settled baseline once scored a
// recovery of 1. The row says why (details.no_night → recovery_missing), keeps
// the resting HR it shows, and the strain is the day's as before (D434).
func TestNoNightNoRecovery(t *testing.T) {
	b := baselineSet{rhrBase: Baseline{Mean: 48.5, SD: 2.9, N: 30}, window: 30, yesterdayStrain: 9}
	rhr := 72.0
	n := overnight{rhr: &rhr} // no sleep, no HRV, no breathing rate
	rec := recoveryOf(n, b, nil)
	if rec.Score != 0 || len(rec.Components) != 0 {
		t.Fatalf("recovery without a night: %+v, want none", rec)
	}
	// The same resting HR as a night's signal is what scored 1 before.
	if old := Recovery(RecoveryInputs{RHR: &rhr, RHRBase: b.rhrBase}); old.Score != 1 {
		t.Fatalf("the resting HR alone scores %d; the case is meant to pin the old 1", old.Score)
	}
	strain := 11.2
	p := dayScore{day: "2026-12-02", loc: time.UTC, night: n, base: b, rec: rec, strain: strainDay{hr: StrainResult{Score: strain, Minutes: 600}}}
	row := scoreRow(p).DailyScore
	if row.Recovery != nil || row.Readiness != nil || row.State != model.StateCalibrating {
		t.Errorf("recovery %v, readiness %v, state %q; want null, null, calibrating", row.Recovery, row.Readiness, row.State)
	}
	if row.Details[noNightKey] != true {
		t.Errorf("details.%s = %v, want true", noNightKey, row.Details[noNightKey])
	}
	if row.RHR == nil || *row.RHR != rhr {
		t.Errorf("rhr %v, want the day's %v shown as before", row.RHR, rhr)
	}
	if row.Strain == nil || *row.Strain != strain {
		t.Errorf("strain %v, want %v unchanged", row.Strain, strain)
	}

	// With a night, the key is absent and the resting HR scores as before.
	n.sleep = SleepTotals{Start: time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC), AsleepMin: 450, InBedMin: 480}
	p.night, p.rec = n, recoveryOf(n, b, ptrTo(90))
	row = scoreRow(p).DailyScore
	if _, ok := row.Details[noNightKey]; ok || row.Recovery == nil {
		t.Errorf("a night: details %v, recovery %v; want no %s and a recovery", row.Details, row.Recovery, noNightKey)
	}
}

// The no-HRV path (D294) is unchanged: a night with sleep but without HRV
// scores from the resting HR, the breathing rate and the sleep.
func TestNoHRVNightStillScores(t *testing.T) {
	b := baselineSet{rhrBase: Baseline{Mean: 50, SD: 3, N: 30}, respBase: Baseline{Mean: 14, SD: 0.5, N: 30}}
	n := overnight{sleep: SleepTotals{Start: time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC), AsleepMin: 450, InBedMin: 480},
		rhr: ptrTo(51.0), resp: ptrTo(14.1)}
	perf := 85
	got := recoveryOf(n, b, &perf)
	want := Recovery(RecoveryInputs{RHR: n.rhr, RespRate: n.resp, RHRBase: b.rhrBase, RespBase: b.respBase, SleepPerformance: &perf})
	if got.Score == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("no-HRV night: %+v, want %+v", got, want)
	}
}

// Calibration: on every day with a night, recoveryOf is Recovery of the
// night's signals exactly as before the night rule, so ordinary nights keep
// their scores (D434 moves no-night days only).
func TestNightRuleLeavesNightsUnchanged(t *testing.T) {
	b := baselineSet{lnHRVBase: Baseline{Mean: math.Log(60), SD: 0.15, N: 30}, rhrBase: Baseline{Mean: 52, SD: 2.5, N: 30},
		respBase: Baseline{Mean: 14.5, SD: 0.6, N: 30}}
	sleep := SleepTotals{Start: time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC), AsleepMin: 440, InBedMin: 470}
	perf := 88
	for _, n := range []overnight{
		{sleep: sleep, hrv: ptrTo(58.0), rhr: ptrTo(53.0), resp: ptrTo(14.4)},
		{sleep: sleep, rhr: ptrTo(53.0)},
		{hrv: ptrTo(66.0), rhr: ptrTo(50.0)}, // an overnight HRV without a sleep record
		{resp: ptrTo(15.0), rhr: ptrTo(55.0), rhrCarried: true},
		{sleep: sleep},
	} {
		sp := measuredSleepPerformance(n.sleep, &perf)
		if n.sleep.Start.IsZero() {
			sp = nil
		}
		want := Recovery(RecoveryInputs{HRVms: n.hrv, RHR: n.rhr, RespRate: n.resp,
			LnHRVBase: b.lnHRVBase, RHRBase: b.rhrBase, RespBase: b.respBase, SleepPerformance: sp})
		if got := recoveryOf(n, b, sp); !reflect.DeepEqual(got, want) || got.Score == 0 {
			t.Errorf("night %+v: %+v, want %+v", n, got, want)
		}
	}
}

// A carried resting HR is not the day's own signal for calibrating_reason
// either: a window of 10 days with data and no resting HR stays no_rhr on a
// day that only carries one (D434), and a measured one is a new signal.
func TestCarriedRestingHRIsNotTheDaysSignal(t *testing.T) {
	b := baselineSet{lnHRVBase: Baseline{Mean: math.Log(60), SD: 0.15, N: 10}, window: 10}
	n := overnight{hrv: ptrTo(60.0), rhr: ptrTo(52.0), rhrCarried: true}
	if _, _, reason := calibration(n, b); reason == nil || *reason != model.CalibratingNoRHR {
		t.Errorf("carried: reason %v, want %s", reason, model.CalibratingNoRHR)
	}
	n.rhrCarried = false
	if _, _, reason := calibration(n, b); reason == nil || *reason != model.CalibratingShortHistory {
		t.Errorf("measured: reason %v, want %s", reason, model.CalibratingShortHistory)
	}
}

// A resting HR carried from the day before is shown on its day but is not a
// night of the baseline: it moves neither the baseline's mean nor its N, nor
// the window W (D434).
func TestCarriedRestingHROutOfBaseline(t *testing.T) {
	d := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	var measured []store.History // 2026-12-04 .. 2026-12-13, newest first
	for k := 2; k <= 11; k++ {
		measured = append(measured, store.History{Day: addDays("2026-12-15", -k), RHR: ptrTo(48.0 + float64(k%3)), HasData: true})
	}
	without := baselines(measured, SleepTotals{}, d)

	// Yesterday carries a resting HR from the day before; as ScoreHistory reads
	// such a day without other data, it has no HasData either.
	carried := append([]store.History{{Day: "2026-12-14", RHR: ptrTo(60.0), RHRCarried: true}}, measured...)
	with := baselines(carried, SleepTotals{}, d)
	if with.rhrBase != without.rhrBase || with.window != without.window || !reflect.DeepEqual(with.rhrs, without.rhrs) {
		t.Errorf("a carried resting HR moved the baseline: %+v (W %d), want %+v (W %d)", with.rhrBase, with.window, without.rhrBase, without.window)
	}

	// The same value measured on its own day does count.
	measuredToo := append([]store.History{{Day: "2026-12-14", RHR: ptrTo(60.0), HasData: true}}, measured...)
	if b := baselines(measuredToo, SleepTotals{}, d); b.rhrBase.N != without.rhrBase.N+1 || b.rhrBase.Mean == without.rhrBase.Mean || b.window != without.window+1 {
		t.Errorf("a measured resting HR: N %d mean %.2f W %d, want N %d, a moved mean and W %d", b.rhrBase.N, b.rhrBase.Mean, b.window,
			without.rhrBase.N+1, without.window+1)
	}
}
