package scoring

import (
	"math"
	"reflect"
	"testing"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

// fuelHistory is D-14…D-1: the 11 older days logged at the median of days3 (so the 50 % cut never drops a day the
// vector means to count), days3 as given, ref(d) per day of days3.
func fuelHistory(intake [3]*float64, complete [3]bool, ref [3]float64) [14]BriefFuelDay {
	var days [14]BriefFuelDay
	usual := 2000.
	for _, v := range intake {
		if v != nil {
			usual = *v
		}
	}
	for i := range days[:11] {
		days[i] = BriefFuelDay{Day: energy.Day{Intake: briefPtr(usual), IntakeConfirmed: true}, FrozenEnergy: usual}
	}
	for i := range 3 {
		days[11+i] = BriefFuelDay{Day: energy.Day{Intake: intake[i], IntakeConfirmed: complete[i]}, FrozenEnergy: ref[i]}
	}
	return days
}

func three(v float64) [3]*float64 { return [3]*float64{briefPtr(v), briefPtr(v), briefPtr(v)} }

type fuelReason struct {
	code  string
	value float64
	days  int // 0: null
}

// Every fuel-term vector of SCORING → Daily brief → Vectors through EvaluateBriefFuel and EvaluateBrief.
func TestCoachBriefFuelTermVectors(t *testing.T) {
	neutral := model.LoadPart{State: briefPtr(model.LoadStateOptimal), Acute7D: 520, Chronic28DWeekly: 560, DaysWithData: 28}
	heavy := model.LoadPart{State: briefPtr(model.LoadStateAbove), Acute7D: 810, Chronic28DWeekly: 600, DaysWithData: 28}
	fresh := model.LoadPart{State: briefPtr(model.LoadStateBelow), Acute7D: 400, Chronic28DWeekly: 600, DaysWithData: 28}
	green := model.Availability{State: periodization.AvailabilityGreen}
	red := model.Availability{State: periodization.AvailabilityRed, Energy: briefPtr(24.)}
	yellow := model.Availability{State: periodization.AvailabilityYellow, Energy: briefPtr(32.)}
	all, none := [3]bool{true, true, true}, [3]bool{}
	const m, e, x = "measured", "estimated", "missing"
	tests := []struct {
		name      string
		r         int // -1: none
		checkin   bool
		load      model.LoadPart
		plan      bool
		intake    [3]*float64
		complete  [3]bool
		ref       [3]float64
		tagged    bool
		avail     model.Availability
		gate, low bool
		balance   float64
		eat       *int
		reasons   []fuelReason
		stance    string
		min, max  float64
		shift     []string
		levers    []string
		fuel      string
		signals   []string
	}{
		// F2 Jonas: 3 days 2,010 against 2,650: −640 < −397.5 (15 % of 2,650). k = 1: (−1,280 + 0) / 3 = −426.7 <
		// −397.5; k = 2: −213.3, so eat_to_plan 2. R 52 is not low: n = 2 (load, fuel), loosened.
		{"F2 Jonas", 52, true, heavy, true, three(2010), all, [3]float64{2650, 2650, 2650}, false, green, true, true, -640, briefPtr(2),
			[]fuelReason{{"fuel_low", -640, 3}}, "ease", 6.7, 10.7, []string{"load_above_usual", "fuel_low"}, []string{"eat_to_plan", "sleep_window"}, m,
			[]string{"load_above_usual", "fuel_low"}},
		// F5: avail RED (24 kcal/kg FFM), the balance within its margin: fuel low through availability only, so
		// eat_to_plan null; recover, 9.8–13.8 → 8.8–12.8 → 6.0–10.0.
		{"F5 guardrail", 58, false, neutral, true, three(2400), all, [3]float64{2400, 2400, 2400}, false, red, true, true, 0, nil,
			[]fuelReason{{"availability_red", 24, 0}}, "recover", 6, 10, []string{"fuel_low", "availability_red"}, []string{"eat_to_plan", "sleep_window"}, m,
			[]string{"fuel_low"}},
		// E1: −500 against 2,500 (margin 375): hold, the fresh +1.0 dropped, −1.0; k = 1: −333.3 ≥ −375.
		{"E1 fresh and fuel low", 72, false, fresh, true, three(2000), all, [3]float64{2500, 2500, 2500}, false, green, true, true, -500, briefPtr(1),
			[]fuelReason{{"fuel_low", -500, 3}}, "hold", 10.2, 14.2, []string{"fuel_low"}, []string{"eat_to_plan"}, m, []string{"fuel_low"}},
		// E2: R 0 check-in, fatigued, YELLOW, balance within margin: ease, 4.0–8.0 − 2.5 = 1.5–5.5.
		{"E2 floor reached", 0, true, heavy, true, three(2400), all, [3]float64{2400, 2400, 2400}, false, yellow, true, true, 0, nil,
			[]fuelReason{{"availability_yellow", 32, 0}}, "ease", 1.5, 5.5, []string{"load_above_usual", "fuel_low"}, []string{"eat_to_plan", "sleep_window"}, m,
			[]string{"load_above_usual", "recovery_low", "fuel_low"}},
		// E3: R 72, fatigued, RED: 11.2–15.2 − 2.5 = 8.7–12.7, capped 6.0–10.0.
		{"E3 RED before fuel", 72, false, heavy, true, three(2400), all, [3]float64{2400, 2400, 2400}, false, red, true, true, 0, nil,
			[]fuelReason{{"availability_red", 24, 0}}, "recover", 6, 10, []string{"load_above_usual", "fuel_low", "availability_red"}, []string{"eat_to_plan"}, m,
			[]string{"load_above_usual", "fuel_low"}},
		// E4: R 20, RED: 6.0–10.0 − 1.0 = 5.0–9.0, the cap does not bind.
		{"E4 RED low recovery", 20, false, neutral, true, three(2400), all, [3]float64{2400, 2400, 2400}, false, red, true, true, 0, nil,
			[]fuelReason{{"availability_red", 24, 0}}, "recover", 5, 9, []string{"fuel_low"}, []string{"eat_to_plan", "sleep_window"}, m,
			[]string{"recovery_low", "fuel_low"}},
		// E8: no R; −640 against 2,650: ease, no target; n = 1 (no R is not recovery_low), the deficit stays active.
		{"E8 null recovery fuel low", -1, false, neutral, true, three(2010), all, [3]float64{2650, 2650, 2650}, false, green, true, true, -640, briefPtr(2),
			[]fuelReason{{"fuel_low", -640, 3}}, "ease", 0, 0, nil, []string{"eat_to_plan", "check_in"}, m, []string{"fuel_low"}},
		// E11: D − 1 counts and is tagged; −200 against 2,600 is within 390: fuel low by the tag alone.
		{"E11 the tag", 60, false, neutral, true, three(2400), all, [3]float64{2600, 2600, 2600}, true, green, true, true, -200, nil,
			[]fuelReason{{"underfueled_yesterday", -200, 1}}, "ease", 9, 13, []string{"fuel_low"}, []string{"eat_to_plan", "sleep_window"}, m, []string{"fuel_low"}},
		// E12: as E11 with D − 1 incomplete: D − 3 and D − 2 count, the tag does not.
		{"E12 the tag, day incomplete", 60, false, neutral, true, three(2400), [3]bool{true, true, false}, [3]float64{2600, 2600, 2600}, true, green, true, false, -200, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, m, []string{}},
		// E13: ref 1,800, 15 % = 270, so the margin is 300: −290 holds, −310 fires (k = 1: −206.7).
		{"E13 margin floor -290", 60, false, neutral, true, three(1510), all, [3]float64{1800, 1800, 1800}, false, green, true, false, -290, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, m, []string{}},
		{"E13 margin floor -310", 60, false, neutral, true, three(1490), all, [3]float64{1800, 1800, 1800}, false, green, true, true, -310, briefPtr(1),
			[]fuelReason{{"fuel_low", -310, 3}}, "ease", 9, 13, []string{"fuel_low"}, []string{"eat_to_plan", "sleep_window"}, m, []string{"fuel_low"}},
		// E14: D − 3 unlogged; −450 against 2,400 (margin 360) on 2 days; k = 1: (−900 + 0) / 3 = −300.
		{"E14 two counting days", 60, false, neutral, true, [3]*float64{nil, briefPtr(1950.), briefPtr(1950.)}, all, [3]float64{2400, 2400, 2400}, false, green, true, true, -450, briefPtr(1),
			[]fuelReason{{"fuel_low", -450, 2}}, "ease", 9, 13, []string{"fuel_low"}, []string{"eat_to_plan", "sleep_window"}, m, []string{"fuel_low"}},
		// E15a/b: the plan's YELLOW or RED from 7 credible but incomplete logs; 0 counting days, so the gate is closed
		// and nothing acts, whatever availability is passed (here the plan's own, the worst case).
		{"E15a YELLOW incomplete", 60, false, neutral, true, three(2400), none, [3]float64{2400, 2400, 2400}, false, yellow, false, false, 0, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, x, []string{}},
		{"E15b RED incomplete", 60, false, neutral, true, three(2400), none, [3]float64{2400, 2400, 2400}, false, red, false, false, 0, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, x, []string{}},
		// E15c: GREEN; D − 1 counts and is tagged, D − 3 and D − 2 do not: 1 counting day, the gate closed.
		{"E15c the tag alone", 60, false, neutral, true, three(2400), [3]bool{false, false, true}, [3]float64{2400, 2400, 2400}, true, green, false, false, 0, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, x, []string{}},
		// E16: D − 3 unlogged; 1,880 against the frozen 2,200 on D − 2 and D − 1: −320 > −330. D − 1 was served
		// 2,600 (paused by signals), which is not ref.
		{"E16 the balance reads ref", 60, false, neutral, true, [3]*float64{nil, briefPtr(1880.), briefPtr(1880.)}, all, [3]float64{2200, 2200, 2200}, false, green, true, false, -320, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, m, []string{}},
		// E17: consent withdrawn, so no plan: the food log (−640 against 2,650) acts on nothing.
		{"E17 consent withdrawn", 60, false, neutral, false, three(2010), all, [3]float64{2650, 2650, 2650}, false, green, false, false, 0, nil,
			nil, "hold", 10, 14, nil, []string{"sleep_window"}, x, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			term := EvaluateBriefFuel(tt.plan, fuelHistory(tt.intake, tt.complete, tt.ref), tt.tagged, tt.avail)
			if term.Gate != tt.gate || term.Low != tt.low || term.AvailRED != (tt.gate && tt.avail.State == periodization.AvailabilityRed) ||
				!reflect.DeepEqual(term.EatToPlanDays, tt.eat) || tt.gate && math.Abs(term.Balance-tt.balance) > 1e-9 {
				t.Fatalf("term %+v (eat %v)", term, term.EatToPlanDays)
			}
			if guard := tt.gate && (tt.avail.State == periodization.AvailabilityRed || tt.avail.State == periodization.AvailabilityYellow); guard != (term.Guardrail != "") {
				t.Fatalf("guardrail %q", term.Guardrail)
			}
			if len(term.Reasons) != len(tt.reasons) {
				t.Fatalf("reasons %+v, want %+v", term.Reasons, tt.reasons)
			}
			for i, want := range tt.reasons {
				got := term.Reasons[i]
				if got.Code != want.code || got.Pillar == nil || *got.Pillar != "fuel" || got.Value == nil || *got.Value != want.value ||
					got.Usual != nil || got.Quality != m || (want.days == 0) != (got.Days == nil) || got.Days != nil && *got.Days != want.days {
					t.Fatalf("reason %d: %+v, want %+v", i, got, want)
				}
			}
			in := BriefInputs{Load: model.TrainingLoad{Cardio: tt.load}, CheckinsOn: true, HasSleepWindow: true, Wearable: !tt.checkin}
			if tt.r >= 0 {
				in.Recovery, in.RecoveryShown = &tt.r, &tt.r
			}
			term.Inputs(&in)
			got := EvaluateBrief(in)
			var target *model.CoachRange
			if tt.max > 0 {
				target = &model.CoachRange{Min: tt.min, Max: tt.max}
			}
			levers := []model.CoachStep{}
			for _, code := range tt.levers {
				lever := model.CoachStep{Code: code}
				if code == "eat_to_plan" {
					lever.Days = tt.eat
				}
				levers = append(levers, lever)
			}
			shift := append([]string{}, tt.shift...)
			if got.Stance != tt.stance || !reflect.DeepEqual(got.Train, model.CoachTrain{StrainTarget: target, Shift: shift}) ||
				!reflect.DeepEqual(got.Levers, levers) || got.Confidence.Fuel != tt.fuel || !reflect.DeepEqual(got.DeficitSignals.List(), tt.signals) {
				t.Fatalf("stance %s, train %+v (%+v), levers %+v, confidence %+v, signals %v", got.Stance, got.Train, got.Train.StrainTarget,
					got.Levers, got.Confidence, got.DeficitSignals.List())
			}
			// The brief's reasons carry the fuel reasons exactly when the gate is open, after recovery and training.
			fuelReasons := 0
			for _, r := range got.Reasons {
				if r.Pillar != nil && *r.Pillar == "fuel" {
					fuelReasons++
				}
			}
			if fuelReasons != len(tt.reasons) {
				t.Fatalf("brief reasons %+v", got.Reasons)
			}
		})
	}

	// E16's contrast: against the served 2,600 on D − 1 the balance would be (−320 − 720) / 2 = −520 < −360 and fire.
	served := EvaluateBriefFuel(true, fuelHistory([3]*float64{nil, briefPtr(1880.), briefPtr(1880.)}, all, [3]float64{2200, 2200, 2600}), false, green)
	if !served.Low || served.Balance != -520 || served.Margin != 360 {
		t.Fatalf("E16 contrast %+v", served)
	}
	// F2's margin is 397.5 exactly, unrounded, and the comparison strict: −397.5 itself does not fire.
	edge := EvaluateBriefFuel(true, fuelHistory(three(2252.5), all, [3]float64{2650, 2650, 2650}), false, green)
	if edge.Margin != 397.5 || edge.Balance != -397.5 || edge.Low {
		t.Fatalf("strict margin %+v", edge)
	}
}

