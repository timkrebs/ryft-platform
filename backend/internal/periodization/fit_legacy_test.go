package periodization

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

// X2 (D360): a plan frozen by coaching 1.2.0 carries no Fit. RebuildFit rebuilds it from the row (projected_kcal is
// the Fit's maintenance) and the day's mass; PauseWithoutFit is the brief's fail-safe where it cannot.

func nearTol(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// E18 through the legacy path: the 1.2.0 row of E18's body (projected_kcal 2,300, the plan 1,955 / 156 / 224.75 / 48)
// rebuilds E18's own Fit, so the brief serves E18 (c) and (d) exactly as from a 1.3.0 row.
func TestRebuildFitE18ThroughTheLegacyPath(t *testing.T) {
	plan, want := PlanWithFit(e18())
	// The row: the plan alone, projected_kcal = Base + 0.72 × 0 = 2,300, the walk's mass 80 kg.
	fit, ok := RebuildFit(plan, FatLoss, 2300, 80, false)
	if !ok {
		t.Fatal("E18's 1.2.0 row did not rebuild")
	}
	// Maintenance 2,300; deficit 2,300 − 1,955 = 345 (15 % of 2,300); protein 156; REST ceiling 3.5 × 80 = 280 g;
	// floor 130 g (REST, GREEN; the plan's 224.75 g is above it).
	if !nearTol(fit.Maintenance, 2300, 1e-9) || !nearTol(fit.Deficit, 345, 1e-9) || fit.Mass != 80 || fit.ProteinG != 156 ||
		fit.CarbCeilingG != 280 || fit.CarbFloorG != 130 {
		t.Fatalf("rebuilt %+v", fit)
	}
	if !nearTol(fit.Deficit, want.Deficit, 1e-9) || fit.Maintenance != want.Maintenance || fit.CarbCeilingG != want.CarbCeilingG || fit.CarbFloorG != want.CarbFloorG {
		t.Fatalf("rebuilt %+v, captured %+v", fit, want)
	}
	availability, signals := DeficitReasonAvailability, DeficitReasonSignals
	for _, tt := range []struct {
		name string
		// E18 (d) row 2, target 6.0–10.0 (ZONE2_LOW, ceiling 4.5 × 80 = 360 g): maintenance 2,300, fat 20 % = 460 kcal
		// = 51.1 g, carbohydrate (2,300 − 624 − 460) / 4 = 304 g. E18 (c), target 5.5–9.5 (ZONE2_LOW): 2,300 − 345 / 2
		// = 2,127.5, fat at 0.6 × 80 = 48 g (432 kcal > 20 % = 425.5), carbohydrate (2,127.5 − 624 − 432) / 4 =
		// 267.875 g (the 172.5 kcal all carbohydrate). Active on REST's own 280 g ceiling: the frozen plan.
		d               DeficitDecision
		class           string
		kcal, carb, fat float64
	}{
		{"active", DeficitDecision{State: DeficitActive, Signals: []string{}}, "", 1955, 224.75, 48},
		{"E18 (d) paused for availability", DeficitDecision{State: DeficitPaused, Reason: &availability, Signals: []string{}, Moved: true}, Zone2, 2300, 304, 460. / 9},
		{"E18 (c) loosened", DeficitDecision{State: DeficitLoosened, Reason: &signals, Signals: []string{SignalLoadAboveUsual, SignalRecoveryLow}, Moved: true}, Zone2, 2127.5, 267.875, 48},
	} {
		got := Variant(plan, fit, tt.d, tt.class)
		if !nearTol(got.EnergyKcal, tt.kcal, 1e-9) || got.ProteinG != 156 || !nearTol(got.CarbsG, tt.carb, 1e-9) || !nearTol(got.FatG, tt.fat, 1e-9) {
			t.Fatalf("%s: %v / %v / %v / %v, want %v / 156 / %v / %v", tt.name, got.EnergyKcal, got.ProteinG, got.CarbsG, got.FatG, tt.kcal, tt.carb, tt.fat)
		}
	}
}

// The rebuilt Fit serves Variant exactly as the captured one, for every decision and class from the target, on the
// plans Plan produces: deficit days (default and the 500 kcal cap), session classes with their training floor and a
// fueling minimum, a RED and a YELLOW plan, the sick variant, a protective readiness, hypertrophy, a race day and a
// macro_floors pause.
func TestRebuildFitServesEveryVariantAsTheCapturedFit(t *testing.T) {
	session := func(in Input, minutes, net float64) Input {
		in.Minutes, in.NetExercise = minutes, net
		return in
	}
	yellow, red, sick, fatigue, hyper, race, floors := e18(), e18(), e18(), e18(), e18(), e18(), e18()
	yellow.Availability.State = AvailabilityYellow
	red.Availability.State = AvailabilityRed
	sick.StatusSick = true
	fatigue.Readiness = ReadinessFatigue
	hyper.Profile.Goal = Hypertrophy
	hyperFatigue := hyper
	hyperFatigue.Readiness = ReadinessFatigue
	raceDay := "2026-10-04"
	race.Profile = model.GoalProfile{Goal: Marathon, RaceDate: &raceDay}
	race.Day, _ = time.Parse(time.DateOnly, raceDay)
	floors.Base = 1500
	light := e18()
	light.Mass, light.FFM = 50, 40
	for _, tt := range []struct {
		name string
		in   Input
	}{
		{"E18 rest", e18()},
		{"F2 at the 500 kcal cap", f2()},
		{"E18 moderate 50 min", session(e18(), 50, 400)},
		{"E18 key 100 min with fueling", session(e18(), 100, 900)},
		{"light body, key 240 min (fueling 240 g)", session(light, 240, 1800)},
		{"YELLOW", yellow},
		{"RED", red},
		{"sick", sick},
		{"protective readiness", fatigue},
		{"hypertrophy", hyper},
		{"hypertrophy, protective readiness", hyperFatigue},
		{"race day", race},
		{"macro_floors", floors},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan, want := PlanWithFit(tt.in)
			maintenance := tt.in.Base + energy.Compensation*tt.in.NetExercise
			fit, ok := RebuildFit(plan, tt.in.Profile.Goal, maintenance, tt.in.Mass, tt.in.Profile.Recreational)
			if !ok {
				t.Fatalf("did not rebuild %+v (captured %+v)", plan, want)
			}
			if fit.Maintenance != want.Maintenance || !nearTol(fit.Deficit, want.Deficit, 1e-9) || fit.Mass != want.Mass ||
				fit.ProteinG != want.ProteinG || !nearTol(fit.CarbCeilingG, want.CarbCeilingG, 1e-9) {
				t.Fatalf("rebuilt %+v, captured %+v", fit, want)
			}
			// Every decision the table gives the plan: active (or the plan's own), availability RED, two and three
			// signals. A suspended plan or another goal never moves (row 1, none).
			for _, d := range []DeficitDecision{
				DecideDeficit(plan, tt.in.Profile.Goal, false, DeficitSignals{}),
				DecideDeficit(plan, tt.in.Profile.Goal, true, DeficitSignals{}),
				DecideDeficit(plan, tt.in.Profile.Goal, false, DeficitSignals{RecoveryLow: true, FuelLow: true}),
				DecideDeficit(plan, tt.in.Profile.Goal, false, DeficitSignals{LoadAboveUsual: true, RecoveryLow: true, FuelLow: true}),
			} {
				for _, class := range []string{"", Zone2, Moderate} {
					got, exact := Variant(plan, fit, d, class), Variant(plan, want, d, class)
					if !nearTol(got.EnergyKcal, exact.EnergyKcal, 1e-6) || got.ProteinG != exact.ProteinG ||
						!nearTol(got.CarbsG, exact.CarbsG, 1e-6) || !nearTol(got.FatG, exact.FatG, 1e-6) ||
						got.SessionClass != exact.SessionClass || got.DeficitSuspended != exact.DeficitSuspended {
						t.Fatalf("%s %+v class %q: rebuilt %+v, captured %+v (fits %+v, %+v)", tt.name, d, class, got, exact, fit, want)
					}
					if got.EnergyKcal < plan.EnergyKcal {
						t.Fatalf("%s %+v: served %v below the plan's %v", tt.name, d, got.EnergyKcal, plan.EnergyKcal)
					}
				}
			}
		})
	}
}

