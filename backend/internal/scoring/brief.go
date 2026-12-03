package scoring

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

const briefFuelDown = -10

// BriefInputs carries evidence selected by the read. Fuel signals are used only
// when FuelGate is open; fuel reasons carry the measurements behind those signals.
type BriefInputs struct {
	Recovery, RecoveryShown     *int
	Wearable, ShortHistory      bool
	BaselineNights              int
	Load                        model.TrainingLoad
	Status                      string
	CheckinsOn                  bool
	HasSleepWindow              bool
	FuelGate, FuelLow, AvailRED bool
	EatToPlanDays               *int
	FuelReasons                 []model.CoachReason
}

// BriefRules is the brief projection determined by the scoring rules.
type BriefRules struct {
	Stance      string
	Train       model.CoachTrain
	Confidence  model.CoachConfidence
	Calibration *model.CoachCalibration
	Reasons     []model.CoachReason
	Levers      []model.CoachStep
}

// EvaluateBrief applies the coach rules to the selected day's evidence.
func EvaluateBrief(in BriefInputs) BriefRules {
	acute, chronic, trained := combinedLoad(&in.Load)
	form := loadForm(acute, chronic, trained)
	confidence := briefConfidence(in, trained)
	fuelLow := in.FuelGate && in.FuelLow
	red := in.FuelGate && in.AvailRED
	var calibration *model.CoachCalibration
	if !trained || in.Wearable && in.ShortHistory {
		calibration = &model.CoachCalibration{
			LoadDays: max(in.Load.Cardio.DaysWithData, in.Load.Muscular.DaysWithData), LoadDaysNeeded: trainingLoadMinDays,
			Nights: in.BaselineNights, NightsNeeded: MinBaselineDays,
		}
	}
	stance := briefStance(in.Recovery, in.Status, form, fuelLow, red, calibration != nil, confidence.Overall)
	return BriefRules{
		Stance: stance, Train: briefTarget(in.Recovery, form, stance, fuelLow), Confidence: confidence,
		Calibration: calibration, Reasons: briefReasons(in, form, acute, chronic, confidence.Recovery),
		Levers: briefLevers(in, stance, form, fuelLow),
	}
}

func briefConfidence(in BriefInputs, trained bool) model.CoachConfidence {
	const measured, estimated, missing = "measured", "estimated", "missing"
	out := model.CoachConfidence{Overall: "medium", Training: missing, Recovery: missing, Fuel: missing}
	if trained {
		out.Training = measured
	}
	if in.RecoveryShown != nil {
		out.Recovery = estimated
		if in.Wearable && !in.ShortHistory {
			out.Recovery = measured
		}
	}
	if in.FuelGate {
		out.Fuel = measured
	}
	switch {
	case out.Recovery == missing || !trained && !in.FuelGate:
		out.Overall = "low"
	case trained && out.Recovery == measured && in.FuelGate:
		out.Overall = "high"
	}
	return out
}

func briefStance(recovery *int, status, form string, low, red, calibrating bool, overall string) string {
	high := recovery != nil && *recovery >= recoveryHigh
	switch {
	case status != "":
		return "paused"
	case red:
		return "recover"
	case low && (form == model.FormFatigued || !high):
		return "ease"
	case recovery != nil && *recovery < recoveryMedium:
		return "ease"
	case high && form != model.FormFatigued && !low && overall != "low" && !calibrating:
		return "build"
	default:
		return "hold"
	}
}

func briefTarget(recovery *int, form, stance string, fuelLow bool) model.CoachTrain {
	out := model.CoachTrain{Shift: []string{}}
	if recovery == nil || stance == "paused" {
		return out
	}
	load, reason := targetLoadShift(*recovery, form, !fuelLow)
	if reason != "" {
		out.Shift = append(out.Shift, reason)
	}
	fuel := 0
	if fuelLow {
		fuel = briefFuelDown
		out.Shift = append(out.Shift, "fuel_low")
	}
	r := targetRange(*recovery, max(targetLoadDown+briefFuelDown, load+fuel))
	const redCap = 100
	if stance == "recover" && r.Max > tenths(redCap) {
		r.Min, r.Max = tenths(redCap-targetWidth), tenths(redCap)
		out.Shift = append(out.Shift, "availability_red")
	}
	out.StrainTarget = &r
	return out
}

