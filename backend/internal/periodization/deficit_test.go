package periodization

import (
	"math"
	"reflect"
	"testing"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func whole(v float64) int { return int(math.Round(v)) }

// e18 is SCORING → Class from target's body: 80 kg, fat-free mass 60 kg, base 2,300 kcal, FAT_LOSS_RECOMP at the
// default 15 % (deficit 345), availability GREEN, no session. Maintenance 2,300, protein 2.6 × 60 = 156 g.
func e18() Input {
	return Input{Profile: model.GoalProfile{Goal: FatLoss}, Mass: 80, FFM: 60, Base: 2300,
		Availability: model.Availability{State: AvailabilityGreen}}
}

// f2 is F2's assumed body (SCORING → F2's fuel block): 90 kg, fat-free mass 70 kg, base 3,150 kcal, a 20 %
// adjustment, so the deficit is the 500 kcal cap and the frozen REST plan 2,650 kcal; protein 2.6 × 70 = 182 g.
func f2() Input {
	adjustment := .20
	return Input{Profile: model.GoalProfile{Goal: FatLoss, GoalAdjustment: &adjustment}, Mass: 90, FFM: 70, Base: 3150,
		Availability: model.Availability{State: AvailabilityGreen}}
}

type macros struct{ kcal, protein, carb, fat float64 }

func macrosOf(p model.CoachingPlan) macros { return macros{p.EnergyKcal, p.ProteinG, p.CarbsG, p.FatG} }

func (m macros) near(o macros) bool {
	return near(m.kcal, o.kcal) && near(m.protein, o.protein) && near(m.carb, o.carb) && near(m.fat, o.fat)
}

// served builds the brief's variant for a day from Plan's own input: the frozen plan, its fit, the decision and the
// class from the target.
func served(in Input, availRED bool, s DeficitSignals, target *model.CoachRange) (model.CoachingPlan, DeficitDecision) {
	plan, fit := Plan(in), FitOf(in)
	d := DecideDeficit(plan, in.Profile.Goal, availRED, s)
	return Variant(plan, fit, d, ClassFromTarget(plan.SessionClass, in.Session != nil, target)), d
}

// SCORING → Class from target, vectors (a)–(d) on E18's body, pinned against periodization.Plan at 2026-12-03.
func TestBriefDeficitVectorsE18(t *testing.T) {
	signals := func(load, recovery, fuel bool) DeficitSignals {
		return DeficitSignals{LoadAboveUsual: load, RecoveryLow: recovery, FuelLow: fuel}
	}
	red := e18()
	red.Availability = model.Availability{State: AvailabilityRed}
	session := e18()
	session.Minutes, session.NetExercise = 60, 400
	for _, tt := range []struct {
		name     string
		in       Input
		availRED bool
		signals  DeficitSignals
		target   model.CoachRange
		class    string
		state    string
		reason   string
		list     []string
		want     macros
		served   [4]int
	}{
		// (a) R 72, neutral, fuel within margin: build 11.2–15.2, MODERATE from the target (mid 13.2). n = 0: active.
		// The room (1,955 − 624 − 432) / 4 = 224.75 g binds below MODERATE's ceiling (480 g) and REST's (280 g); fat
		// is its floor, 0.6 × 80 × 9 = 432 kcal = 48 g.
		{"a rest day", e18(), false, signals(false, false, false), model.CoachRange{Min: 11.2, Max: 15.2}, Moderate,
			DeficitActive, "", []string{}, macros{1955, 156, 224.75, 48}, [4]int{1955, 156, 225, 48}},
		// (a) on a recorded 60-minute moderate session: MODERATE from the session, net exercise 400, maintenance
		// 2,300 + 0.72 × 400 = 2,588, the same 345 deficit: 2,243 kcal; fat floor 20 % of 2,243 = 448.6 kcal
		// (49.84 g); carbohydrate (2,243 − 624 − 448.6) / 4 = 292.6 g. 67.85 g more than the rest day, same protein.
		{"a session day", session, false, signals(false, false, false), model.CoachRange{Min: 11.2, Max: 15.2}, Moderate,
			DeficitActive, "", []string{}, macros{2243, 156, 292.6, 448.6 / 9}, [4]int{2243, 156, 293, 50}},
		// (b) R 72, fatigued: hold 9.7–13.7 (mid 11.7, MODERATE). n = 1: active, as (a).
		{"b one signal", e18(), false, signals(true, false, false), model.CoachRange{Min: 9.7, Max: 13.7}, Moderate,
			DeficitActive, "", []string{}, macros{1955, 156, 224.75, 48}, [4]int{1955, 156, 225, 48}},
		// (c) R 30, fatigued: ease 5.5–9.5 (mid 7.5, ZONE2_LOW). n = 2: loosened, 2,300 − 345 / 2 = 2,127.5 kcal;
		// the 172.5 kcal are all carbohydrate, (2,127.5 − 624 − 432) / 4 = 267.875 g (+43.125 g); fat 48 g.
		{"c two signals", e18(), false, signals(true, true, false), model.CoachRange{Min: 5.5, Max: 9.5}, Zone2,
			DeficitLoosened, DeficitReasonSignals, []string{SignalLoadAboveUsual, SignalRecoveryLow},
			macros{2127.5, 156, 267.875, 48}, [4]int{2128, 156, 268, 48}},
		// (c′) as (c) with fuel low: ease 4.5–8.5 (mid 6.5, ZONE2_LOW). n = 3: paused at maintenance 2,300; fat floor
		// 20 % of 2,300 = 460 kcal (51.1 g), carbohydrate (2,300 − 624 − 460) / 4 = 304 g < ZONE2_LOW's 360 g.
		{"c' three signals", e18(), false, signals(true, true, true), model.CoachRange{Min: 4.5, Max: 8.5}, Zone2,
			DeficitPaused, DeficitReasonSignals, []string{SignalLoadAboveUsual, SignalRecoveryLow, SignalFuelLow},
			macros{2300, 156, 304, 460. / 9}, [4]int{2300, 156, 304, 51}},
		// (d) R 72, neutral, avail RED: recover 6.0–10.0 (mid 8.0, ZONE2_LOW). The plan's own availability RED too
		// (row 1, the usual case): the plan's pause and energy, the RED floor 45 × 60 = 2,700 kcal (unspecified sex),
		// carbohydrate at its 4.5 g/kg floor (360 g; ZONE2_LOW's 4.5 g/kg adds nothing), fat (2,700 − 624 − 1,440) / 9.
		{"d row 1, the plan's RED", red, true, signals(false, false, true), model.CoachRange{Min: 6, Max: 10}, Zone2,
			DeficitPaused, DeficitReasonAvailability, []string{}, macros{2700, 156, 360, 636. / 9}, [4]int{2700, 156, 360, 71}},
		// (d) the frozen plan still GREEN (row 2, the guard): paused at maintenance, the GREEN floors, as (c′).
		{"d row 2, the brief's RED", e18(), true, signals(false, false, true), model.CoachRange{Min: 6, Max: 10}, Zone2,
			DeficitPaused, DeficitReasonAvailability, []string{}, macros{2300, 156, 304, 460. / 9}, [4]int{2300, 156, 304, 51}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, d := served(tt.in, tt.availRED, tt.signals, &tt.target)
			reason := ""
			if d.Reason != nil {
				reason = *d.Reason
			}
			if d.State != tt.state || reason != tt.reason || !reflect.DeepEqual(d.Signals, tt.list) {
				t.Fatalf("decision %+v (%q), want %s %q %v", d, reason, tt.state, tt.reason, tt.list)
			}
			if !macrosOf(got).near(tt.want) || got.SessionClass != tt.class {
				t.Fatalf("served %+v, want %+v %s", macrosOf(got), tt.want, tt.class)
			}
			if s := [4]int{whole(got.EnergyKcal), whole(got.ProteinG), whole(got.CarbsG), whole(got.FatG)}; s != tt.served {
				t.Fatalf("served integers %v, want %v", s, tt.served)
			}
			// Paused is suspended with its reason; loosened and active are not (daily-briefing's deficit_suspended).
			if got.DeficitSuspended != (tt.state == DeficitPaused) ||
				(tt.state == DeficitPaused) != (got.DeficitSuspendedReason != nil && *got.DeficitSuspendedReason == tt.reason) {
				t.Fatalf("suspended %v %v", got.DeficitSuspended, got.DeficitSuspendedReason)
			}
			if got.ProteinG != Plan(tt.in).ProteinG {
				t.Fatalf("protein moved: %v", got.ProteinG)
			}
		})
	}

	// SCORING pins the loosened energy via a 7.5 % adjustment and the paused via 0 %: Plan itself gives the same
	// energy, and with REST's own ceiling, which does not bind on the loosened day, the same macros.
	loosened, paused := e18(), e18()
	half, zero := .075, 0.
	loosened.Profile.GoalAdjustment, paused.Profile.GoalAdjustment = &half, &zero
	got, _ := served(e18(), false, signals(true, true, false), &model.CoachRange{Min: 5.5, Max: 9.5})
	if !macrosOf(got).near(macrosOf(Plan(loosened))) {
		t.Fatalf("loosened %+v, Plan at 7.5 %% %+v", macrosOf(got), macrosOf(Plan(loosened)))
	}
	// (c′) on REST's ceiling alone: 280 g and (2,300 − 624 − 1,120) / 9 = 61.8 g of fat, Plan at 0 %.
	rest := Variant(Plan(e18()), FitOf(e18()), DecideDeficit(Plan(e18()), FatLoss, false, signals(true, true, true)), "")
	if !macrosOf(rest).near(macros{2300, 156, 280, 556. / 9}) || !macrosOf(rest).near(macrosOf(Plan(paused))) {
		t.Fatalf("REST ceiling alone %+v, Plan at 0 %% %+v", macrosOf(rest), macrosOf(Plan(paused)))
	}
}

