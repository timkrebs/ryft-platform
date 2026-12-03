package periodization

import (
	"math"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

// Plans frozen without their Fit (coaching 1.2.0, before the capture saved one; X2, D360). Nothing here moves a stored
// number: the frozen plan, its baseline and forecast seed stay as captured, and only the read's variant uses these.
const (
	// The fat-loss goal adjustment's range (ValidProfile): the deficit is min(500, Base × adjustment).
	minimumFatLossAdjustment = .10
	maximumFatLossAdjustment = .20
	// rebuildTolerance absorbs float rounding when a rebuilt Fit is checked against the plan it must reproduce
	// (grams, kcal and the adjustment's ratio).
	rebuildTolerance = 1e-6
)

// RebuildFit is the Fit Plan fitted a frozen plan with, rebuilt for a row saved without one. The row fixes
// everything but the mass: Maintenance is the row's projected_kcal (the capture writes Base + 0.72 × NetExercise,
// the Fit's Maintenance), ProteinG is the plan's, the Deficit is maintenance − energy for a running fat-loss deficit
// (Plan applies no RED floor and no macro_floors raise to a running deficit) and 0 otherwise, and the carbohydrate
// ceiling is max(the class's rate × mass, the plan's carbohydrate) (any raise above the class rate, protective, YELLOW,
// RED or fueling, binds only where it equals the plan's carbohydrate). The floor is what the plan's class and
// availability fix (130 g, 3 g/kg on MODERATE and KEY, 4.5 g/kg outside GREEN, the ceiling on RACE and
// TAPER_CARB_LOAD). The floors the plan does not keep (a protective readiness, the session's fueling minimum) never
// bind at the plan's energy or above: Plan raises the energy to the smallest target whose room meets every floor. Where
// rounding makes one look held, the plan's carbohydrate is the floor. mass is the walk's mass on the day, as the
// capture read it.
//
// ok is false, and the Fit zero, when the row cannot have produced the plan: no energy, maintenance or mass, a
// running deficit outside min(500, Base × [0.10, 0.20]) with Base = maintenance − 0.72 × NetExercise, or a Fit whose
// macros at the plan's energy are not the plan's (the mass moved since the capture). The Fit then stays zero and the
// brief's fail-safe (PauseWithoutFit) is all that moves the deficit.
//
// The rebuilt Fit serves Variant as the captured one at every energy the deficit decision serves (the plan's or
// more, DecideDeficit moves only a running deficit), for every class from the target.
func RebuildFit(plan model.CoachingPlan, goal string, maintenance, mass float64, recreational bool) (Fit, bool) {
	if plan.EnergyKcal <= 0 || plan.ProteinG <= 0 || maintenance <= 0 || mass <= 0 {
		return Fit{}, false
	}
	running := 0.
	if goal == FatLoss && !plan.DeficitSuspended {
		running = maintenance - plan.EnergyKcal
		base := maintenance - energy.Compensation*plan.NetExercise
		capped := math.Abs(running-maximumDeficit) <= rebuildTolerance
		inRange := running >= minimumFatLossAdjustment*base-rebuildTolerance && running <= maximumFatLossAdjustment*base+rebuildTolerance
		if running <= 0 || running > maximumDeficit+rebuildTolerance || !capped && !inRange {
			return Fit{}, false
		}
	}
	ceiling := max(carbsPerKG(plan.SessionClass, recreational)*mass, plan.CarbsG)
	floor := minimumCarbG
	switch plan.SessionClass {
	case Race, CarbLoad:
		floor = ceiling
	case Moderate, Key:
		floor = max(floor, trainingCarbFloorGPerKG*mass)
	}
	if state := plan.Availability.State; state == AvailabilityRed || state == AvailabilityYellow {
		floor = max(floor, protectiveCarbFloorGPerKG*mass)
	}
	if floor > plan.CarbsG+rebuildTolerance {
		return Fit{}, false
	}
	fit := Fit{Maintenance: maintenance, Deficit: running, Mass: mass, ProteinG: plan.ProteinG, CarbFloorG: min(floor, plan.CarbsG), CarbCeilingG: ceiling}
	if _, carb, _ := fit.macros(plan.EnergyKcal, ceiling); carb < plan.CarbsG-rebuildTolerance {
		// A floor the plan does not keep looks held (rounding): the plan's carbohydrate is the floor.
		fit.CarbFloorG = plan.CarbsG
	}
	if _, carb, fat := fit.macros(plan.EnergyKcal, ceiling); math.Abs(carb-plan.CarbsG) > rebuildTolerance || math.Abs(fat-plan.FatG) > rebuildTolerance {
		return Fit{}, false
	}
	return fit, true
}

// PauseWithoutFit is the brief's fail-safe for a plan whose deficit runs but which reaches the read with no usable Fit
// (a frozen row RebuildFit could not rebuild): decision row 2 (availability RED) must still pause it (the owner's rule
// of 2026-12-03, RED-S safety), and without the Fit the maintenance is not known. The energy is the plan's plus the
// largest deficit it can run: E = Base + 0.72n − min(500, a × Base) with a ≤ 0.20 bounds the deficit by
// min(500, a / (1 − a) × (E − 0.72n)) = min(500, 0.25 × (E − 0.72n)), so the served energy is never below the plan's
// maintenance (and at most 0.14 × (E − 0.72n) above it, for a = 0.10). Protein stays the plan's; fat is the plan's
// or the 20 % share of the new energy, whichever is larger (Plan's percentage floor; the plan's fat already meets
// its per-kg floor); the rest is carbohydrate, with no ceiling (the class's ceiling needs the mass). Only a moved
// pause changes the plan; any other decision gives it unchanged.
func PauseWithoutFit(plan model.CoachingPlan, d DeficitDecision) model.CoachingPlan {
	out := plan
	if !d.Moved || d.State != DeficitPaused || plan.EnergyKcal <= 0 {
		return out
	}
	ratio := maximumFatLossAdjustment / (1 - maximumFatLossAdjustment)
	kcal := plan.EnergyKcal + max(0, min(maximumDeficit, ratio*(plan.EnergyKcal-energy.Compensation*plan.NetExercise)))
	fat := max(plan.FatG, fatShare*kcal/kcalFat)
	out.EnergyKcal, out.FatG = kcal, fat
	out.CarbsG = (kcal - plan.ProteinG*kcalCarbsProtein - fat*kcalFat) / kcalCarbsProtein
	out.DeficitSuspended, out.DeficitSuspendedReason = true, d.Reason
	return out
}
