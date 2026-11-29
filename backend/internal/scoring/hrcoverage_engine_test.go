package scoring

import (
	"bytes"
	"context"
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

	// A row written without a list stores an empty one, not NULL (NULL is a row from before 0074).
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