// SCORING → F2's fuel block: loosened 3,150 − 250 = 2,900 kcal, protein 182 g, carbohydrate the room
// (2,900 − 728 − 580) / 4 = 398 g (ZONE2_LOW's 405 g does not bind), fat its floor 580 / 9 = 64.4 g. Yesterday as
// served, the frozen 2,650 kcal with its MODERATE target class: 2,650 / 182 / 348 / 58.9. On REST's ceiling alone
// the same 2,900 kcal would be 315 g and 101.3 g of fat.
func TestBriefDeficitF2FuelBlock(t *testing.T) {
	in := f2()
	frozen := Plan(in)
	// The frozen REST plan: 2,650 kcal at its deficit (REST's ceiling 315 g binds: fat 73.6 g).
	if !macrosOf(frozen).near(macros{2650, 182, 315, 662. / 9}) || frozen.DeficitSuspended {
		t.Fatalf("frozen %+v", frozen)
	}
	jonas := DeficitSignals{LoadAboveUsual: true, FuelLow: true}
	got, d := served(in, false, jonas, &model.CoachRange{Min: 6.7, Max: 10.7})
	if d.State != DeficitLoosened || *d.Reason != DeficitReasonSignals || !reflect.DeepEqual(d.Signals, []string{SignalLoadAboveUsual, SignalFuelLow}) {
		t.Fatalf("decision %+v", d)
	}
	if !macrosOf(got).near(macros{2900, 182, 398, 580. / 9}) || got.SessionClass != Zone2 {
		t.Fatalf("loosened %+v %s", macrosOf(got), got.SessionClass)
	}
	if s := [4]int{whole(got.EnergyKcal), whole(got.ProteinG), whole(got.CarbsG), whole(got.FatG)}; s != [4]int{2900, 182, 398, 64} {
		t.Fatalf("served %v", s)
	}
	if rest := Variant(frozen, FitOf(in), d, ""); !macrosOf(rest).near(macros{2900, 182, 315, 912. / 9}) || whole(rest.FatG) != 101 {
		t.Fatalf("REST ceiling alone %+v", macrosOf(rest))
	}
	yesterday, _ := served(in, false, DeficitSignals{}, &model.CoachRange{Min: 10.6, Max: 14.6})
	if !macrosOf(yesterday).near(macros{2650, 182, 348, 530. / 9}) || yesterday.SessionClass != Moderate || whole(yesterday.FatG) != 59 {
		t.Fatalf("yesterday %+v %s", macrosOf(yesterday), yesterday.SessionClass)
	}
}

