package score

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/wearables"
)

func TestTurnaroundOnlyForQualifyingWorkoutC23(t *testing.T) {
	walk := model.Workout{Activity: "walking", Start: atHour(8), End: atHour(8).Add(10 * time.Minute)}
	for _, tc := range []struct {
		name      string
		gap       time.Duration
		scheduled bool
	}{
		{"two walks, nine hours", 9 * time.Hour, false},
		{"two walks, ten hours", 10 * time.Hour, false},
		{"walk before scheduled session", 2 * time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := model.N2RProfile{BodyMassKG: 70}
			workouts := []model.Workout{walk}
			next := walk.End.Add(tc.gap)
			if tc.scheduled {
				p.NextWorkoutAt = &next
			} else {
				workouts = append(workouts, model.Workout{Activity: "walking", Start: next, End: next.Add(10 * time.Minute)})
			}
			b, windows, _ := workoutBudget(p, 2000, workouts, n2rDay, atHour(24))
			if b.Strain != "low" || b.CarbTarget != 245 || len(windows) != 0 {
				t.Fatalf("walks should stay low without a refuel window: %+v, %v", b, windows)
			}
		})
	}
	t.Run("qualifying run, eight hours", func(t *testing.T) {
		run := model.Workout{Activity: "running", Start: atHour(8), End: atHour(9.25), Strain: numberPtr(14)}
		next := run.End.Add(8 * time.Hour)
		b, windows, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70, NextWorkoutAt: &next}, 2000,
			[]model.Workout{run}, n2rDay, atHour(24))
		if b.Strain != "ultra" || b.CarbTarget != 700 || len(windows) != 1 || windows[0].end.Sub(run.End) != 4*time.Hour {
			t.Fatalf("qualifying turnaround: %+v, %v", b, windows)
		}
		expectNear(t, "refuel allowance", b.CarbAllowance, 70*4*1.2)
	})
	// Review (scoring-scientist): only a demanding next session makes a turnaround, and the turnaround raises only a
	// day that is already high.
	t.Run("qualifying run, then a walk eight hours later", func(t *testing.T) {
		run := model.Workout{Activity: "running", Start: atHour(8), End: atHour(9.25), Strain: numberPtr(14)}
		next := run.End.Add(8 * time.Hour)
		b, windows, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000,
			[]model.Workout{run, {Activity: "walking", Start: next, End: next.Add(10 * time.Minute)}}, n2rDay, atHour(24))
		// The run alone is high (the endurance proxy); the walk is no second session.
		if b.Strain != "high" || b.CarbTarget != 560 || len(windows) != 1 || windows[0].end.Sub(run.End) != 2*time.Hour {
			t.Fatalf("a walk is no turnaround: %+v, %v", b, windows)
		}
	})
	t.Run("easy jog, then a walk eight hours later", func(t *testing.T) {
		// 65 min at strain 4: TRIMP 16.9, weight 0.355, 23.1 load minutes; with the walk (5 load minutes) still low.
		jog := model.Workout{Activity: "running", Start: atHour(8), End: atHour(8).Add(65 * time.Minute), Strain: numberPtr(4)}
		next := jog.End.Add(8 * time.Hour)
		b, _, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000,
			[]model.Workout{jog, {Activity: "walking", Start: next, End: next.Add(10 * time.Minute)}}, n2rDay, atHour(24))
		if b.Strain != "low" || b.CarbTarget != 245 {
			t.Fatalf("an easy jog and a walk: %+v", b)
		}
	})
	t.Run("two easy jogs eight hours apart", func(t *testing.T) {
		// Both qualify (endurance over 60 min), so the second refuel window is a turnaround, but 46.2 load minutes
		// make a moderate day, which a turnaround does not raise.
		jog := model.Workout{Activity: "running", Start: atHour(8), End: atHour(8).Add(65 * time.Minute), Strain: numberPtr(4)}
		next := jog.End.Add(8 * time.Hour)
		b, _, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000,
			[]model.Workout{jog, {Activity: "running", Start: next, End: next.Add(65 * time.Minute), Strain: numberPtr(4)}}, n2rDay, atHour(24))
		if b.Strain != "moderate" || b.CarbTarget != 350 {
			t.Fatalf("two easy jogs: %+v", b)
		}
	})
	t.Run("two hard runs eight hours apart", func(t *testing.T) {
		run := model.Workout{Activity: "running", Start: atHour(7), End: atHour(8.25), Strain: numberPtr(14)}
		next := run.End.Add(8 * time.Hour)
		b, _, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000,
			[]model.Workout{run, {Activity: "running", Start: next, End: next.Add(75 * time.Minute), Strain: numberPtr(14)}}, n2rDay, atHour(24))
		if b.Strain != "ultra" || b.CarbTarget != 700 {
			t.Fatalf("two hard runs: %+v", b)
		}
	})
	t.Run("qualifying prior-day run", func(t *testing.T) {
		start, end := atHour(-2), atHour(-.75)
		run := model.Workout{Activity: "running", Start: start, End: end, Strain: numberPtr(14)}
		next := end.Add(8 * time.Hour)
		b, windows, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70, NextWorkoutAt: &next}, 2000,
			[]model.Workout{run}, n2rDay, atHour(24))
		if b.Strain != "low" || len(windows) != 1 || windows[0].end.Sub(end) != 4*time.Hour {
			t.Fatalf("prior day's turnaround should only carry the refuel window: %+v, %v", b, windows)
		}
	})
}