// E15d: the gate open on 2 complete days on target beside 5 credible, incomplete low-carbohydrate days. The plan's
// availability (every credible day) is YELLOW; the brief's (complete days only) UNKNOWN, so no fuel signal: hold,
// 10.0–14.0, high (m/m/m), sleep_window.
func TestCoachBriefFuelE15d(t *testing.T) {
	var history [14]BriefFuelDay
	days := make([]energy.Day, 14)
	for i := 7; i < 14; i++ {
		kcal, carbs := 2000., 150.
		if i >= 12 {
			kcal, carbs = 2300, 300
		}
		days[i] = energy.Day{Intake: &kcal, Carbs: &carbs, IntakeConfirmed: i >= 12, HighStrain: i == 9}
		history[i] = BriefFuelDay{Day: days[i], FrozenEnergy: 2300}
	}
	if plan := periodization.CheckAvailability(days, 80, 60, "", periodization.Recovery{}); plan.State != periodization.AvailabilityYellow {
		t.Fatalf("the plan's availability %+v", plan)
	}
	avail := periodization.CompleteAvailability(days, 80, 60, "", periodization.Recovery{})
	term := EvaluateBriefFuel(true, history, false, avail)
	if avail.State != periodization.AvailabilityUnknown || !term.Gate || term.Counting != 2 || term.Low || term.Balance != 0 ||
		term.Margin != 345 || term.Guardrail != "" || len(term.Reasons) != 0 {
		t.Fatalf("avail %+v, term %+v", avail, term)
	}
	in := BriefInputs{Recovery: briefPtr(60), RecoveryShown: briefPtr(60), Wearable: true, HasSleepWindow: true,
		Load: model.TrainingLoad{Cardio: model.LoadPart{State: briefPtr(model.LoadStateOptimal), Acute7D: 520, Chronic28DWeekly: 560, DaysWithData: 28}}}
	term.Inputs(&in)
	got := EvaluateBrief(in)
	if got.Stance != "hold" || *got.Train.StrainTarget != (model.CoachRange{Min: 10, Max: 14}) || len(got.Train.Shift) != 0 ||
		got.Confidence != (model.CoachConfidence{Overall: "high", Training: "measured", Recovery: "measured", Fuel: "measured"}) ||
		!reflect.DeepEqual(got.Levers, []model.CoachStep{{Code: "sleep_window"}}) {
		t.Fatalf("E15d brief %+v", got)
	}
}

