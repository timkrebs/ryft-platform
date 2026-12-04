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

// A row that cannot have produced its plan at the walk's mass rebuilds no Fit with a mass (ok false). Where the row's
// maintenance still validates (a running deficit in min(500, Base × [0.10, 0.20])), the Fit is the held one: that
// maintenance and deficit, the plan's protein, the carbohydrate held at the plan's grams (floor = ceiling) and no mass,
// so nothing that needs the mass can use it. Otherwise it is zero and only the fail-safe moves the deficit.
func TestRebuildFitRefusesARowThatDoesNotProduceThePlan(t *testing.T) {
	plan, _ := PlanWithFit(e18())
	for _, tt := range []struct {
		name              string
		plan              model.CoachingPlan
		maintenance, mass float64
		held              bool
	}{
		// The walk's mass moved since the capture: at 75 kg the REST ceiling 3.5 × 75 = 262.5 g and the fat floor
		// 0.6 × 75 = 45 g give 231.5 g of carbohydrate at 1,955 kcal, not the plan's 224.75 g. The maintenance holds.
		{"mass moved", plan, 2300, 75, true},
		{"no mass", plan, 2300, 0, true},
		// A deficit of 2,600 − 1,955 = 645 kcal is above the 500 kcal cap.
		{"deficit above the cap", plan, 2600, 80, false},
		// 2,000 − 1,955 = 45 kcal is 2.25 % of the base, below the 10 % adjustment.
		{"deficit below the adjustment range", plan, 2000, 80, false},
		// The projection is below the plan's energy: no deficit runs there.
		{"no deficit", plan, 1900, 80, false},
		{"no projection", plan, 0, 80, false},
		{"no energy", model.CoachingPlan{}, 2300, 80, false},
	} {
		fit, ok := RebuildFit(tt.plan, FatLoss, tt.maintenance, tt.mass, false)
		want := Fit{}
		if tt.held {
			want = Fit{Maintenance: 2300, Deficit: 345, ProteinG: 156, CarbFloorG: 224.75, CarbCeilingG: 224.75}
		}
		if ok || fit.Mass != 0 || !nearTol(fit.Maintenance, want.Maintenance, 1e-9) || !nearTol(fit.Deficit, want.Deficit, 1e-9) ||
			fit.ProteinG != want.ProteinG || fit.CarbFloorG != want.CarbFloorG || fit.CarbCeilingG != want.CarbCeilingG {
			t.Errorf("%s: rebuilt %+v (ok %v), want %+v", tt.name, fit, ok, want)
		}
	}
}

// codexR2 is the Codex r2 vector (Y4, #324): a 1.2.0 REST plan frozen at 80 kg, fat-free mass 60 kg, maintenance
// 2,600 (base 2,600, no exercise), the default 15 % deficit of 390: 2,210 kcal, protein 2.6 × 60 = 156 g, the REST
// ceiling 3.5 × 80 = 280 g binds (the fat floor max(0.6 × 80, 20 % × 2,210 / 9) = 49.1 g leaves 286 g of room), fat
// (2,210 − 624 − 1,120) / 9 = 51.78 g.
func codexR2() Input {
	in := e18()
	in.Base = 2600
	return in
}