// E18 (a), the owner's rule: fuel low alone, a rest day alone and a class from the target alone never pause or
// loosen a deficit; a variant without a moved deficit keeps the plan's energy and suspension, every goal.
func TestBriefDeficitSingleSignalsNeverMove(t *testing.T) {
	for _, s := range []DeficitSignals{{}, {FuelLow: true}, {LoadAboveUsual: true}, {RecoveryLow: true}} {
		d := DecideDeficit(Plan(e18()), FatLoss, false, s)
		if d.State != DeficitActive || d.Reason != nil || d.Moved || len(d.Signals) != 0 {
			t.Fatalf("%+v moved the deficit: %+v", s, d)
		}
	}
	for _, goal := range []string{FatLoss, Hypertrophy, Marathon, CyclingRace} {
		for _, class := range []string{Zone2, Moderate} {
			in := e18()
			in.Profile.Goal = goal
			plan := Plan(in)
			got := Variant(plan, FitOf(in), DecideDeficit(plan, goal, false, DeficitSignals{FuelLow: true}), class)
			if got.EnergyKcal != plan.EnergyKcal || got.DeficitSuspended != plan.DeficitSuspended || got.ProteinG != plan.ProteinG ||
				got.CarbsG < plan.CarbsG || got.SessionClass != class {
				t.Fatalf("%s %s: %+v from %+v", goal, class, got, plan)
			}
		}
	}
	// Another goal has no deficit to move, whatever the signals and RED.
	in := e18()
	in.Profile.Goal = Hypertrophy
	if d := DecideDeficit(Plan(in), Hypertrophy, true, DeficitSignals{true, true, true}); d.State != DeficitNone || d.Moved || len(d.Signals) != 0 {
		t.Fatalf("hypertrophy %+v", d)
	}
	// A deficit the plan paused keeps its reason (row 1) over RED and three signals: E2's YELLOW day.
	yellow := e18()
	yellow.Availability = model.Availability{State: AvailabilityYellow}
	d := DecideDeficit(Plan(yellow), FatLoss, true, DeficitSignals{true, true, true})
	if d.State != DeficitPaused || *d.Reason != deficitAvailability || d.Moved || len(d.Signals) != 0 {
		t.Fatalf("row 1 %+v", d)
	}
}

