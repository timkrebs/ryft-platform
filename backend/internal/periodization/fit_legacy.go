package periodization

import (
	"math"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

// Plans frozen without their Fit (coaching 1.2.0, before the capture saved one; X2 and Y4, D360). Nothing here moves a
// stored number: the frozen plan, its baseline and forecast seed stay as captured, and only the read's variant uses
// these.
const (
	// The fat-loss goal adjustment's range (ValidProfile): the deficit is min(500, Base × adjustment).
	minimumFatLossAdjustment = .10
	maximumFatLossAdjustment = .20
	// The body-fat range ValidProfile admits (3–65 %): Plan's fat-free mass is mass × (1 − body fat), so a fat-loss
	// protein of 2.6 × FFM lies within 2.6 × [0.35, 0.97] × mass.
	minimumFFMShare = .35
	maximumFFMShare = .97
	// rebuildTolerance absorbs float rounding when a rebuilt Fit is checked against the plan it must reproduce
	// (grams, kcal and the adjustment's ratio).
	rebuildTolerance = 1e-6
)

// RebuildFit is the Fit Plan fitted a frozen plan with, rebuilt for a row saved without one, from the row and the
// walk's mass on the day (mass, as the capture read it). ok is true only where that mass is a reliable capture-time
// mass: Plan's own equations at that mass, with no slack, give the plan. The row fixes the rest: Maintenance is the
// row's projected_kcal (the capture writes Base + 0.72 × NetExercise, the Fit's Maintenance), ProteinG is the plan's,
// the Deficit is maintenance − energy for a running fat-loss deficit (Plan applies no RED floor and no macro_floors
// raise to a running deficit) and 0 otherwise. At the mass m:
//
//   - the carbohydrate ceiling is Plan's classCarb: the class's rate × m, raised only by the floors Plan raises it with
//     (4.5 g/kg on a YELLOW or RED plan or a protective day, 130 g, the session's fueling minimum);
//   - the floor is Plan's carbFloor (the ceiling on RACE and TAPER_CARB_LOAD, 3 g/kg on MODERATE and KEY, 4.5 g/kg
//     outside GREEN or protective, 130 g, the fueling minimum), never above the plan's carbohydrate, and the plan's
//     energy is at least Plan's minimum target for those floors;
//   - the protein is Plan's (1.8 or 2.0 × m, or 2.6 × FFM with the fat-free mass in [0.35, 0.97] × m on fat loss), a
//     race day's pre-race minimum is m;
//   - the macros at the plan's energy are the plan's (1e-6).
//
// The row does not record two of the raises: the fueling minimum (the session's minutes are not saved) is taken as
// the plan's carbohydrate only where that is above every other raise and within the fueling plan's range (then every
// variant's ceiling is that amount, whatever m); a protective readiness is read from a fat-loss plan's suspension
// reason and tried both ways for another goal. On the fat-loss path with a fat-free mass the row fixes m by one
// equation only, so a second mass can reproduce it (the Codex r2 vector at 80 and 86.296 kg, E18 at 80 and 64.214
// kg): a walk reading that mass reproduces the capture exactly and is accepted (SCORING → legacy rows).
//
// When the mass is not reliable (refused, or no mass), ok is false and the Fit is the held one: a running
// fat-loss deficit whose maintenance validates keeps that maintenance and deficit, the plan's protein and its
// carbohydrate held at the frozen grams, and no mass; any other row gets the zero Fit. A row whose maintenance does
// not validate (no energy or maintenance, or a running deficit outside min(500, Base × [0.10, 0.20]) with Base =
// maintenance − 0.72 × NetExercise) gets the zero Fit too, and the brief's fail-safe (PauseWithoutFit) is all that
// moves its deficit.
//
// The rebuilt Fit serves Variant as the captured one at every energy the deficit decision serves (the plan's or
// more, DecideDeficit moves only a running deficit), for every class from the target.
func RebuildFit(plan model.CoachingPlan, goal string, maintenance, mass float64, recreational bool) (Fit, bool) {
	running, valid := legacyDeficit(plan, goal, maintenance)
	if !valid {
		return Fit{}, false
	}
	held := Fit{}
	if running > 0 {
		held = Fit{Maintenance: maintenance, Deficit: running, ProteinG: plan.ProteinG, CarbFloorG: plan.CarbsG, CarbCeilingG: plan.CarbsG}
	}
	if mass <= 0 {
		return held, false
	}
	readings := []bool{false, true}
	if goal == FatLoss && (!plan.DeficitSuspended || plan.DeficitSuspendedReason != nil) {
		// A fat-loss plan names a protective day in its reason (availability masks it, with the same 4.5 g/kg raise).
		readings = []bool{plan.DeficitSuspendedReason != nil && *plan.DeficitSuspendedReason == deficitProtective}
	}
	for _, protective := range readings {
		if fit, ok := fitAtMass(plan, goal, maintenance, running, mass, recreational, protective); ok {
			return fit, true
		}
	}
	return held, false
}

// legacyDeficit is the row's running deficit (maintenance − energy for a fat-loss plan whose deficit runs, else 0) and
// whether the row can have produced its plan at all: energy, protein and a maintenance, and a running deficit within
// min(500, Base × [0.10, 0.20]).
func legacyDeficit(plan model.CoachingPlan, goal string, maintenance float64) (float64, bool) {
	if plan.EnergyKcal <= 0 || plan.ProteinG <= 0 || maintenance <= 0 {
		return 0, false
	}
	if goal != FatLoss || plan.DeficitSuspended {
		return 0, true
	}
	running := maintenance - plan.EnergyKcal
	base := maintenance - energy.Compensation*plan.NetExercise
	capped := math.Abs(running-maximumDeficit) <= rebuildTolerance
	inRange := running >= minimumFatLossAdjustment*base-rebuildTolerance && running <= maximumFatLossAdjustment*base+rebuildTolerance
	if running <= 0 || running > maximumDeficit+rebuildTolerance || !capped && !inRange {
		return 0, false
	}
	return running, true
}

// fitAtMass is Plan's fit at mass with the protective reading given, and whether it gives the plan exactly.
func fitAtMass(plan model.CoachingPlan, goal string, maintenance, running, mass float64, recreational, protective bool) (Fit, bool) {
	tol := rebuildTolerance
	switch {
	case goal == Hypertrophy:
		if math.Abs(plan.ProteinG-2*mass) > tol {
			return Fit{}, false
		}
	case goal == FatLoss:
		if math.Abs(plan.ProteinG-1.8*mass) > tol && (plan.ProteinG < 2.6*minimumFFMShare*mass-tol || plan.ProteinG > 2.6*maximumFFMShare*mass+tol) {
			return Fit{}, false
		}
	default:
		if math.Abs(plan.ProteinG-1.8*mass) > tol {
			return Fit{}, false
		}
	}
	class, state := plan.SessionClass, plan.Availability.State
	ceiling := carbsPerKG(class, recreational) * mass
	floor := 0.
	if protective || state == AvailabilityRed || state == AvailabilityYellow {
		floor = protectiveCarbFloorGPerKG * mass
		ceiling = max(ceiling, floor)
	}
	switch class {
	case Race, CarbLoad:
		floor = ceiling
	case Moderate, Key:
		floor = max(floor, min(ceiling, trainingCarbFloorGPerKG*mass))
	}
	floor = max(floor, minimumCarbG)
	if f := plan.Fuel; f != nil {
		if f.PreRaceMinG != nil && math.Abs(*f.PreRaceMinG-mass) > tol {
			return Fit{}, false
		}
		if lo, hi := fuelingMinimumRange(f); plan.CarbsG > max(ceiling, floor)+tol && plan.CarbsG >= lo-tol && plan.CarbsG <= hi+tol {
			// The fueling minimum binds above every other raise: Plan's floor and ceiling are both it.
			floor = plan.CarbsG
		} else {
			floor = max(floor, value(f.PreRaceMinG, 0))
		}
	}
	ceiling = max(ceiling, floor)
	if floor > plan.CarbsG+tol {
		return Fit{}, false
	}
	floorKcal := plan.ProteinG*kcalCarbsProtein + kcalCarbsProtein*floor
	if plan.EnergyKcal < max(floorKcal+fatPerKG*mass*kcalFat, floorKcal/(1-fatShare))-tol {
		return Fit{}, false
	}
	fit := Fit{Maintenance: maintenance, Deficit: running, Mass: mass, ProteinG: plan.ProteinG, CarbFloorG: floor, CarbCeilingG: ceiling}
	if _, carb, fat := fit.macros(plan.EnergyKcal, ceiling); math.Abs(carb-plan.CarbsG) > tol || math.Abs(fat-plan.FatG) > tol {
		return Fit{}, false
	}
	return fit, true
}

// fuelingMinimumRange is the range of the fueling minimum a saved fueling plan admits (fueling, fuelingMinimumG): the
// pre-race minimum plus 30 g/h for 60–150 minutes or 60 g/h for more than 150 (up to the 1,440 minutes feedback
// admits); a race day under an hour carries no hourly rate.
func fuelingMinimumRange(f *model.FuelingPlan) (lo, hi float64) {
	pre := value(f.PreRaceMinG, 0)
	switch {
	case f.CarbMinGPerH >= 60:
		return pre + f.CarbMinGPerH*150/60, pre + f.CarbMinGPerH*1440/60
	case f.CarbMinGPerH > 0:
		return pre + f.CarbMinGPerH, pre + f.CarbMinGPerH*150/60
	}
	return pre, pre
}

// PauseWithoutFit is the brief's fail-safe for a plan whose deficit runs but which reaches the read with neither a
// Fit nor a validated maintenance (a frozen row RebuildFit refused whose projected_kcal doesn't validate): decision
// row 2 (availability RED) must still pause it (the owner's rule of 2026-12-03, RED-S safety), and it must never serve
// above the true maintenance. E = Base + 0.72n − d with d = min(500, a × Base) and a ≥ 0.10 bounds the deficit from
// below by min(500, a / (1 − a) × (E − 0.72n)) ≥ min(500, (E − 0.72n) / 9), so the served energy E + min(500, (E −
// 0.72n) / 9) is above the plan and never above its maintenance. Protein and carbohydrate stay the plan's (the class
// ceiling needs the mass, and every mass the row admits had a ceiling at or above the frozen grams); the rest goes to
// fat, as Plan does above a class ceiling. Only a moved pause changes the plan; any other decision gives it unchanged.
func PauseWithoutFit(plan model.CoachingPlan, d DeficitDecision) model.CoachingPlan {
	if !d.Moved || d.State != DeficitPaused || plan.EnergyKcal <= 0 {
		return plan
	}
	ratio := minimumFatLossAdjustment / (1 - minimumFatLossAdjustment)
	kcal := plan.EnergyKcal + max(0, min(maximumDeficit, ratio*(plan.EnergyKcal-energy.Compensation*plan.NetExercise)))
	return Variant(plan, Fit{Maintenance: kcal, ProteinG: plan.ProteinG, CarbFloorG: plan.CarbsG, CarbCeilingG: plan.CarbsG}, d, "")
}