// A row that cannot have produced its plan rebuilds nothing: the Fit stays zero and only the fail-safe moves the
// deficit.
func TestRebuildFitRefusesARowThatDoesNotProduceThePlan(t *testing.T) {
	plan, _ := PlanWithFit(e18())
	for _, tt := range []struct {
		name              string
		plan              model.CoachingPlan
		maintenance, mass float64
	}{
		// The walk's mass moved since the capture: 0.6 × 75 = 45 g is not the plan's 48 g of fat.
		{"mass moved", plan, 2300, 75},
		// A deficit of 2,600 − 1,955 = 645 kcal is above the 500 kcal cap.
		{"deficit above the cap", plan, 2600, 80},
		// 2,000 − 1,955 = 45 kcal is 2.25 % of the base, below the 10 % adjustment.
		{"deficit below the adjustment range", plan, 2000, 80},
		// The projection is below the plan's energy: no deficit runs there.
		{"no deficit", plan, 1900, 80},
		{"no projection", plan, 0, 80},
		{"no mass", plan, 2300, 0},
		{"no energy", model.CoachingPlan{}, 2300, 80},
	} {
		if fit, ok := RebuildFit(tt.plan, FatLoss, tt.maintenance, tt.mass, false); ok || fit != (Fit{}) {
			t.Errorf("%s: rebuilt %+v", tt.name, fit)
		}
	}
}

