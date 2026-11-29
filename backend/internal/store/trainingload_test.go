package store

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestTrainingLoadReadsAreUserScoped(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	listed := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, trimp, hr_min, muscular_trimp, hr_workouts) VALUES
		($1, '2026-11-01', 11.25, 15, 23.75, ARRAY[$3::uuid]), ($1, '2026-11-02', NULL, NULL, NULL, NULL),
		($1, '2026-11-03', 200, 200, 200, '{}'), ($2, '2026-11-01', 900, 900, 900, '{}')`, a, b, listed); err != nil {
		t.Fatal(err)
	}
	rows, err := st.TrainingLoadDays(ctx, a, "2026-11-01", "2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]TrainingLoadDay)
	lists := make(map[string][]uuid.UUID)
	for _, row := range rows {
		lists[row.Day], row.HRWorkouts = row.HRWorkouts, nil
		got[row.Day] = row
	}
	// hr_workouts: a list for a row rolled up with 0074, NULL (not listed, nothing in it) for one from before (D321).
	want := map[string]TrainingLoadDay{
		"2026-11-01": {Day: "2026-11-01", TRIMP: 11.25, HRMin: 15, MuscularTRIMP: 23.75, HRListed: true},
		"2026-11-02": {Day: "2026-11-02"},
	}
	if len(rows) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("load rows: %+v, want %+v", rows, want)
	}
	if !slices.Equal(lists["2026-11-01"], []uuid.UUID{listed}) || len(lists["2026-11-02"]) != 0 {
		t.Errorf("hr_workouts: %v", lists)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO sessions (user_id, id, status, started_at) VALUES
		($1, $3, 'discarded', '2026-10-15T00:00:00Z'),
		($1, $4, 'in_progress', '2026-10-20T00:00:00Z'),
		($2, $5, 'completed', '2026-10-01T00:00:00Z')`, a, b, uuid.New(), uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	first, err := st.FirstCompletedSessionStart(ctx, a)
	if err != nil || first != nil {
		t.Fatalf("without a completed session: %v, %v", first, err)
	}
	start := time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (user_id, id, status, started_at) VALUES
		($1, $2, 'completed', $3), ($1, $4, 'completed', $5)`,
		a, uuid.New(), start.AddDate(0, 0, 1), uuid.New(), start); err != nil {
		t.Fatal(err)
	}
	first, err = st.FirstCompletedSessionStart(ctx, a)
	if err != nil || first == nil || !first.Equal(start) {
		t.Fatalf("first completed session: %v, %v, want %v", first, err, start)
	}
}

// UpsertDailyScore stores the row's hr_workouts as given, replaces them on a rescore, and stores a nil list as an empty
// one: NULL is kept for the rows rolled up before 0074 (D321).
func TestUpsertDailyScoreStoresHRWorkouts(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	x, y := uuid.New(), uuid.New()
	read := func() TrainingLoadDay {
		t.Helper()
		rows, err := st.TrainingLoadDays(ctx, user, "2026-11-01", "2026-11-01")
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows %+v, %v", rows, err)
		}
		return rows[0]
	}
	for _, c := range []struct {
		name string
		in   []uuid.UUID
		want []uuid.UUID
	}{
		{"first write", []uuid.UUID{x, y}, []uuid.UUID{x, y}},
		{"a rescore replaces the list", []uuid.UUID{y}, []uuid.UUID{y}},
		{"nil is an empty list", nil, nil},
	} {
		if _, err := st.UpsertDailyScore(ctx, user, ScoreRow{DailyScore: model.DailyScore{Day: "2026-11-01"}, HRWorkouts: c.in}); err != nil {
			t.Fatal(err)
		}
		if got := read(); !got.HRListed || !slices.Equal(got.HRWorkouts, c.want) {
			t.Errorf("%s: listed %v %v, want %v", c.name, got.HRListed, got.HRWorkouts, c.want)
		}
	}
}

// TrainingLoadWorkouts is the rated read plus the stored trimp: nil until scored, the user's own, hidden duplicates out.
func TestTrainingLoadWorkoutsCarryStoredTRIMP(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	avg := 140.0
	scored := model.Workout{ID: uuid.New(), Activity: "running", Start: t0, End: t0.Add(time.Hour), Source: "watch", AvgHR: &avg}
	unscored := model.Workout{ID: uuid.New(), Activity: "running", Start: t0.Add(2 * time.Hour), End: t0.Add(3 * time.Hour), Source: "watch", AvgHR: &avg}
	other := model.Workout{ID: uuid.New(), Activity: "running", Start: t0, End: t0.Add(time.Hour), Source: "watch", AvgHR: &avg}
	if _, err := st.UpsertWorkouts(ctx, a, []model.Workout{scored, unscored}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertWorkouts(ctx, b, []model.Workout{other}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workouts SET trimp=87.5 WHERE user_id=$1 AND id=$2`, a, scored.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workouts SET trimp=999 WHERE user_id=$1 AND id=$2`, b, other.ID); err != nil {
		t.Fatal(err)
	}
	got, err := st.TrainingLoadWorkouts(ctx, a, t0.Add(-time.Hour), t0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != scored.ID || got[1].ID != unscored.ID {
		t.Fatalf("workouts: %+v", got)
	}
	if got[0].TRIMP == nil || *got[0].TRIMP != 87.5 || got[1].TRIMP != nil {
		t.Errorf("stored trimp: %v, %v, want 87.5, nil", got[0].TRIMP, got[1].TRIMP)
	}
}