// Y4 (Codex r2): the ceiling max(rate × mass, the plan's carbohydrate) hid a moved mass. At 75 kg it is max(262.5,
// 280) = 280, so the macros at 2,210 reproduce the plan and the paused ZONE2_LOW variant served 4.5 × 75 = 337.5 g
// instead of the capture's 360. RebuildFit accepts a mass only where Plan's own equations at that mass, with no
// slack, give the plan.
func TestRebuildFitRefusesAMassTheCeilingHid(t *testing.T) {
	plan, captured := PlanWithFit(codexR2())
	if !nearTol(plan.EnergyKcal, 2210, 1e-9) || plan.ProteinG != 156 || !nearTol(plan.CarbsG, 280, 1e-9) || !nearTol(plan.FatG, 466./9, 1e-9) {
		t.Fatalf("vector drifted: %+v", plan)
	}
	availability := DeficitReasonAvailability
	red := DeficitDecision{State: DeficitPaused, Reason: &availability, Signals: []string{}, Moved: true}
	decisions := []DeficitDecision{
		DecideDeficit(plan, FatLoss, false, DeficitSignals{}), red,
		DecideDeficit(plan, FatLoss, false, DeficitSignals{RecoveryLow: true, FuelLow: true}),
		DecideDeficit(plan, FatLoss, false, DeficitSignals{LoadAboveUsual: true, RecoveryLow: true, FuelLow: true}),
	}
	t.Run("(a) 75 kg is refused and serves the plan's own class with the carbohydrate held", func(t *testing.T) {
		fit, ok := RebuildFit(plan, FatLoss, 2600, 75, false)
		if ok {
			t.Fatalf("75 kg accepted: %+v (the capture was 80 kg)", fit)
		}
		// The captured fit's pause for the plan's own class: 2,600 / 156 / 280 / (2,600 − 624 − 1,120) / 9 = 95.11.
		got, want := Variant(plan, fit, red, Zone2), Variant(plan, captured, red, "")
		if !nearTol(want.EnergyKcal, 2600, 1e-9) || !nearTol(want.CarbsG, 280, 1e-9) || !nearTol(want.FatG, 856./9, 1e-9) {
			t.Fatalf("captured pause drifted: %+v", want)
		}
		if !nearTol(got.EnergyKcal, want.EnergyKcal, 1e-6) || got.ProteinG != want.ProteinG || !nearTol(got.CarbsG, want.CarbsG, 1e-6) ||
			!nearTol(got.FatG, want.FatG, 1e-6) || got.SessionClass != Rest || !got.DeficitSuspended {
			t.Fatalf("served %v / %v / %v / %v %s, want the captured REST pause 2,600 / 156 / 280 / 95.11",
				got.EnergyKcal, got.ProteinG, got.CarbsG, got.FatG, got.SessionClass)
		}
		for _, d := range decisions {
			for _, class := range []string{"", Zone2, Moderate} {
				if got := Variant(plan, fit, d, class); got.CarbsG > 280+1e-9 || got.EnergyKcal > 2600+1e-9 || got.ProteinG != 156 {
					t.Fatalf("%+v class %q: served %v / %v / %v, above the frozen 280 g or the maintenance", d, class, got.EnergyKcal, got.ProteinG, got.CarbsG)
				}
			}
		}
	})
	t.Run("(b) 80 kg rebuilds the captured fit", func(t *testing.T) {
		fit, ok := RebuildFit(plan, FatLoss, 2600, 80, false)
		if !ok || fit != captured {
			t.Fatalf("rebuilt %+v (ok %v), captured %+v", fit, ok, captured)
		}
		// The paused ZONE2_LOW variant: ceiling 4.5 × 80 = 360 g, room (2,600 − 624 − 520) / 4 = 364, fat (2,600 −
		// 624 − 1,440) / 9 = 59.56 g.
		got := Variant(plan, fit, red, Zone2)
		if !nearTol(got.EnergyKcal, 2600, 1e-9) || !nearTol(got.CarbsG, 360, 1e-9) || !nearTol(got.FatG, 536./9, 1e-9) || got.SessionClass != Zone2 {
			t.Fatalf("served %v / %v / %v %s, want 2,600 / 360 / 59.56 ZONE2_LOW", got.EnergyKcal, got.CarbsG, got.FatG, got.SessionClass)
		}
	})
	t.Run("the row's second mass is accepted as the walk's mass", func(t *testing.T) {
		// The row fixes the mass by one equation only. At 466 / 5.4 = 86.296 kg the fat floor 0.6 × m = 51.78 g binds
		// and the room (2,210 − 624 − 466) / 4 = 280 g is below the ceiling 3.5 × m = 302 g: Plan at that mass gives
		// the plan exactly, so a walk reading it is reproduced, and RebuildFit takes it (SCORING → legacy rows).
		mass := 466. / 5.4
		fit, ok := RebuildFit(plan, FatLoss, 2600, mass, false)
		if !ok || fit.Mass != mass || !nearTol(fit.CarbCeilingG, 3.5*mass, 1e-9) {
			t.Fatalf("rebuilt %+v (ok %v)", fit, ok)
		}
	})
}

