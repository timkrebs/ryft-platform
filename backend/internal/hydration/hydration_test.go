package hydration

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

func TestGoalVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/goal_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []model.HydrationGoal
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for i, want := range vectors {
		want.FormulaVersion, want.SweatSource = "1.0.0", "none"
		var sweat *int
		if want.SweatML != 0 {
			sweat, want.SweatSource = &want.SweatML, "n2r"
		}
		got := Goal(want.BodyMassKG, sweat)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("vector %d: %+v, want %+v", i, got, want)
		}
	}
}

func TestZeroSweatFromN2R(t *testing.T) {
	if goal := Goal(nil, new(0)); goal.SweatSource != "n2r" || goal.GoalML != 2500 {
		t.Fatalf("eligible day without workouts: %+v", goal)
	}
}

func TestFactorsAndSweat(t *testing.T) {
	for _, drink := range []string{"water", "electrolytes", "coffee", "tea", "future"} {
		if Factor(drink) != 1 || EffectiveML(237, drink) != 237 {
			t.Errorf("unexpected factor for %s", drink)
		}
	}
	rate := 0.75
	if SweatML(nil, 48) != 640 || SweatML(&rate, 10.04) != 126 || SweatML(nil, 0) != 0 {
		t.Fatal("sweat calibration changed")
	}
}