// The total shift never passes −2.5 (load −1.5 and fuel −1.0 at most, and never a raise on a fuel-low day), over
// recovery 0–100, every form and fuel low or not; RED's cap only lowers further, keeps the range 4.0 wide and its top
// at most 10.0, and a RED day is never above the same day without RED.
func TestCoachBriefShiftFloor(t *testing.T) {
	forms := map[string]model.LoadPart{
		"fatigued": {State: briefPtr(model.LoadStateAbove), Acute7D: 810, Chronic28DWeekly: 600, DaysWithData: 28},
		"fresh":    {State: briefPtr(model.LoadStateBelow), Acute7D: 400, Chronic28DWeekly: 600, DaysWithData: 28},
		"neutral":  {State: briefPtr(model.LoadStateOptimal), Acute7D: 520, Chronic28DWeekly: 560, DaysWithData: 28},
		"none":     {DaysWithData: 9},
	}
	for name, load := range forms {
		for r := 0; r <= 100; r++ {
			for _, low := range []bool{false, true} {
				brief := func(red bool) BriefRules {
					return EvaluateBrief(BriefInputs{Recovery: &r, RecoveryShown: &r, Wearable: true, Load: model.TrainingLoad{Cardio: load},
						FuelGate: true, FuelLow: low || red, AvailRED: red})
				}
				plain, capped := brief(false), brief(true)
				base := float64(40+r) / 10
				for _, got := range []BriefRules{plain, capped} {
					if got.Train.StrainTarget == nil {
						continue
					}
					if math.Abs(got.Train.StrainTarget.Max-got.Train.StrainTarget.Min-4) > 1e-9 {
						t.Fatalf("%s R %d: width %+v", name, r, got.Train.StrainTarget)
					}
				}
				if p := plain.Train.StrainTarget; p != nil {
					shift := p.Min - base
					if shift < -2.5-1e-9 || low && shift > 1e-9 || shift > 1+1e-9 {
						t.Fatalf("%s R %d low %v: shift %.1f (%+v)", name, r, low, shift, p)
					}
				}
				if c, p := capped.Train.StrainTarget, plain.Train.StrainTarget; c != nil && p != nil {
					if c.Max > 10+1e-9 && capped.Stance == "recover" || c.Min > p.Min+1e-9 || c.Min-base < -2.5-1e-9 && c.Max < 10-1e-9 {
						t.Fatalf("%s R %d: RED %+v, without %+v", name, r, c, p)
					}
				}
			}
		}
	}
}

