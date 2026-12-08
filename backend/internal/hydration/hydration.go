package hydration

import (
	"math"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
)

// FormulaVersion identifies the guide formula and drink factor table.
const FormulaVersion = "1.0.0"

var factors = map[string]float64{
	model.HydrationWater:        1,
	model.HydrationElectrolytes: 1,
	model.HydrationCoffee:       1,
	model.HydrationTea:          1,
}

// KnownDrink reports whether the current API accepts a drink type.
func KnownDrink(drinkType string) bool {
	_, ok := factors[drinkType]
	return ok
}

// Factor returns the drink's hydration factor, including the fallback for a future type (D392).
func Factor(drinkType string) float64 {
	if factor, ok := factors[drinkType]; ok {
		return factor
	}
	return 1
}

// EffectiveML converts the serving volume to effective millilitres.
func EffectiveML(volume int, drinkType string) int {
	return int(math.Round(float64(volume) * Factor(drinkType)))
}

// Goal computes the daily guide. A nil sweat value means N2R is unavailable (D391, D394).
func Goal(bodyMassKG *float64, sweatML *int) model.HydrationGoal {
	base := 2500
	if bodyMassKG != nil {
		base = int(math.Round(*bodyMassKG * 33))
	}
	sweat, source := 0, model.HydrationSweatNone
	if sweatML != nil {
		sweat, source = *sweatML, model.HydrationSweatN2R
	}
	return model.HydrationGoal{
		GoalML: base + sweat, BaseML: base, SweatML: sweat, BodyMassKG: bodyMassKG,
		Fallback: bodyMassKG == nil, SweatSource: source, FormulaVersion: FormulaVersion,
	}
}

// SweatML rounds the N2R sweat estimate to millilitres.
func SweatML(rateLPH *float64, workoutMinutes float64) int {
	return int(math.Round(score.SweatLossLiters(rateLPH, workoutMinutes) * 1000))
}
