package periodization

import (
	"math"

	"github.com/timkrebs/ryft/internal/model"
)

// The daily brief's plan side (SCORING.md → Daily brief → Deficit decision and Class from target; D360). The frozen
// plan (nutrition.daily_energy_states.plan) stays rule-independent; the read builds the variant served for a day from
// it and its Fit (D332's read-time-variant pattern). Nothing here moves a stored number.
const (
	// DeficitActive, DeficitLoosened, DeficitPaused and DeficitNone are CoachFuel.deficit's values.
	DeficitActive   = "active"
	DeficitLoosened = "loosened"
	DeficitPaused   = "paused"
	DeficitNone     = "none"
	// DeficitReasonSignals is the brief's own deficit_reason for two (loosened) or three (paused) coinciding signals;
	// DeficitReasonAvailability is the plan's value, which the brief reuses for its own RED (row 2).
	DeficitReasonSignals      = "signals"
	DeficitReasonAvailability = deficitAvailability

	// The deficit signals, in their served order.
	SignalLoadAboveUsual = "load_above_usual"
	SignalRecoveryLow    = "recovery_low"
	SignalFuelLow        = "fuel_low"

	// targetMidpointTenths: a strain target whose midpoint is below 9.0 makes a REST day ZONE2_LOW, else MODERATE
	// (RYFT heuristic; SCORING → Class from target, "Why 9.0").
	targetMidpointTenths = 90
)

// Fit is the arithmetic Plan fitted a day's macros with, everything a variant of that plan needs. Plan's macros are
// Fit.macros(EnergyKcal, CarbCeilingG) exactly, so a variant moves only what the brief changes. A frozen row has to
// save its Fit beside each saved plan (SCORING → What A3 implements): mass, the floors and the deficit are not in the
// plan itself.
type Fit struct {
	// Maintenance is Base + 0.72 × NetExercise (the day's measured or planned exercise).
	Maintenance float64 `json:"maintenance_kcal"`
	// Deficit is the deficit the plan runs, min(500, Base × adjustment); 0 when it runs none (another goal, or
	// paused by the plan's own reason, macro_floors included).
	Deficit float64 `json:"deficit_kcal"`
	Mass    float64 `json:"mass_kg"`
	// ProteinG is the plan's protein: equal on every variant of the day.
	ProteinG float64 `json:"protein_g"`
	// CarbFloorG and CarbCeilingG are the session-derived class's carbohydrate floor and target (Plan's carbFloor
	// and classCarb, with their protective, YELLOW, RED and fueling raises).
	CarbFloorG   float64 `json:"carb_floor_g"`
	CarbCeilingG float64 `json:"carb_ceiling_g"`
}

// macros is Plan's own fit of energy T: protein constant, fat at its floor Ff(T) = max(0.6 g/kg, 20 % of T) while
// carbohydrate is below the ceiling, carbohydrate max(floor, min(ceiling, (T − 4P − 9Ff(T)) / 4)), the rest fat.
func (f Fit) macros(kcal, ceiling float64) (protein, carb, fat float64) {
	proteinKcal := f.ProteinG * kcalCarbsProtein
	fatFloorKcal := max(fatPerKG*f.Mass*kcalFat, fatShare*kcal)
	carb = max(f.CarbFloorG, min(ceiling, (kcal-proteinKcal-fatFloorKcal)/kcalCarbsProtein))
	return f.ProteinG, carb, (kcal - proteinKcal - kcalCarbsProtein*carb) / kcalFat
}

// DeficitSignals are the brief's three signals for day D (SCORING → Deficit decision).
type DeficitSignals struct {
	LoadAboveUsual bool // form_state fatigued (D − 1's training load)
	RecoveryLow    bool // R < 34; no R is not low
	FuelLow        bool // the fuel term, through its gate
}

// List names the signals that hold, in the served order.
func (s DeficitSignals) List() []string {
	out := []string{}
	for _, x := range []struct {
		on   bool
		code string
	}{{s.LoadAboveUsual, SignalLoadAboveUsual}, {s.RecoveryLow, SignalRecoveryLow}, {s.FuelLow, SignalFuelLow}} {
		if x.on {
			out = append(out, x.code)
		}
	}
	return out
}

// DeficitDecision is the deficit served for a day.
type DeficitDecision struct {
	State string // DeficitActive, DeficitLoosened, DeficitPaused, DeficitNone
	// Reason is set when State is paused or loosened: the plan's own (nil only for a plan saved before D344, whose
	// reason the brief projects), availability for the brief's RED, or signals.
	Reason *string
	// Signals is non-empty exactly when Reason is signals; never nil.
	Signals []string
	// Moved says the brief moved a deficit the plan runs (rows 2–4): the energy is not the plan's.
	Moved bool
}

