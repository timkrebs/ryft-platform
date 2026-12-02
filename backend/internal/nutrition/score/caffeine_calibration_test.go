package score

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// A night calibrates only from a complete exposure: a logged item without a caffeine amount cannot stand next to
// another item's explicit 0 mg as evidence of a true zero (review H2).
func TestCaffeineCalibrationMgNeedsCompleteExposure(t *testing.T) {
	bed := atHour(23)
	known := func(at, mg float64) model.NutritionMeal {
		m := knownMeal(atHour(at), 300, 30, 0, 100)
		m.Items[0].Nutrients["caffeine"] = model.NutritionSnapValue{Amount: mg, Unit: "mg"}
		return m
	}
	unknown := func(at float64) model.NutritionMeal {
		m := knownMeal(atHour(at), 5, 0, 0, 0)
		delete(m.Items[0].Nutrients, "caffeine")
		return m
	}
	wrongUnit := unknown(9)
	wrongUnit.Items[0].Nutrients["caffeine"] = model.NutritionSnapValue{Amount: 80, Unit: "g"}
	for _, tc := range []struct {
		name     string
		meals    []model.NutritionMeal
		bed      *time.Time
		complete bool
	}{
		{"explicit zero beside a coffee without an amount", []model.NutritionMeal{known(8, 0), unknown(9)}, &bed, false},
		{"unknown item first", []model.NutritionMeal{unknown(7), known(8, 100)}, &bed, false},
		{"unit that is not milligrams", []model.NutritionMeal{known(8, 100), wrongUnit}, &bed, false},
		{"every item known", []model.NutritionMeal{known(8, 100), known(9, 0)}, &bed, true},
		{"all explicit zeros", []model.NutritionMeal{known(8, 0), known(9, 0)}, &bed, true},
		{"unknown item after bedtime", []model.NutritionMeal{known(8, 0), unknown(23.5)}, &bed, true},
		{"no bedtime", []model.NutritionMeal{known(8, 100)}, nil, false},
		{"no meals", nil, &bed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := N2R(N2RInput{Profile: model.N2RProfile{BodyMassKG: 70}, BaseKcal: 2000, Start: n2rDay, End: atHour(24), Bedtime: tc.bed, Meals: tc.meals})
			exposure := CaffeineCalibrationMg(got, tc.meals)
			switch {
			case !tc.complete && exposure != nil:
				t.Fatalf("incomplete night wrote %g mg for calibration (display subtotal %v)", *exposure, *got.CaffeineBedMg)
			case tc.complete && exposure == nil:
				t.Fatal("complete night gave no calibration exposure")
			case tc.complete:
				expectNear(t, "calibration exposure", *exposure, *got.CaffeineBedMg)
			}
		})
	}
}