// F2's served fuel block (API.md's ease example): the loosened variant on ZONE2_LOW from the target against
// yesterday's frozen plan served with its MODERATE target class. delta +250 kcal, protein 0, carbohydrate +50 g,
// fat +5 g from the served integers, reason deficit_loosened.
func TestCoachBriefFuelF2Served(t *testing.T) {
	adjustment := .20
	in := periodization.Input{Profile: model.GoalProfile{Goal: periodization.FatLoss, GoalAdjustment: &adjustment}, Mass: 90, FFM: 70, Base: 3150,
		Availability: model.Availability{State: periodization.AvailabilityGreen}}
	frozen, fit := periodization.Plan(in), periodization.FitOf(in)
	day := func(s periodization.DeficitSignals, target model.CoachRange) (*store.CoachBriefPlan, BriefPlanDecision) {
		d := periodization.DecideDeficit(frozen, periodization.FatLoss, false, s)
		class := periodization.ClassFromTarget(frozen.SessionClass, false, &target)
		return &store.CoachBriefPlan{CoachingPlan: periodization.Variant(frozen, fit, d, class), Goal: periodization.FatLoss},
			BriefPlanDecision{Deficit: d, FromTarget: class != ""}
	}
	today, decided := day(periodization.DeficitSignals{LoadAboveUsual: true, FuelLow: true}, model.CoachRange{Min: 6.7, Max: 10.7})
	yesterday, before := day(periodization.DeficitSignals{}, model.CoachRange{Min: 10.6, Max: 14.6})
	got := BriefFuelDecided(today, yesterday, decided, before)
	reason := "signals"
	want := model.CoachFuel{EnergyKcal: 2900, ProteinG: 182, CarbG: 398, FatG: 64, Deficit: "loosened", DeficitReason: &reason,
		DeficitSignals: []string{"load_above_usual", "fuel_low"}, SessionClass: periodization.Zone2, SessionClassSource: "target",
		Delta: &model.CoachFuelDelta{EnergyKcal: 250, ProteinG: 0, CarbG: 50, FatG: 5, Reason: "deficit_loosened"}}
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("fuel %+v (delta %+v), want %+v", *got, *got.Delta, want)
	}
	// Yesterday as served: 2,650 / 182 / 348 / 59, active, MODERATE from the target.
	if prev := BriefFuelDecided(yesterday, nil, before, BriefPlanDecision{}); prev.EnergyKcal != 2650 || prev.CarbG != 348 || prev.FatG != 59 ||
		prev.Deficit != "active" || prev.DeficitReason != nil || prev.SessionClass != periodization.Moderate || prev.SessionClassSource != "target" {
		t.Fatalf("yesterday %+v", prev)
	}
	// Three signals pause it at maintenance with all three named; the plan's own pause keeps its reason, no signals.
	paused, decision := day(periodization.DeficitSignals{LoadAboveUsual: true, RecoveryLow: true, FuelLow: true}, model.CoachRange{Min: 4.5, Max: 8.5})
	if f := BriefFuelDecided(paused, yesterday, decision, before); f.Deficit != "paused" || *f.DeficitReason != "signals" || len(f.DeficitSignals) != 3 ||
		f.EnergyKcal != 3150 || f.ProteinG != 182 || f.Delta.Reason != "deficit_paused" {
		t.Fatalf("paused %+v", f)
	}
	if f := BriefFuelDecided(yesterday, today, before, decided); f.Delta.Reason != "deficit_resumed" {
		t.Fatalf("resumed after a loosened day: %+v", f.Delta)
	}
}