// DecideDeficit is the deficit decision's table, first applicable row wins. Only a deficit the plan runs (a fat-loss
// goal, not suspended) can move:
//  1. the plan's own reason → paused with it, the plan's energy;
//  2. the brief's availability RED (complete days, through the fuel gate) → paused, availability, maintenance;
//  3. three signals → paused, signals, maintenance;
//  4. two signals → loosened, signals, maintenance − deficit / 2;
//  5. otherwise active at the plan's deficit.
//
// A goal without a deficit is none whatever the signals. availRED must already be gated (the fuel gate open).
func DecideDeficit(plan model.CoachingPlan, goal string, availRED bool, s DeficitSignals) DeficitDecision {
	out := DeficitDecision{State: DeficitNone, Signals: []string{}}
	switch {
	case plan.DeficitSuspended:
		out.State, out.Reason = DeficitPaused, plan.DeficitSuspendedReason
	case goal != FatLoss:
	case availRED:
		reason := DeficitReasonAvailability
		out.State, out.Reason, out.Moved = DeficitPaused, &reason, true
	default:
		out.State = DeficitActive
		switch signals := s.List(); len(signals) {
		case 3:
			reason := DeficitReasonSignals
			out.State, out.Reason, out.Signals, out.Moved = DeficitPaused, &reason, signals, true
		case 2:
			reason := DeficitReasonSignals
			out.State, out.Reason, out.Signals, out.Moved = DeficitLoosened, &reason, signals, true
		}
	}
	return out
}

// ClassFromTarget is the class a day takes from the brief's strain target: only when the session-derived class is
// REST without a planned session, ZONE2_LOW for a midpoint below 9.0, else MODERATE. It returns "" when the class
// stays the session-derived one (any other class, a planned session, or no target). Never KEY_HIGH_INTENSITY,
// TAPER_CARB_LOAD or RACE.
func ClassFromTarget(sessionClass string, plannedSession bool, target *model.CoachRange) string {
	if sessionClass != Rest || plannedSession || target == nil {
		return ""
	}
	// The midpoint in tenths, (min + max) / 2 × 10, rounded: the range's ends are tenths already.
	if math.Round((target.Min+target.Max)*5) < targetMidpointTenths {
		return Zone2
	}
	return Moderate
}

// Variant is the plan served for a day: the rule-independent plan with the deficit decision's energy and the class
// from the target applied through Plan's own arithmetic (fit). Energy: maintenance − deficit / 2 when loosened,
// maintenance when the brief paused it, else the plan's. The class from the target (ZONE2_LOW or MODERATE on a REST
// day, ClassFromTarget) only raises the carbohydrate ceiling to max(the REST target, rate × mass), within that
// energy: no training floor, never more energy, never macro_floors. Protein is the plan's on every variant, the
// extra energy goes to carbohydrate up to the ceiling and only then to fat. A zero Fit (Plan fitted no macros, or a
// row saved without one) gives the plan unchanged. A held Fit (a legacy row without a reliable mass, RebuildFit: no
// mass, the carbohydrate as floor and ceiling) moves the energy only: no class from the target, which needs the mass,
// and the energy above the plan's goes to fat.
func Variant(plan model.CoachingPlan, fit Fit, d DeficitDecision, targetClass string) model.CoachingPlan {
	out := plan
	if fit.Mass <= 0 && fit.Maintenance <= 0 {
		return out
	}
	kcal, ceiling, changed := plan.EnergyKcal, fit.CarbCeilingG, false
	if d.Moved {
		switch d.State {
		case DeficitLoosened:
			kcal, changed = fit.Maintenance-fit.Deficit/2, true
		case DeficitPaused:
			kcal, changed = fit.Maintenance, true
		}
		out.DeficitSuspended, out.DeficitSuspendedReason = d.State == DeficitPaused, nil
		if d.State == DeficitPaused {
			out.DeficitSuspendedReason = d.Reason
		}
	}
	if fit.Mass > 0 && plan.SessionClass == Rest && (targetClass == Zone2 || targetClass == Moderate) {
		out.SessionClass = targetClass
		ceiling, changed = max(ceiling, carbsPerKG(targetClass, false)*fit.Mass), true
	}
	if changed {
		out.EnergyKcal = kcal
		out.ProteinG, out.CarbsG, out.FatG = fit.macros(kcal, ceiling)
	}
	return out
}
