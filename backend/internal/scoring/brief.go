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
	// DeficitSignals are the deficit decision's signals (SCORING → Deficit decision): load_above_usual (fatigued),
	// recovery_low (R < 34; no R is not low) and fuel_low (through the gate). The read passes them, with AvailRED
	// through the gate, to periodization.DecideDeficit.
	DeficitSignals periodization.DeficitSignals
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
		DeficitSignals: periodization.DeficitSignals{
			LoadAboveUsual: form == model.FormFatigued, RecoveryLow: in.Recovery != nil && *in.Recovery < recoveryMedium, FuelLow: fuelLow,
		},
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

// BriefFuelDay holds a completed day's intake evidence and ref(d), its reference energy.
type BriefFuelDay struct {
	energy.Day
	// FrozenEnergy is ref(d) (SCORING → Inputs): the energy target of the rule-independent plan the reader picks
	// for d (the frozen plan, with D295's recovery_off and D332's protective variant where they count), never the
	// brief's own variants, so a loosened or paused day does not feed back into the balance (vector E16). 0 when d
	// has no frozen plan. The name is A2's; the value is ref.
	FrozenEnergy float64
}

// briefFuelCounting reads the 14 completed dates, oldest first (D-14 to D-1): the days with a fasting day without a
// log as zero intake, and which of days3 (D-3, D-2, D-1) count: credible against the median of the 14, complete
// (intake_complete), and with a frozen plan.
func briefFuelCounting(history [14]BriefFuelDay) (days [14]energy.Day, counts [3]bool) {
	for i, entry := range history {
		day := entry.Day
		if day.Fasting && day.Intake == nil {
			zero := 0.
			day.Intake = &zero
		}
		days[i] = day
	}
	median := energy.MedianLogged(days[:])
	for i := range counts {
		d := len(days) - 3 + i
		counts[i] = days[d].IntakeConfirmed && history[d].FrozenEnergy > 0 && energy.CredibleIntake(days[d], median)
	}
	return days, counts
}

// BriefFuelCountingDays takes 14 completed dates, oldest first (D-14 to D-1).
func BriefFuelCountingDays(history [14]BriefFuelDay) int {
	_, counts := briefFuelCounting(history)
	count := 0
	for _, c := range counts {
		if c {
			count++
		}
	}
	return count
}

// BriefFuelGate opens when the day has a plan and two recent days count.
func BriefFuelGate(hasPlan bool, history [14]BriefFuelDay) bool {
	return hasPlan && BriefFuelCountingDays(history) >= 2
}

// The fuel term's constants (SCORING → Fuel term; D360). RYFT heuristics informed by self-report's 12–14 %
// under-reporting (Subar 2003): the margin is max(300 kcal, 15 % of the mean ref) per day, unrounded, strict <.
const (
	briefFuelMarginFloor = 300.
	briefFuelMarginShare = .15
	briefFuelGateDays    = 2
	// BriefUnderfueledTag is the N2R tag on D − 1's result the fuel term reads (fuelMultiplier < 1 on a high day).
	BriefUnderfueledTag = "underfueled_high_strain"
)

// BriefFuelTerm is the fuel term for day D (SCORING → Fuel term, Levers rule 1). Every signal is through the gate:
// with the gate closed Low, AvailRED, Guardrail, EatToPlanDays and Reasons are all empty, whatever avail says.
type BriefFuelTerm struct {
	Gate     bool // a plan and at least 2 of days3 count; also confidence.fuel measured
	Counting int  // days3 that count
	// Balance is mean(intake(d) − ref(d)) and Margin max(300, 0.15 · mean(ref(d))) over the counting days; both 0
	// when the gate is closed.
	Balance, Margin float64
	Low             bool   // fuel_low
	AvailRED        bool   // avail RED: the stance's recover and the deficit decision's row 2
	Guardrail       string // avail's state for the guardrail, YELLOW or RED; "" otherwise
	EatToPlanDays   *int   // the eat_to_plan lever's days: set only when the balance fired
	Reasons         []model.CoachReason
}

// Inputs copies the term into the brief's inputs.
func (t BriefFuelTerm) Inputs(in *BriefInputs) {
	in.FuelGate, in.FuelLow, in.AvailRED, in.EatToPlanDays, in.FuelReasons = t.Gate, t.Low, t.AvailRED, t.EatToPlanDays, t.Reasons
}