// Y4, the fallback with a validated maintenance: E18's row (projected_kcal 2,300, the plan 1,955 / 156 / 224.75 / 48)
// read with a backfilled 75 kg is refused, and the held Fit serves every decision at the row's maintenance: RED and
// three signals 2,300 kcal, two signals 2,300 − 345 / 2 = 2,127.5; protein 156 g, carbohydrate held at 224.75 g, the
// rest fat: (2,300 − 624 − 899) / 9 = 86.33 g and (2,127.5 − 624 − 899) / 9 = 67.17 g. The plan's own class (REST).
func TestHeldFitServesE18AtTheRowsMaintenance(t *testing.T) {
	plan, _ := PlanWithFit(e18())
	fit, ok := RebuildFit(plan, FatLoss, 2300, 75, false)
	if ok {
		t.Fatalf("75 kg accepted: %+v", fit)
	}
	availability := DeficitReasonAvailability
	for _, tt := range []struct {
		name            string
		d               DeficitDecision
		kcal, carb, fat float64
	}{
		{"RED", DeficitDecision{State: DeficitPaused, Reason: &availability, Signals: []string{}, Moved: true}, 2300, 224.75, 777. / 9},
		{"three signals", DecideDeficit(plan, FatLoss, false, DeficitSignals{LoadAboveUsual: true, RecoveryLow: true, FuelLow: true}), 2300, 224.75, 777. / 9},
		{"two signals", DecideDeficit(plan, FatLoss, false, DeficitSignals{LoadAboveUsual: true, RecoveryLow: true}), 2127.5, 224.75, 604.5 / 9},
		{"active", DecideDeficit(plan, FatLoss, false, DeficitSignals{}), 1955, 224.75, 48},
	} {
		got := Variant(plan, fit, tt.d, Zone2)
		if !nearTol(got.EnergyKcal, tt.kcal, 1e-9) || got.ProteinG != 156 || !nearTol(got.CarbsG, tt.carb, 1e-9) || !nearTol(got.FatG, tt.fat, 1e-9) || got.SessionClass != Rest {
			t.Errorf("%s: %v / %v / %v / %v %s, want %v / 156 / %v / %v REST", tt.name, got.EnergyKcal, got.ProteinG, got.CarbsG, got.FatG, got.SessionClass, tt.kcal, tt.carb, tt.fat)
		}
	}
}

// Without a validated maintenance the fail-safe pauses at the plan's energy plus the smallest deficit a 10 %
// adjustment can run: E = B + 0.72n − d with d ≥ min(500, 0.10 × B) and B = (E − 0.72n + d), so d ≥ min(500, (E −
// 0.72n) / 9), and E + min(500, (E − 0.72n) / 9) is never above the maintenance. E18: 1,955 + 1,955 / 9 = 2,172.22
// kcal (2,300 the true maintenance), protein 156 g, carbohydrate held at 224.75 g, fat (2,172.22 − 624 − 899) / 9 =
// 72.14 g.
func TestPauseWithoutFitE18(t *testing.T) {
	plan, _ := PlanWithFit(e18())
	availability := DeficitReasonAvailability
	d := DecideDeficit(plan, FatLoss, true, DeficitSignals{})
	if d.State != DeficitPaused || !d.Moved || d.Reason == nil || *d.Reason != availability {
		t.Fatalf("decision %+v", d)
	}
	got := PauseWithoutFit(plan, d)
	kcal := 1955 + 1955./9
	if !nearTol(got.EnergyKcal, kcal, 1e-9) || got.ProteinG != 156 || !nearTol(got.CarbsG, 224.75, 1e-9) || !nearTol(got.FatG, (kcal-624-899)/9, 1e-9) {
		t.Fatalf("%v / %v / %v / %v, want 2,172.22 / 156 / 224.75 / 72.14", got.EnergyKcal, got.ProteinG, got.CarbsG, got.FatG)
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

// The fail-safe never serves above the maintenance of any plan Plan can freeze with a running deficit, nor below
// the plan: every adjustment in [0.10, 0.20], bases across the 500 kcal cap, with and without exercise. Protein and
// carbohydrate are the plan's. The Codex r2 vector (2,210 kcal, maintenance 2,600) served 2,710 before Y4.
func TestPauseWithoutFitNeverServesAboveMaintenance(t *testing.T) {
	plan, fit := PlanWithFit(codexR2())
	availability := DeficitReasonAvailability
	red := DeficitDecision{State: DeficitPaused, Reason: &availability, Signals: []string{}, Moved: true}
	if got := PauseWithoutFit(plan, red); got.EnergyKcal > fit.Maintenance || !nearTol(got.EnergyKcal, 2210+2210./9, 1e-9) || got.CarbsG != plan.CarbsG {
		t.Fatalf("Codex r2 vector: served %v / %v g carbohydrate, want 2,455.56 (≤ 2,600) / 280", got.EnergyKcal, got.CarbsG)
	}
	for _, adjustment := range []float64{.10, .15, .20} {
		for _, base := range []float64{1800, 2300, 2500, 3150, 4000, 5000, 6000} {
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
				if got.EnergyKcal > fit.Maintenance+1e-9 || got.EnergyKcal <= plan.EnergyKcal || got.ProteinG != plan.ProteinG || got.CarbsG != plan.CarbsG {
					t.Errorf("adjustment %v base %v net %v: served %v, maintenance %v, plan %v", a, base, net, got.EnergyKcal, fit.Maintenance, plan.EnergyKcal)
				}
			}
		}
	}
}
