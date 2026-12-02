package scoring

import (
	"bytes"
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The strain step stores, with the day's trimp, the workouts its curve covers (daily_scores.hr_workouts, D321): this
// date's, and the day before's that reach into it, judged on the date's own de-duplicated samples. Opt-in like every
// engine test (RYFT_TEST_POSTGRES_URL).
func TestEngineStoresHRCoveredWorkouts(t *testing.T) {
	st, engine, user := engineStore(t) // UTC
	ctx := context.Background()
	z := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	avg := 150.0
	workout := func(from, to time.Time, avgHR *float64) uuid.UUID {
		t.Helper()
		w := model.Workout{ID: uuid.New(), Activity: "running", Start: from, End: to, Source: "watch", AvgHR: avgHR}
		if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{w}); err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	var hr []model.Sample
	minutes := func(from, to time.Time) {
		for at := from; at.Before(to); at = at.Add(time.Minute) {
			hr = append(hr, hrAt("watch", at))
		}
	}
	curve := workout(z(10, 10, 0), z(10, 11, 0), &avg) // one sample a minute: listed on Nov 10
	minutes(z(10, 10, 0), z(10, 11, 0))
	across := workout(z(10, 23, 30), z(11, 0, 30), nil) // samples on both sides of midnight: listed on both dates
	minutes(z(10, 23, 30), z(11, 0, 30))
	workout(z(10, 15, 0), z(10, 16, 0), &avg) // no samples: its average is its load, not listed
	workout(z(10, 18, 0), z(10, 19, 0), &avg) // one sample: no curve, not listed
	hr = append(hr, hrAt("watch", z(10, 18, 30)))
	if _, err := st.UpsertSamples(ctx, user, hr); err != nil {
		t.Fatal(err)
	}
	for _, day := range []string{"2026-11-10", "2026-11-11"} {
		if err := engine.ComputeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := st.TrainingLoadDays(ctx, user, "2026-11-10", "2026-11-11")
	if err != nil {
		t.Fatal(err)
	}
	sorted := func(ids ...uuid.UUID) []uuid.UUID {
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		return ids
	}
	want := map[string][]uuid.UUID{"2026-11-10": sorted(curve, across), "2026-11-11": {across}}
	if len(rows) != 2 {
		t.Fatalf("rows: %+v", rows)
	}
	for _, row := range rows {
		if !row.HRListed || !slices.Equal(row.HRWorkouts, want[row.Day]) || row.TRIMP <= 0 {
			t.Errorf("%s: listed %v %v (trimp %v), want %v with a positive trimp", row.Day, row.HRListed, row.HRWorkouts, row.TRIMP, want[row.Day])
		}
	}

	// A row written without a list stores an empty one, not NULL (NULL is a row from before 0075).
	other := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertDailyScore(ctx, other, store.ScoreRow{DailyScore: model.DailyScore{Day: "2026-11-10"}}); err != nil {
		t.Fatal(err)
	}
	empty, err := st.TrainingLoadDays(ctx, other, "2026-11-10", "2026-11-10")
	if err != nil || len(empty) != 1 || !empty[0].HRListed || len(empty[0].HRWorkouts) != 0 {
		t.Errorf("a row written without a list: %+v, %v, want listed and empty", empty, err)
	}
}

// A change after midnight rescores that date only, and that date's rollup stores again the load of the day before's
// workout that reaches into it (crossingLoads, D321), with the resting HR of the workout's own date. One sample at
// 23:50 and one at 00:10 make the stored load the two-sample curve (neither date lists it: one sample each); the
// app deletes the 00:10 sample (ApplyHealthKit's deletion path, which queues Nov 11 alone), Nov 11 is rescored and
// the stored load becomes the average heart rate's. Before the fix it kept the curve, which the training load's
// fallback then added.
func TestEngineCrossingWorkoutFollowsADeletionAfterMidnight(t *testing.T) {
	st, engine, user := engineStore(t) // UTC
	ctx := context.Background()
	z := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	avg := 150.0
	w := model.Workout{ID: uuid.New(), Activity: "running", Start: z(10, 23, 40), End: z(11, 0, 20), Source: "watch", AvgHR: &avg}
	if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{w}); err != nil {
		t.Fatal(err)
	}
	after := hrAt("watch", z(11, 0, 10))
	after.ID = ptrTo(uuid.New())
	rhr := func(at time.Time, v float64) model.Sample {
		return model.Sample{Type: model.SampleRestingHR, Start: at, End: at, Value: v, Unit: "count/min", Source: "watch"}
	}
	// Each date has its own resting HR: Nov 10's (55) is the one the workout's load starts from, from either date.
	samples := []model.Sample{hrAt("watch", z(10, 23, 50)), after, rhr(z(10, 8, 0), 55), rhr(z(11, 8, 0), 65)}
	if _, err := st.UpsertSamples(ctx, user, samples); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	maxHR := float64(u.MaxHR)
	round := func(v float64) float64 { return math.Round(v*10) / 10 } // as SetWorkoutLoad stores it
	curve := round(Strain([]HRPoint{{T: z(10, 23, 50), BPM: 150}, {T: z(11, 0, 10), BPM: 150}}, 55, maxHR, nil).TRIMP)
	average := round(LoadFromAverage(avg, 55, maxHR, 40*time.Minute, nil).TRIMP)
	if curve <= 0 || average <= 0 || curve == average {
		t.Fatalf("curve %v, average %v: want two different positive loads", curve, average)
	}
	stored := func(when string, want float64) {
		t.Helper()
		got, err := st.Workout(ctx, user, w.ID)
		if err != nil || got.TRIMP == nil || *got.TRIMP != want {
			t.Errorf("%s: stored trimp %v (%v), want %v", when, got.TRIMP, err, want)
		}
	}

	// Nov 11 scored before Nov 10 and after it: the same number, from Nov 10's resting HR.
	for _, day := range []string{"2026-11-11", "2026-11-10", "2026-11-11"} {
		if err := engine.ComputeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
		stored("scored "+day, curve)
	}
	rows, err := st.TrainingLoadDays(ctx, user, "2026-11-10", "2026-11-11")
	if err != nil || len(rows) != 2 || len(rows[0].HRWorkouts)+len(rows[1].HRWorkouts) != 0 {
		t.Fatalf("rows %+v (%v): want two rows that list nothing (one sample a date)", rows, err)
	}

	out, err := st.ApplyHealthKit(ctx, user, nil, uuid.New(), nil, store.Apply{
		Deleted: []model.DeletedRecord{{Kind: model.DeletedSample, ID: *after.ID}}, Loc: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if out.Deleted.Samples != 1 || !slices.Equal(out.Days, []string{"2026-11-11"}) {
		t.Fatalf("deletion: %+v, want one sample and Nov 11 alone to rescore", out)
	}
	if err := engine.ComputeDays(ctx, user, out.Days); err != nil {
		t.Fatal(err)
	}
	stored("Nov 11 rescored after the deletion", average)
	// Idempotent, and Nov 10's own rescore agrees.
	for _, day := range []string{"2026-11-11", "2026-11-10"} {
		if err := engine.ComputeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
		stored("rescored "+day+" again", average)
	}
}