func briefReasons(in BriefInputs, form string, acute, chronic int64, recoveryQuality string) []model.CoachReason {
	reasons := []model.CoachReason{}
	if in.RecoveryShown != nil {
		pillar, unit, value := "recovery", "score", float64(*in.RecoveryShown)
		reasons = append(reasons, model.CoachReason{Code: recoveryReason(*in.RecoveryShown), Pillar: &pillar,
			Value: &value, Unit: &unit, Quality: recoveryQuality})
	}
	var loadReason string
	switch form {
	case model.FormFatigued:
		loadReason = model.ReasonLoadAboveUsual
	case model.FormFresh:
		loadReason = model.ReasonLoadBelowUsual
	}
	if loadReason != "" {
		pillar, unit, value, usual := "training", "load_weekly", tenths(acute), tenths(chronic)
		reasons = append(reasons, model.CoachReason{Code: loadReason, Pillar: &pillar, Value: &value, Usual: &usual, Unit: &unit, Quality: "measured"})
	}
	if in.FuelGate {
		reasons = append(reasons, in.FuelReasons...)
	}
	if in.Status != "" {
		reasons = append(reasons, model.CoachReason{Code: "status_" + in.Status, Quality: "measured"})
	}
	return reasons
}

func briefLevers(in BriefInputs, stance, form string, fuelLow bool) []model.CoachStep {
	out := []model.CoachStep{}
	if stance == "paused" {
		return out
	}
	if fuelLow {
		out = append(out, model.CoachStep{Code: "eat_to_plan", Days: in.EatToPlanDays})
	}
	if in.RecoveryShown != nil && *in.RecoveryShown < recoveryHigh && in.HasSleepWindow {
		out = append(out, model.CoachStep{Code: "sleep_window"})
	}
	if form == model.FormFatigued && !fuelLow {
		out = append(out, model.CoachStep{Code: "easy_day"})
	}
	if in.RecoveryShown == nil && in.CheckinsOn {
		out = append(out, model.CoachStep{Code: "check_in"})
	}
	return out[:min(2, len(out))]
}

// BriefFuelDay holds intake evidence and the original frozen energy target.
type BriefFuelDay struct {
	energy.Day
	FrozenEnergy float64
}

// BriefFuelCountingDays takes 14 completed dates, oldest first (D-14 to D-1).
func BriefFuelCountingDays(history [14]BriefFuelDay) int {
	var days [14]energy.Day
	for i, entry := range history {
		day := entry.Day
		if day.Fasting && day.Intake == nil {
			zero := 0.
			day.Intake = &zero
		}
		days[i] = day
	}
	median := energy.MedianLogged(days[:])
	count := 0
	for i := len(days) - 3; i < len(days); i++ {
		if days[i].IntakeConfirmed && history[i].FrozenEnergy > 0 && energy.CredibleIntake(days[i], median) {
			count++
		}
	}
	return count
}

// BriefFuelGate opens when the day has a plan and two recent days count.
func BriefFuelGate(hasPlan bool, history [14]BriefFuelDay) bool {
	return hasPlan && BriefFuelCountingDays(history) >= 2
}

// BriefUsualWake takes the stored main nights from D-6 through D.
func BriefUsualWake(nights []Night) string {
	if len(nights) < 3 {
		return ""
	}
	wakes := make([]int, 0, len(nights))
	for _, n := range nights {
		wakes = append(wakes, n.End)
	}
	slices.Sort(wakes)
	middle := wakes[(len(wakes)-1)/2] + wakes[len(wakes)/2]
	return briefClock(int(math.Floor(float64(middle) / 2)))
}

func briefClock(minute int) string {
	minute = (minute%clockMinutes + clockMinutes) % clockMinutes
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}