func TestIntensityWeightedLoadTiersC02(t *testing.T) {
	for _, tc := range []struct {
		name, tier string
		workouts   []model.Workout
		wall, carb float64
	}{
		// B7: 29.7 load minutes at weight 0.396.
		{"B7 walk", "low", []model.Workout{{Activity: "walking", Start: atHour(8), End: atHour(9.25), Strain: numberPtr(5)}}, 75, 245},
		// B8: 52.4 load minutes at weight 0.347.
		{"B8 hike", "moderate", []model.Workout{{Activity: "hiking", Start: atHour(8), End: atHour(8).Add(151 * time.Minute), Strain: numberPtr(8)}}, 151, 350},
		// B2: 90 load minutes, with the overlap counted once at weight 1.
		{"B2 overlapping rides", "high", []model.Workout{
			{Activity: "cycling", Start: atHour(8), End: atHour(9), Strain: numberPtr(10)},
			{Activity: "cycling", Start: atHour(8.5), End: atHour(9.5), Strain: numberPtr(10)},
		}, 90, 560},
		// B6: 30 load minutes at weight 0.5.
		{"B6 yoga", "moderate", []model.Workout{{Activity: "yoga", Start: atHour(8), End: atHour(9)}}, 60, 350},
		// Measured strain 0 (heart rate present) is a measurement: weight 0, as strain 0.1 is ≈ 0.01 (review).
		{"yoga, strain 0 with heart rate", "low", []model.Workout{{Activity: "yoga", Start: atHour(8), End: atHour(9), Strain: numberPtr(0), AvgHR: numberPtr(80)}}, 60, 245},
		{"yoga, strain 0 without heart rate", "moderate", []model.Workout{{Activity: "yoga", Start: atHour(8), End: atHour(9), Strain: numberPtr(0)}}, 60, 350},
		// 20.8 load minutes on this date. The hike's weight still uses its full 151 minutes.
		{"hike crosses midnight", "low", []model.Workout{
			{Activity: "hiking", Start: n2rDay.Add(-91 * time.Minute), End: atHour(1), Strain: numberPtr(8)},
		}, 60, 245},
		// 67.5 load minutes: 65 min of HIIT at weight 1, plus 5 min of the walk at weight 0.5.
		{"higher weight inside an overlapping session", "moderate", []model.Workout{
			{Activity: "walking", Start: atHour(-.5), End: n2rDay.Add(70 * time.Minute)},
			{Activity: "hiit", Start: n2rDay, End: n2rDay.Add(65 * time.Minute)},
		}, 70, 350},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000, tc.workouts, n2rDay, atHour(24))
			if b.Strain != tc.tier || b.CarbTarget != tc.carb {
				t.Errorf("tier and target = %s, %g, want %s, %g", b.Strain, b.CarbTarget, tc.tier, tc.carb)
			}
			expectNear(t, "wall minutes", b.WorkoutMinutes, tc.wall)
			expectNear(t, "sweat sodium", b.SweatSodium, .8*tc.wall/60*900)
		})
	}
}

func TestReconciledStrengthRefuelC24(t *testing.T) {
	work := wearables.Reconcile([]wearables.Workout{{
		Provider: wearables.Manual, ExternalID: "test-strength", Sport: "strength",
		Start: atHour(8), End: atHour(9), MuscularLoad: 13,
	}})
	w := work[0].Model()
	b, _, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000, []model.Workout{w}, n2rDay, atHour(24))
	expectNear(t, "strength refuel allowance", b.CarbAllowance, 35)
}
