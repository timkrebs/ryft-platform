package scoring

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// seedNights writes 40 nights (2026-09-01 .. 2026-10-10) of sleep, a resting
// heart rate and, when withHRV, an overnight HRV sample.
func seedNights(t *testing.T, st *store.Store, user uuid.UUID, withHRV bool) {
	t.Helper()
	ctx := context.Background()
	first := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var segs []model.SleepSegment
	var samples []model.Sample
	for k := 0; k < 40; k++ {
		d := first.AddDate(0, 0, k)
		segs = append(segs, model.SleepSegment{Start: d.Add(-time.Hour), End: d.Add(7 * time.Hour),
			Stage: model.SleepCore, Source: "watch"})
		samples = append(samples, model.Sample{Type: model.SampleRestingHR, Start: d.Add(9 * time.Hour),
			End: d.Add(9 * time.Hour), Value: 55 + float64(k%3), Unit: "count/min", Source: "watch"})
		if withHRV {
			samples = append(samples, model.Sample{Type: model.SampleHRVSDNN, Start: d.Add(3 * time.Hour),
				End: d.Add(3 * time.Hour), Value: 60 + float64(k%5), Unit: "ms", Source: "watch"})
		}
	}
	if _, err := st.UpsertSleep(ctx, user, segs); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSamples(ctx, user, samples); err != nil {
		t.Fatal(err)
	}
}

// The newest day is scored first (a backfill that arrives newest-chunk-first,
// a recompute range replayed out of order, a second consumer during a rollout
// surge), then the days before it. The newest day was scored against an empty
// history and nothing re-scores it, so it keeps calibrating with 0 baseline
// days although 30 nights with HRV and resting heart rate now sit behind it.
func TestEngineLateHistoryRescoresTheDaysAfterIt(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	seedNights(t, st, user, true)

	if err := engine.ComputeDay(ctx, user, "2026-10-10"); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeRange(ctx, user, "2026-09-01", "2026-10-09"); err != nil {
		t.Fatal(err)
	}
	got := scoresByDay(t, st, user, "2026-10-10", "2026-10-10")["2026-10-10"]
	if got.BaselineDays != 30 || got.Calibrating {
		t.Fatalf("2026-10-10 was scored before its history: baseline_days=%d calibrating=%v (want 30, false)",
			got.BaselineDays, got.Calibrating)
	}
}

// The oldest-first range is the control: the same data scored in order.
func TestEngineInOrderRangeHasBaselines(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	seedNights(t, st, user, true)
	if err := engine.ComputeRange(ctx, user, "2026-09-01", "2026-10-10"); err != nil {
		t.Fatal(err)
	}
	days := scoresByDay(t, st, user, "2026-09-01", "2026-10-10")
	if g := days["2026-10-10"]; g.BaselineDays != 30 || g.Calibrating {
		t.Fatalf("in order: baseline_days=%d calibrating=%v", g.BaselineDays, g.Calibrating)
	}
	if g := days["2026-09-05"]; g.BaselineDays != 4 || !g.Calibrating {
		t.Fatalf("fifth day: baseline_days=%d calibrating=%v", g.BaselineDays, g.Calibrating)
	}
}

// A source that writes resting heart rate and sleep but never HRV (case 2 of
// the report): the day is scored, with a recovery, and stays calibrating with
// 0 baseline days for ever, however many nights come. That is today's
// behaviour, pinned; the app needs calibrating_reason to say "no HRV source".
func TestEngineNoHRVStaysCalibratingWithARecovery(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	seedNights(t, st, user, false)
	if err := engine.ComputeRange(ctx, user, "2026-09-01", "2026-10-10"); err != nil {
		t.Fatal(err)
	}
	g := scoresByDay(t, st, user, "2026-10-10", "2026-10-10")["2026-10-10"]
	if g.BaselineDays != 0 || !g.Calibrating {
		t.Fatalf("no HRV: baseline_days=%d calibrating=%v", g.BaselineDays, g.Calibrating)
	}
	if g.Recovery == nil || *g.Recovery == 0 {
		t.Fatalf("a scored day with sleep and resting HR has a recovery, got %v", g.Recovery)
	}
}

// morningWatch reads a day the way the morning push does (store.MorningScore) after each scoring step, and
// counts the days it saw with and without a recovery, so a test can tell it did not pass vacuously.
type morningWatch struct {
	t             *testing.T
	st            *store.Store
	user          uuid.UUID
	with, without int
}

// read fails when the day has a recovery and no readiness, or the reverse; it says whether there is a recovery.
func (w *morningWatch) read(day string) bool {
	w.t.Helper()
	notice, err := w.st.MorningScore(context.Background(), w.user, day)
	if err != nil {
		w.t.Fatalf("%s: %v", day, err)
	}
	m, ok := scoresByDay(w.t, w.st, w.user, day, day)[day]
	if !ok || notice.HasRecovery != (m.Recovery != nil) {
		w.t.Fatalf("%s: morning eligibility differs from stored recovery", day)
	}
	if (m.Recovery == nil) != (m.Readiness == nil) {
		w.t.Fatalf("%s: recovery set = %t, readiness set = %t", day, m.Recovery != nil, m.Readiness != nil)
	}
	if m.Recovery == nil {
		w.without++
		return false
	}
	w.with++
	return true
}

