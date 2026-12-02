package evaluation

import (
	"math"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

// ForecastDay pairs logged energy with the expenditure projected for that day.
type ForecastDay struct{ Intake, TDEE float64 }

// Residual records signed energy bias and error in the weight trajectory.
type Residual struct {
	PredictedKG, ActualKG, BiasKcalDay float64
	AbsolutePercentageError            *float64
}

// WeightResidual compares a fourteen-day forecast with observed weight change.
func WeightResidual(days []ForecastDay, deltaKG, density float64) *Residual {
	if len(days) != 14 || density <= 0 {
		return nil
	}
	var balance float64
	for _, d := range days {
		balance += d.Intake - d.TDEE
	}
	predicted := balance / density
	out := &Residual{PredictedKG: predicted, ActualKG: deltaKG, BiasKcalDay: (predicted - deltaKG) * density / 14}
	if math.Abs(deltaKG) >= .1 {
		r := 100 * math.Abs(predicted-deltaKG) / math.Abs(deltaKG)
		out.AbsolutePercentageError = &r
	}
	return out
}

// Evidence is one dated, confidence-scored observation for energy calibration.
type Evidence struct {
	Bias                  *float64
	Confidence, PowerKcal float64
	PredictedKG, ActualKG *float64
}

// Parameters holds bounded individual model coefficients.
type Parameters struct {
	GME, Density           float64
	SweatRate, SweatSodium *float64
}

// EnergyParameters updates efficiency or tissue density given persistent error and sufficient evidence.
func EnergyParameters(p Parameters, samples []Evidence, inTransition bool) Parameters {
	if len(samples) < 21 || inTransition {
		return p
	}
	var sum, power, density float64
	positive, negative, known, ratios := 0, 0, 0, 0
	for _, s := range samples {
		if s.Bias == nil || s.Confidence < .85 {
			continue
		}
		known++
		sum += *s.Bias
		power += s.PowerKcal
		if *s.Bias > 0 {
			positive++
		} else if *s.Bias < 0 {
			negative++
		}
		if s.PredictedKG != nil && s.ActualKG != nil && math.Abs(*s.ActualKG) >= .25 && *s.PredictedKG**s.ActualKG > 0 {
			density += min(10000, max(5000, p.Density*(*s.PredictedKG / *s.ActualKG)))
			ratios++
		}
	}
	if known < 21 {
		return p
	}
	bias := sum / float64(known)
	persistent := float64(max(positive, negative))/float64(known) >= .7
	if persistent && power/float64(known) >= 100 && math.Abs(bias) > 50 {
		p.GME = clamp(p.GME-math.Copysign(.001, bias), .20, .25)
	} else if persistent && power == 0 && ratios >= 14 {
		p.Density = clamp(p.Density+clamp((density/float64(ratios)-p.Density)*.05, -100, 100), 5000, 10000)
	}
	return p
}

// Sweat updates sodium from a measured patch and sweat rate from a fluid-adjusted weight change.
func Sweat(p Parameters, f model.CoachingFeedback) Parameters {
	if f.SweatPatch != nil {
		p.SweatSodium = smoothed(p.SweatSodium, *f.SweatPatch, 200, 2000)
	}
	if f.PreMass == nil || f.PostMass == nil || f.WorkoutMinutes == nil {
		return p
	}
	loss := *f.PreMass - *f.PostMass
	if f.FluidL != nil {
		loss += *f.FluidL
	}
	if f.UrineL != nil {
		loss -= *f.UrineL
	}
	rate := loss / (*f.WorkoutMinutes / 60)
	if rate >= .1 && rate <= 4 {
		p.SweatRate = smoothed(p.SweatRate, rate, .1, 4)
	}
	return p
}

func smoothed(old *float64, next, lo, hi float64) *float64 {
	if old != nil {
		next = *old + .20*(next-*old)
	}
	next = clamp(next, lo, hi)
	return &next
}

// DefaultParameters returns cohort priors before individualized estimation.
func DefaultParameters() Parameters {
	return Parameters{GME: energy.DefaultGME, Density: energy.DefaultTissueDensity}
}
func clamp(v, lo, hi float64) float64 { return min(hi, max(lo, v)) }