// EvaluateBriefFuel is the fuel term from the 14 completed days D-14…D-1 (oldest first, FrozenEnergy = ref(d)),
// whether D − 1's N2R result carries BriefUnderfueledTag, and the brief's availability avail
// (periodization.CompleteAvailability). fuel_low holds, with the gate open, when avail is YELLOW or RED, when D − 1
// counts and is tagged, or when the balance is below −margin. Reasons, in this order: fuel_low (the balance, whole
// kcal per day, days = counting days) when the balance fired, availability_yellow / availability_red (avail's energy
// availability, kcal per kg FFM to one decimal), underfueled_yesterday (D − 1's balance, whole kcal, 1 day) when the
// tag fired.
func EvaluateBriefFuel(hasPlan bool, history [14]BriefFuelDay, taggedYesterday bool, avail model.Availability) BriefFuelTerm {
	days, counts := briefFuelCounting(history)
	out := BriefFuelTerm{Reasons: []model.CoachReason{}}
	var balance [3]float64
	sum, ref := 0., 0.
	for i, c := range counts {
		if !c {
			continue
		}
		d := len(days) - 3 + i
		balance[i] = *days[d].Intake - history[d].FrozenEnergy
		sum += balance[i]
		ref += history[d].FrozenEnergy
		out.Counting++
	}
	out.Gate = hasPlan && out.Counting >= briefFuelGateDays
	if !out.Gate {
		return out
	}
	n := float64(out.Counting)
	out.Balance, out.Margin = sum/n, max(briefFuelMarginFloor, briefFuelMarginShare*ref/n)
	low := out.Balance < -out.Margin
	tagged := counts[2] && taggedYesterday
	guard := avail.State == periodization.AvailabilityYellow || avail.State == periodization.AvailabilityRed
	out.Low, out.AvailRED = low || tagged || guard, avail.State == periodization.AvailabilityRed
	fuel, measured := "fuel", "measured"
	if low {
		// Levers rule 1: the smallest k whose window, the newest 3 − k of days3 that count plus k days at balance 0,
		// has a mean of at least −margin. k = 3 always does.
		for k := 1; k <= 3; k++ {
			rest, count := 0., k
			for i := k; i < 3; i++ {
				if counts[i] {
					rest += balance[i]
					count++
				}
			}
			if rest/float64(count) >= -out.Margin {
				out.EatToPlanDays = &k
				break
			}
		}
		unit, value, over := "kcal_per_day", float64(BriefWhole(out.Balance)), out.Counting
		out.Reasons = append(out.Reasons, model.CoachReason{Code: "fuel_low", Pillar: &fuel, Value: &value, Unit: &unit, Days: &over, Quality: measured})
	}
	if guard {
		out.Guardrail = avail.State
		unit, code := "kcal_per_kg_ffm", "availability_yellow"
		if out.AvailRED {
			code = "availability_red"
		}
		var value *float64
		if avail.Energy != nil {
			v := math.Round(*avail.Energy*10) / 10
			value = &v
		}
		out.Reasons = append(out.Reasons, model.CoachReason{Code: code, Pillar: &fuel, Value: value, Unit: &unit, Quality: measured})
	}
	if tagged {
		unit, value, over := "kcal_per_day", float64(BriefWhole(balance[2])), 1
		out.Reasons = append(out.Reasons, model.CoachReason{Code: "underfueled_yesterday", Pillar: &fuel, Value: &value, Unit: &unit, Days: &over, Quality: measured})
	}
	return out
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
	return BriefFuelDecided(plan, yesterday, BriefPlanDecision{}, BriefPlanDecision{})
}

// BriefPlanDecision is how the brief decided a day's served plan (A3): the deficit decision and whether the class
// came from the target. The zero value is the plan as the plan computes it.
type BriefPlanDecision struct {
	Deficit    periodization.DeficitDecision
	FromTarget bool
}

// BriefFuelDecided projects the served plans, each already periodization.Variant of its rule-independent plan with
// its decision, and computes the change from yesterday as served. A deficit the brief moved is served as decided
// (loosened or paused, its reason and signals); a deficit the plan paused keeps the plan's reason (D376's projection
// for a plan saved without one); the class from the target has the source target.
func BriefFuelDecided(plan, yesterday *store.CoachBriefPlan, today, before BriefPlanDecision) *model.CoachFuel {
	if plan == nil {
		return nil
	}
	out := briefDecidedFuel(plan, today)
	if yesterday != nil {
		prev := briefDecidedFuel(yesterday, before)
		out.Delta = &model.CoachFuelDelta{
			EnergyKcal: out.EnergyKcal - prev.EnergyKcal, ProteinG: out.ProteinG - prev.ProteinG,
			CarbG: out.CarbG - prev.CarbG, FatG: out.FatG - prev.FatG,
			Reason: briefDeltaReason(out, prev),
		}
	}
	return &out
}

func briefDecidedFuel(plan *store.CoachBriefPlan, d BriefPlanDecision) model.CoachFuel {
	out := briefPlanFuel(plan)
	if d.Deficit.Moved {
		out.Deficit, out.DeficitReason, out.DeficitSignals = d.Deficit.State, d.Deficit.Reason, d.Deficit.Signals
	}
	if d.FromTarget {
		out.SessionClassSource = "target"
	}
	return out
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
	case plan.Deficit == periodization.DeficitLoosened && prev.Deficit != periodization.DeficitLoosened:
		return "deficit_loosened"
	case plan.Deficit == "active" && (prev.Deficit == "paused" || prev.Deficit == periodization.DeficitLoosened):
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