// finish checks every stored row of the user in [from, to], and that both kinds of day were seen.
func (w *morningWatch) finish(from, to string) {
	w.t.Helper()
	rows := scoresByDay(w.t, w.st, w.user, from, to)
	if len(rows) == 0 {
		w.t.Fatalf("no stored rows in %s .. %s", from, to)
	}
	for day, r := range rows {
		if (r.Recovery == nil) != (r.Readiness == nil) {
			w.t.Errorf("%s: stored recovery set = %t, readiness set = %t", day, r.Recovery != nil, r.Readiness != nil)
		}
	}
	if w.with == 0 || w.without == 0 {
		w.t.Fatalf("the test saw %d days with a recovery and %d without: it proves nothing", w.with, w.without)
	}
}

// The only writer of both columns is UpsertDailyScore with
// one scoreRow, so no order of scoring can store one without the other. The orders that change what a day is
// scored from: before its strain, before its night, newest day first and then the range (a recalculation).
func TestStoredMorningHasReadinessWheneverRecovery(t *testing.T) {
	ctx := context.Background()
	steps := func(t *testing.T, st *store.Store, user uuid.UUID, day string) {
		t.Helper()
		addSamples(t, st, user, day, model.SampleSteps, "count", 800, 10*time.Hour)
	}

	t.Run("a day scored before its strain, then with it", func(t *testing.T) {
		st, engine, user := engineStore(t)
		seedNights(t, st, user, true)
		w := &morningWatch{t: t, st: st, user: user}
		if err := engine.ComputeDay(ctx, user, "2026-10-10"); err != nil {
			t.Fatal(err)
		}
		if !w.read("2026-10-10") {
			t.Fatal("a day with a night has a recovery")
		}
		var minutes []time.Duration
		for m := 0; m < 40; m++ {
			minutes = append(minutes, 10*time.Hour+time.Duration(m)*time.Minute)
		}
		addSamples(t, st, user, "2026-10-10", model.SampleHeartRate, "count/min", 150, minutes...)
		if err := engine.ComputeDay(ctx, user, "2026-10-10"); err != nil {
			t.Fatal(err)
		}
		if !w.read("2026-10-10") {
			t.Fatal("the strain arriving does not take the recovery away")
		}
		if s := scoresByDay(t, st, user, "2026-10-10", "2026-10-10")["2026-10-10"].Strain; s == nil || *s == 0 {
			t.Fatalf("the heart-rate samples give the day a strain: %v", s)
		}
		steps(t, st, user, "2026-10-12") // a day with data and no night
		if err := engine.ComputeDay(ctx, user, "2026-10-12"); err != nil {
			t.Fatal(err)
		}
		if w.read("2026-10-12") {
			t.Fatal("a day without a night has no recovery")
		}
		w.finish("2026-09-01", "2026-10-12")
	})

	t.Run("a day scored before its night, then with it", func(t *testing.T) {
		st, engine, user := engineStore(t)
		seedNights(t, st, user, true)
		w := &morningWatch{t: t, st: st, user: user}
		steps(t, st, user, "2026-10-11")
		if err := engine.ComputeDay(ctx, user, "2026-10-11"); err != nil {
			t.Fatal(err)
		}
		if w.read("2026-10-11") {
			t.Fatal("a day without a night has no recovery")
		}
		seedSpan(t, st, user, time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC), 1)
		if err := engine.ComputeDay(ctx, user, "2026-10-11"); err != nil {
			t.Fatal(err)
		}
		if !w.read("2026-10-11") {
			t.Fatal("the night arriving gives the day its recovery")
		}
		w.finish("2026-09-01", "2026-10-11")
	})

	t.Run("the newest day first, then the range", func(t *testing.T) {
		st, engine, user := engineStore(t)
		seedNights(t, st, user, true)
		w := &morningWatch{t: t, st: st, user: user}
		steps(t, st, user, "2026-10-12")
		if err := engine.ComputeDay(ctx, user, "2026-10-12"); err != nil {
			t.Fatal(err)
		}
		w.read("2026-10-12")
		if err := engine.ComputeDay(ctx, user, "2026-10-10"); err != nil {
			t.Fatal(err)
		}
		w.read("2026-10-10")
		if err := engine.ComputeRange(ctx, user, "2026-09-01", "2026-10-12"); err != nil {
			t.Fatal(err)
		}
		for d := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC); !d.After(time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)); d = d.AddDate(0, 0, 1) {
			w.read(d.Format(dayLayout))
		}
		w.finish("2026-09-01", "2026-10-12")
	})
}