// ClassFromTarget: a REST day without a planned session, midpoint < 9.0 → ZONE2_LOW, else MODERATE; nothing else.
func TestBriefClassFromTarget(t *testing.T) {
	for _, tt := range []struct {
		class    string
		planned  bool
		min, max float64
		none     bool
		want     string
	}{
		{Rest, false, 11.2, 15.2, false, Moderate}, // F1, mid 13.2
		{Rest, false, 7, 11, false, Moderate},      // E10 recovery 30, mid 9.0 is not < 9
		{Rest, false, 6.9, 10.9, false, Zone2},     // E10 recovery 29, mid 8.9
		{Rest, false, 6.7, 10.7, false, Zone2},     // F2, mid 8.7
		{Rest, false, 1.5, 5.5, false, Zone2},      // E2, mid 3.5
		{Rest, false, 0, 0, true, ""},              // no target: REST (none)
		{Rest, true, 11.2, 15.2, false, ""},        // a planned rest session
		{Zone2, false, 11.2, 15.2, false, ""},      // F8: the session's class stands
		{Key, false, 1, 5, false, ""},
		{Race, false, 1, 5, false, ""},
		{CarbLoad, false, 1, 5, false, ""},
	} {
		var target *model.CoachRange
		if !tt.none {
			target = &model.CoachRange{Min: tt.min, Max: tt.max}
		}
		if got := ClassFromTarget(tt.class, tt.planned, target); got != tt.want {
			t.Errorf("%s planned %v %v–%v: %q, want %q", tt.class, tt.planned, tt.min, tt.max, got, tt.want)
		}
	}
}