// The fail-safe's arithmetic on E18's plan (1,955 / 156 / 224.75 / 48, no exercise): the largest deficit a fat-loss
// plan of 1,955 kcal can run is min(500, 0.20 / 0.80 × 1,955) = 488.75 kcal (a 20 % adjustment on a base of 2,443.75),
// so 2,443.75 kcal, 143.75 above E18's maintenance and never below a plan's: fat max(48, 20 % × 2,443.75 / 9 = 54.31)
// g, protein 156 g, carbohydrate (2,443.75 − 624 − 488.75) / 4 = 332.75 g.
func TestPauseWithoutFitE18(t *testing.T) {
	plan, _ := PlanWithFit(e18())
	availability := DeficitReasonAvailability
	d := DecideDeficit(plan, FatLoss, true, DeficitSignals{})
	if d.State != DeficitPaused || !d.Moved || d.Reason == nil || *d.Reason != availability {
		t.Fatalf("decision %+v", d)
	}
	got := PauseWithoutFit(plan, d)
	if !nearTol(got.EnergyKcal, 2443.75, 1e-9) || got.ProteinG != 156 || !nearTol(got.FatG, 488.75/9, 1e-9) || !nearTol(got.CarbsG, 332.75, 1e-9) {
		t.Fatalf("%v / %v / %v / %v, want 2,443.75 / 156 / 332.75 / 54.31", got.EnergyKcal, got.ProteinG, got.CarbsG, got.FatG)
	}
	if !got.DeficitSuspended || got.DeficitSuspendedReason == nil || *got.DeficitSuspendedReason != availability {
		t.Fatalf("not suspended for availability: %+v", got)
	}
	if !nearTol(got.ProteinG*4+got.CarbsG*4+got.FatG*9, got.EnergyKcal, 1e-9) {
		t.Fatalf("macros %v kcal, energy %v", got.ProteinG*4+got.CarbsG*4+got.FatG*9, got.EnergyKcal)
	}
	// Anything but a moved pause gives the plan unchanged.
	for _, other := range []DeficitDecision{DecideDeficit(plan, FatLoss, false, DeficitSignals{}), DecideDeficit(plan, Hypertrophy, true, DeficitSignals{})} {
		if unchanged := PauseWithoutFit(plan, other); fmt.Sprint(unchanged) != fmt.Sprint(plan) {
			t.Fatalf("%+v moved the plan: %+v", other, unchanged)
		}
	}
}

// The fail-safe never serves below the maintenance of any plan Plan can freeze with a running deficit: every
// adjustment in [0.10, 0.20], bases across the 500 kcal cap, with and without exercise. Protein is the plan's.
func TestPauseWithoutFitNeverLeavesADeficit(t *testing.T) {
	for _, adjustment := range []float64{.10, .15, .20} {
		for _, base := range []float64{1800, 2300, 2500, 3150, 4000} {
			for _, net := range []float64{0, 400} {
				a := adjustment
				in := e18()
				in.Profile.GoalAdjustment, in.Base, in.NetExercise, in.Minutes = &a, base, net, 0
				plan, fit := PlanWithFit(in)
				if plan.DeficitSuspended {
					continue
				}
				availability := DeficitReasonAvailability
				got := PauseWithoutFit(plan, DeficitDecision{State: DeficitPaused, Reason: &availability, Signals: []string{}, Moved: true})
				if got.EnergyKcal < fit.Maintenance-1e-9 || got.EnergyKcal < plan.EnergyKcal || got.ProteinG != plan.ProteinG {
					t.Errorf("adjustment %v base %v net %v: served %v, maintenance %v, plan %v", a, base, net, got.EnergyKcal, fit.Maintenance, plan.EnergyKcal)
				}
			}
		}
	}
}
