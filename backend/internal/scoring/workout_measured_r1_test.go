package scoring

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Codex r1 F7 (#314): a workout's load is a measurement when it came from a sampled interval or the average heart
// rate, even when it is 0 (a walk below the heart-rate-reserve floor); only a workout with neither stores an
// unmeasured 0. Coaching reads workouts.strain_measured to tell the two.
func TestWorkoutLoadMeasuredProvenance(t *testing.T) {
	start := wall(t, time.UTC, "2026-10-14 18:00")
	walk := model.Workout{ID: uuid.New(), Activity: "walking", Start: start, End: start.Add(150 * time.Minute), Source: "watch"}
	withAvg := func(avg float64) model.Workout { w := walk; w.AvgHR = &avg; return w }
	easy := hrEvery("watch", start, start.Add(150*time.Minute), time.Minute, 70) // under the 25% reserve floor
	hard := hrEvery("watch", start, start.Add(150*time.Minute), time.Minute, 150)
	load := 12.0
	withSession := walk
	withSession.MuscularLoad = &load
	for _, c := range []struct {
		name     string
		w        model.Workout
		around   []model.Sample
		zero     bool
		measured bool
	}{
		{"a sampled curve below the floor, no average", walk, easy, true, true},
		{"a sampled curve above it", walk, hard, false, true},
		{"the average alone, below the floor", withAvg(60), nil, true, true},
		{"one sample and an average", withAvg(150), hard[:1], false, true},
		{"an average of 0 bpm is no measurement", withAvg(0), nil, true, false},
		{"neither", walk, nil, true, false},
	} {
		got, measured := workoutLoadMeasured(c.w, c.around, 48, 190, ptrTo("male"))
		if measured != c.measured || (got.Score == 0) != c.zero {
			t.Errorf("%s: score %v measured %v, want zero=%v measured=%v", c.name, got.Score, measured, c.zero, c.measured)
		}
		if plain := workoutLoad(c.w, c.around, 48, 190, ptrTo("male")); plain != got {
			t.Errorf("%s: workoutLoad %+v differs from workoutLoadMeasured %+v", c.name, plain, got)
		}
	}
	if !loadFromSession(withSession) || loadFromSession(walk) {
		t.Error("an attached Train session's muscular load is a measurement; its absence is not")
	}
}

// The engine stores the provenance with the strain (workouts.strain_measured, migration 0096): a sampled zero stays
// measured, a workout without heart rate is stored unmeasured, and a rescore moves the flag with the strain. Opt-in
// like every engine test (RYFT_TEST_POSTGRES_URL).
func TestEngineStoresStrainProvenance(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, pool, engine := engineDB(t, admin)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: ptrTo("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "test", nil); err != nil {
		t.Fatal(err)
	}
	z := func(h, m int) time.Time { return time.Date(2026, 11, 10, h, m, 0, 0, time.UTC) }
	workout := func(from, to time.Time) uuid.UUID {
		t.Helper()
		w := model.Workout{ID: uuid.New(), Activity: "walking", Start: from, End: to, Source: "watch"}
		if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{w}); err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	sampled := workout(z(10, 0), z(12, 30)) // a curve below the floor, no average heart rate
	none := workout(z(14, 0), z(15, 0))     // nothing
	if _, err := st.UpsertSamples(ctx, user, hrEvery("watch", z(10, 0), z(12, 30), time.Minute, 70)); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, user, "2026-11-10"); err != nil {
		t.Fatal(err)
	}
	flag := func(id uuid.UUID) (strain *float64, measured *bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT strain,strain_measured FROM workouts WHERE user_id=$1 AND id=$2`, user, id).Scan(&strain, &measured); err != nil {
			t.Fatal(err)
		}
		return strain, measured
	}
	if s, m := flag(sampled); s == nil || *s != 0 || m == nil || !*m {
		t.Errorf("sampled zero: strain %v measured %v, want 0 and true", s, m)
	}
	if s, m := flag(none); s == nil || *s != 0 || m == nil || *m {
		t.Errorf("no heart rate: strain %v measured %v, want 0 and false", s, m)
	}
}
