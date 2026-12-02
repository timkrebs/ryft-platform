package scoring

import (
	"math"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// The Fitness training load's constants (SCORING.md → Training load (Fitness), D308):
// the 28-day window (also the lookback the api reads), the 7 acute days, the
// divisor to weekly units, the band 0.8–1.3 × chronic (as tenths), and the 21
// data days a state needs. The rounding runs on integers: each sum is snapped
// to micro-units (absorbing float64 noise), then rounded half up to tenths.
const (
	TrainingLoadWindowDays     = 28
	trainingLoadAcuteDays      = 7
	trainingLoadChronicDivisor = 4
	trainingLoadLowTenths      = 8  // 0.8 × chronic
	trainingLoadHighTenths     = 13 // 1.3 × chronic
	trainingLoadMinDays        = 21

	trainingLoadMicro         = 1_000_000 // fixed-point units per load point
	trainingLoadMicroPerTenth = trainingLoadMicro / 10
)

// TrainingLoadDay holds the inputs for one scored local date.
type TrainingLoadDay struct {
	CardioTRIMP   float64
	RatedTRIMP    float64
	HasHR         bool
	HasRating     bool
	MuscularTRIMP float64
}

// ValidWorkoutRPE reports whether a rating counts as Fitness training-load data.
func ValidWorkoutRPE(rpe float64) bool {
	return rpe >= 1 && rpe <= 10
}

// RatedWorkoutTRIMP maps session RPE onto the same scale as day strain.
func RatedWorkoutTRIMP(minutes, rpe float64, sex *string) float64 {
	if !ValidWorkoutRPE(rpe) || !(minutes > 0) {
		return 0
	}
	return minutes * trimpPerMinute(rpe/10, sex)
}

// TrainingLoadOn computes load over the local calendar dates ending on day.
// days contains only scored dates, with absent dates contributing zero load.
// firstSessionDay is empty if the account has no completed session.
func TrainingLoadOn(day string, days map[string]TrainingLoadDay, firstSessionDay string) model.TrainingLoad {
	var cardioAcute, cardioTotal, muscularAcute, muscularTotal float64
	var cardioDays, muscularDays int
	date, err := time.Parse(time.DateOnly, day)
	if err == nil {
		for offset := 0; offset < TrainingLoadWindowDays; offset++ {
			key := date.AddDate(0, 0, -offset).Format(time.DateOnly)
			d := days[key]
			cardio := d.CardioTRIMP + d.RatedTRIMP
			cardioTotal += cardio
			muscularTotal += d.MuscularTRIMP
			if offset < trainingLoadAcuteDays {
				cardioAcute += cardio
				muscularAcute += d.MuscularTRIMP
			}
			if d.HasHR || d.HasRating {
				cardioDays++
			}
			if firstSessionDay != "" && key >= firstSessionDay {
				muscularDays++
			}
		}
	}
	return model.TrainingLoad{
		Cardio:   trainingLoadPart(cardioAcute, cardioTotal, cardioDays),
		Muscular: trainingLoadPart(muscularAcute, muscularTotal, muscularDays),
	}
}

// trainingLoadPart rounds in integers so the documented decimal arithmetic
// holds exactly: acute and chronic (28-day sum / 4) to tenths, the edges from
// chronic tenths × 8/10 and × 13/10 to tenths, the ratio from the rounded tenths
// to hundredths, every step half up; the state compares integer tenths, and
// equality with an edge is optimal. Only the output fields are float64.
func trainingLoadPart(acute, total float64, days int) model.LoadPart {
	acuteT := roundHalfUp(loadMicro(acute), trainingLoadMicroPerTenth)
	chronicT := roundHalfUp(loadMicro(total), trainingLoadChronicDivisor*trainingLoadMicroPerTenth)
	part := model.LoadPart{
		Acute7D:          tenths(acuteT),
		Chronic28DWeekly: tenths(chronicT),
		DaysWithData:     days,
		WindowDays:       TrainingLoadWindowDays,
	}
	if days < trainingLoadMinDays {
		return part
	}
	lowT := roundHalfUp(chronicT*trainingLoadLowTenths, 10)
	highT := roundHalfUp(chronicT*trainingLoadHighTenths, 10)
	state := model.LoadStateOptimal
	switch {
	case acuteT < lowT:
		state = model.LoadStateBelow
	case acuteT > highT:
		state = model.LoadStateAbove
	}
	low, high := tenths(lowT), tenths(highT)
	part.OptimalLow, part.OptimalHigh, part.State = &low, &high, &state
	if chronicT != 0 {
		ratio := float64(roundHalfUp(acuteT*100, chronicT)) / 100
		part.Ratio = &ratio
	}
	return part
}

// loadMicro snaps a non-negative load sum to micro-units; NaN, negative
// and infinite sums (no valid input produces them) count as zero.
func loadMicro(x float64) int64 {
	if !(x > 0) || math.IsInf(x, 0) {
		return 0
	}
	return int64(math.Round(x * trainingLoadMicro))
}

// roundHalfUp returns n / d rounded half up, for n ≥ 0 and d > 0.
func roundHalfUp(n, d int64) int64 {
	return (2*n + d) / (2 * d)
}

func tenths(t int64) float64 { return float64(t) / 10 }