// Protein is equal across every variant of a day, a loosened or paused day's extra energy goes to carbohydrate
// first (fat stays at its floor Ff(T) until the ceiling), and a fit reproduces its plan exactly.
func TestBriefVariantsKeepProteinAndFillCarbohydrateFirst(t *testing.T) {
	adjustments := []float64{.10, .15, .20}
	for _, mass := range []float64{55, 80, 110} {
		for _, adjustment := range adjustments {
			for _, minutes := range []float64{0, 30, 60, 100} {
				for _, state := range []string{AvailabilityGreen, AvailabilityYellow, AvailabilityRed, AvailabilityUnknown} {
					for _, sick := range []bool{false, true} {
						in := Input{Profile: model.GoalProfile{Goal: FatLoss, GoalAdjustment: &adjustment}, Mass: mass, FFM: .75 * mass,
							Base: 30 * mass, Minutes: minutes, NetExercise: 7 * minutes, Availability: model.Availability{State: state}, StatusSick: sick}
						plan, fit := Plan(in), FitOf(in)
						p, c, f := fit.macros(plan.EnergyKcal, fit.CarbCeilingG)
						if p != plan.ProteinG || c != plan.CarbsG || f != plan.FatG {
							t.Fatalf("fit does not reproduce the plan: %+v vs %v %v %v", plan, p, c, f)
						}
						if !plan.DeficitSuspended && plan.EnergyKcal != fit.Maintenance-fit.Deficit || plan.DeficitSuspended && fit.Deficit != 0 {
							t.Fatalf("fit deficit %+v for %+v", fit, plan)
						}
						for _, s := range []DeficitSignals{{}, {LoadAboveUsual: true, FuelLow: true}, {true, true, true}} {
							for _, red := range []bool{false, true} {
								for _, class := range []string{"", Zone2, Moderate} {
									d := DecideDeficit(plan, FatLoss, red, s)
									got := Variant(plan, fit, d, class)
									if got.ProteinG != plan.ProteinG {
										t.Fatalf("protein %v != %v", got.ProteinG, plan.ProteinG)
									}
									if got.EnergyKcal < plan.EnergyKcal || got.CarbsG < plan.CarbsG ||
										math.Abs(4*(got.ProteinG+got.CarbsG)+9*got.FatG-got.EnergyKcal) > 1e-6 {
										t.Fatalf("variant %+v of %+v", got, plan)
									}
									ceiling := fit.CarbCeilingG
									if plan.SessionClass == Rest && class != "" {
										ceiling = max(ceiling, carbsPerKG(class, false)*mass)
									}
									floor := max(fatPerKG*mass*kcalFat, fatShare*got.EnergyKcal)
									if got.CarbsG < ceiling-1e-9 && got.CarbsG > fit.CarbFloorG+1e-9 && math.Abs(9*got.FatG-floor) > 1e-6 {
										t.Fatalf("fat above its floor below the ceiling: %+v (floor %v kcal)", got, floor)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

// SCORING vector E15d, pinned against CheckAvailability: D − 7 … D − 3 credible but incomplete at 2,000 kcal and
// 150 g (D − 5 high strain), D − 2 and D − 1 complete at 2,300 kcal and 300 g; 80 kg, fat-free mass 60 kg. The
// plan's availability is YELLOW (low_carbohydrate_availability: 1,350 g / (7 × 80) = 2.41 g/kg, EA 14,600 / 420 =
// 34.8); the brief's is UNKNOWN (2 complete days of 7). The days before D − 7 are unlogged, as in the walk.
func TestCompleteAvailabilityE15d(t *testing.T) {
	days := make([]energy.Day, 14)
	for i := 7; i < 14; i++ {
		kcal, carbs := 2000., 150.
		if i >= 12 {
			kcal, carbs = 2300, 300
		}
		days[i] = energy.Day{Intake: &kcal, Carbs: &carbs, IntakeConfirmed: i >= 12, HighStrain: i == 9}
	}
	plan := CheckAvailability(days, 80, 60, "", Recovery{})
	if plan.State != AvailabilityYellow || !reflect.DeepEqual(plan.Markers, []string{"low_carbohydrate_availability"}) ||
		plan.Carbs == nil || math.Round(*plan.Carbs*100) != 241 || plan.Energy == nil || math.Round(*plan.Energy*10) != 348 {
		t.Fatalf("the plan's availability %+v", plan)
	}
	avail := CompleteAvailability(days, 80, 60, "", Recovery{})
	if avail.State != AvailabilityUnknown || avail.Energy != nil || len(avail.Markers) != 0 {
		t.Fatalf("avail %+v", avail)
	}
	if days[7].Intake == nil || days[7].Carbs == nil {
		t.Fatal("CompleteAvailability modified its input")
	}
	// Seven complete days of the same intake give the plan's state: the helper only drops incomplete days.
	for i := 7; i < 14; i++ {
		days[i].IntakeConfirmed = true
	}
	if got := CompleteAvailability(days, 80, 60, "", Recovery{}); !reflect.DeepEqual(got, CheckAvailability(days, 80, 60, "", Recovery{})) || got.State != AvailabilityYellow {
		t.Fatalf("complete days %+v", got)
	}
	// The plan YELLOW pauses its deficit itself (row 1), so the brief serves that pause without a guardrail.
	in := e18()
	in.Availability = plan
	if d := DecideDeficit(Plan(in), FatLoss, false, DeficitSignals{}); d.State != DeficitPaused || *d.Reason != deficitAvailability || d.Moved {
		t.Fatalf("E15d deficit %+v", d)
	}
}