// BriefSleepWindow applies tonight’s planner to the median stored wake time.
func BriefSleepWindow(nights []Night, base int, history []store.History, now time.Time) *model.CoachRecover {
	usual := BriefUsualWake(nights)
	if usual == "" {
		return nil
	}
	wake, err := NextWake(usual, now)
	if err != nil {
		return nil
	}
	plan := TonightPlan(base, now.Format(time.DateOnly), history, wake)
	hour, minute, _ := plan.Bedtime100.In(now.Location()).Clock()
	start := hour*60 + minute/15*15
	return &model.CoachRecover{BedtimeFrom: briefClock(start), BedtimeTo: briefClock(start + 30), Wake: usual, NeedMin: plan.NeedMin}
}

// BriefFuel projects the served plans and computes the change from yesterday.
func BriefFuel(plan, yesterday *store.CoachBriefPlan) *model.CoachFuel {
	if plan == nil {
		return nil
	}
	out := briefPlanFuel(plan)
	if yesterday != nil {
		prev := briefPlanFuel(yesterday)
		out.Delta = &model.CoachFuelDelta{
			EnergyKcal: out.EnergyKcal - prev.EnergyKcal, ProteinG: out.ProteinG - prev.ProteinG,
			CarbG: out.CarbG - prev.CarbG, FatG: out.FatG - prev.FatG,
			Reason: briefDeltaReason(out, prev),
		}
	}
	return &out
}

func briefPlanFuel(plan *store.CoachBriefPlan) model.CoachFuel {
	out := model.CoachFuel{
		EnergyKcal: BriefWhole(plan.EnergyKcal), ProteinG: BriefWhole(plan.ProteinG),
		CarbG: BriefWhole(plan.CarbsG), FatG: BriefWhole(plan.FatG),
		Deficit: "none", DeficitSignals: []string{}, SessionClass: plan.SessionClass, SessionClassSource: "none",
	}
	if plan.DeficitSuspended {
		out.Deficit, out.DeficitReason = "paused", briefDeficitReason(plan.CoachingPlan)
	} else if plan.Goal == periodization.FatLoss {
		out.Deficit = "active"
	}
	switch {
	case plan.SessionClass == periodization.Race || plan.SessionClass == periodization.CarbLoad:
		out.SessionClassSource = "race"
	case plan.PlannedSession || plan.SessionClass != "" && plan.SessionClass != periodization.Rest:
		out.SessionClassSource = "session"
	}
	return out
}

// The deficit reasons the brief projects for a paused plan saved without one. The first two
// equal periodization.Plan's unexported codes; unknown is the brief's own open fallback.
const (
	briefDeficitAvailability = "availability"
	briefDeficitRaceWindow   = "race_window"
	briefDeficitUnknown      = "unknown"
)

// briefDeficitReason returns the reason for a paused plan's deficit_reason (D376). A saved
// reason passes through. Plans saved before D344 paused with no reason; their reason is
// projected from what the plan kept, in periodization.Plan's order: an availability state
// set and not GREEN (UNKNOWN included, as in both rules), then the race window (RACE or
// TAPER_CARB_LOAD), else unknown. Protective is never inferred: the plan keeps no
// readiness, so elimination would claim evidence the row does not hold.
func briefDeficitReason(plan model.CoachingPlan) *string {
	if plan.DeficitSuspendedReason != nil {
		return plan.DeficitSuspendedReason
	}
	reason := briefDeficitUnknown
	switch state := plan.Availability.State; {
	case state != "" && state != periodization.AvailabilityGreen:
		reason = briefDeficitAvailability
	case plan.SessionClass == periodization.Race || plan.SessionClass == periodization.CarbLoad:
		reason = briefDeficitRaceWindow
	}
	return &reason
}

func briefDeltaReason(plan, prev model.CoachFuel) string {
	switch {
	case plan.Deficit == "paused" && prev.Deficit != "paused":
		return "deficit_paused"
	case plan.Deficit == "active" && prev.Deficit == "paused":
		return "deficit_resumed"
	case plan.SessionClass != prev.SessionClass:
		if plan.SessionClassSource == "race" || prev.SessionClassSource == "race" {
			return "race_window"
		}
		return "session_class"
	default:
		return "other"
	}
}

// BriefWhole rounds plan and intake values for the brief’s integer fields.
func BriefWhole(value float64) int { return int(math.Round(value)) }
