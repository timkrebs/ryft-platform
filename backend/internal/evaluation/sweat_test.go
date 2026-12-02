package evaluation

import (
	"math"
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

func measure(v float64) *float64 { return &v }

func TestSweatCalibrationUsesFluidAdjustedMass(t *testing.T) {
	got := Sweat(Parameters{SweatRate: measure(.8), SweatSodium: measure(900)}, model.CoachingFeedback{
		PreMass: measure(70), PostMass: measure(69.5), FluidL: measure(.8), UrineL: measure(.1), WorkoutMinutes: measure(60),
		SweatPatch: measure(1100),
	})
	if got.SweatRate == nil || math.Abs(*got.SweatRate-.88) > 1e-9 || got.SweatSodium == nil || *got.SweatSodium != 940 {
		t.Fatalf("sweat calibration: %+v", got)
	}
	bad := Sweat(got, model.CoachingFeedback{PreMass: measure(70), PostMass: measure(69), WorkoutMinutes: measure(0)})
	if bad != got {
		t.Fatalf("invalid duration changed calibration: %+v", bad)
	}
}
