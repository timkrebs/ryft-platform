package main

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
)

// X2 (safety, D360, the owner's rule of 2026-12-03): a complete-day availability RED pauses the fat-loss deficit on its
// own (RED-S), and the brief decides the deficit for every frozen plan, whatever version captured it. A plan frozen by
// coaching 1.2.0 (before the macro fit was saved beside it) has no fit, recovery_off_fit, protective_fit or
// protective_recovery_off_fit keys in nutrition.daily_energy_states.plan, restores with a zero periodization.Fit, and
// the brief served it undecided: deficit "active" at the frozen 1,955 kcal under RED instead of paused at maintenance.
// The two-signal and three-signal rows were skipped the same way.
//
// The body is E18's (docs/SCORING.md → Class from target, vectors): 80 kg, fat-free mass 60 kg, base 2,300 kcal,
// FAT_LOSS_RECOMP, the frozen plan GREEN 1,955 / 156 / 224.75 / 48, and the same rig as F5/F2 (newCoachVectorRig).
//
// How a 1.2.0 row is built (freezeLegacy): the capture's own frozenPlan body as 1.2.0 wrote it, the CoachingPlan
// fields and `protective` (D332, the sick variant, which predates 1.2.0), and none of the four fit keys; model_version
// '1.2.0'; tdee_kcal and projected_kcal 2,300, which is what the capture writes (projected_kcal = Base + 0.72 x
// NetExercise = the fit's Maintenance, so a fix that rebuilds the fit from the row has it there).
//
// The controls (TestX2Control...) run the same rigs with the 1.3.0 row (the fit saved) and pass on 51458140: if one
// fails, the rig is wrong, not the code.

// x2Plans is E18's frozen plan, its protective variant and its fit, as the 1.3.0 capture computes them.
func x2Plans(t *testing.T, v coachVectorRig) (plan, protective model.CoachingPlan, fit periodization.Fit) {
	t.Helper()
	in := periodization.Input{Profile: model.GoalProfile{Goal: periodization.FatLoss}, Day: v.day, Mass: 80, FFM: 60, Base: 2300,
		Availability: model.Availability{State: periodization.AvailabilityGreen}}
	plan, fit = periodization.PlanWithFit(in)
	in.StatusSick = true
	protective, _ = periodization.PlanWithFit(in)
	if plan.EnergyKcal != 1955 || plan.ProteinG != 156 || fit.Maintenance != 2300 || fit.Mass != 80 {
		t.Fatalf("E18's frozen plan drifted: %+v, fit %+v", plan, fit)
	}
	return plan, protective, fit
}

// freezeLegacy saves the day's row as coaching 1.2.0 did: no fit of any kind in the plan JSON.
func (v coachVectorRig) freezeLegacy(back int, plan, protective model.CoachingPlan) {
	v.t.Helper()
	body, err := json.Marshal(struct {
		model.CoachingPlan
		Protective *model.CoachingPlan `json:"protective,omitempty"`
	}{plan, &protective})
	if err != nil {
		v.t.Fatal(err)
	}
	v.exec(`INSERT INTO nutrition.daily_energy_states(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
		VALUES($1,$2,$5,'1.2.0','none','none',2300,2300,.23,7700,$3::jsonb,$4)`,
		v.user, v.key(back), string(body), v.day.AddDate(0, 0, -back), periodization.FatLoss)
}

// frozenRows is every saved row of the account, whole, so two reads can be compared byte for byte.
func (v coachVectorRig) frozenRows() []string {
	v.t.Helper()
	rows, err := v.pool.Query(v.t.Context(), `SELECT day::text||'|'||goal||'|'||model_version||'|'||tdee_kcal::text||'|'||projected_kcal::text||'|'||captured_at::text||'|'||plan::text
		FROM nutrition.daily_energy_states WHERE user_id=$1 ORDER BY day`, v.user)
	if err != nil {
		v.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			v.t.Fatal(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		v.t.Fatal(err)
	}
	return out
}

// requireNoFitKeys makes sure the fixture is what it claims: 1.2.0 rows with none of the four fit keys.
func (v coachVectorRig) requireNoFitKeys() {
	v.t.Helper()
	var rows int
	var anyFit bool
	if err := v.pool.QueryRow(v.t.Context(), `SELECT count(*),coalesce(bool_or(jsonb_exists_any(plan,ARRAY['fit','recovery_off_fit','protective_fit','protective_recovery_off_fit'])),false)
		FROM nutrition.daily_energy_states WHERE user_id=$1 AND model_version='1.2.0'`, v.user).Scan(&rows, &anyFit); err != nil {
		v.t.Fatal(err)
	}
	if rows == 0 || anyFit {
		v.t.Fatalf("fixture: %d rows of 1.2.0, any with a fit key: %v", rows, anyFit)
	}
}

func x2Reason(f *model.CoachFuel) string {
	if f == nil || f.DeficitReason == nil {
		return "<nil>"
	}
	return *f.DeficitReason
}

// x2RedRig is F5's rig (22 complete days at 1,440 kcal and 260 g carbohydrate on 60 kg of fat-free mass: the brief's
// complete-day availability RED, the gate open on D-3 to D-1) with E18's plan frozen on D to D-3, in the 1.2.0 shape
// (legacy) or the 1.3.0 one. The brief is read for D, a past day, so its plan is served from the saved row.
func x2RedRig(t *testing.T, legacy bool) coachVectorRig {
	t.Helper()
	v := newCoachVectorRig(t, 58, false)
	plan, protective, fit := x2Plans(t, v)
	for back := 0; back <= 3; back++ {
		if legacy {
			v.freezeLegacy(back, plan, protective)
		} else {
			v.freeze(back, plan, fit, nil)
		}
	}
	for back := 1; back <= 22; back++ {
		v.food(back, 1440, 260)
	}
	if legacy {
		v.requireNoFitKeys()
	}
	return v
}

// x2AssertRED is E18 (d), row 2 (the frozen plan still GREEN): paused for availability at maintenance.
func x2AssertRED(t *testing.T, out model.CoachBrief) {
	t.Helper()
	// The rig's RED itself does not depend on the plan or its fit; if this fails the rig is wrong.
	if len(out.Guardrails) != 1 || out.Guardrails[0].Code != "availability_red" {
		t.Fatalf("rig: the brief's complete-day availability is not RED: %+v", out.Guardrails)
	}
	if out.Fuel == nil {
		t.Fatalf("no fuel block: %+v", out)
	}
	t.Run("deficit paused for availability", func(t *testing.T) {
		if out.Fuel.Deficit != "paused" || x2Reason(out.Fuel) != "availability" {
			t.Fatalf("deficit %q reason %s under complete-day availability RED, want paused for availability: %+v",
				out.Fuel.Deficit, x2Reason(out.Fuel), out.Fuel)
		}
	})
	t.Run("deficit_signals is empty", func(t *testing.T) {
		if len(out.Fuel.DeficitSignals) != 0 {
			t.Fatalf("deficit_signals %v, want []", out.Fuel.DeficitSignals)
		}
	})
	t.Run("served at maintenance, protein the plan's (2300 / 156 / 304 / 51)", func(t *testing.T) {
		if got := [4]int{out.Fuel.EnergyKcal, out.Fuel.ProteinG, out.Fuel.CarbG, out.Fuel.FatG}; got != [4]int{2300, 156, 304, 51} {
			t.Fatalf("served %v, want [2300 156 304 51] (E18 d, the frozen plan GREEN: 2,300 / 156 / 304 / 51.1)", got)
		}
	})
	t.Run("guardrail names deficit_paused", func(t *testing.T) {
		if !slices.Contains(out.Guardrails[0].Changed, "deficit_paused") {
			t.Fatalf("guardrail changed %v, want deficit_paused", out.Guardrails[0].Changed)
		}
	})
}

// X2, the live walk: D to D-3 are 1.2.0 rows and the fuel gate is open (three complete credible days with a frozen
// reference), so the brief reads its plans through liveCoachBriefPlans and loadCoaching, where state.Fit is the
// saved row's briefFit: zero. Under complete-day availability RED the deficit must still be paused for availability
// at maintenance (E18 d). The frozen fast path cannot meet RED: it is taken only with both fuel gates closed, and the
// fuel term (so AvailRED) is empty with the gate closed. This is Y4's rebuild path: the walk reads 80 kg, the capture's
// mass, so Plan at 80 kg gives the row exactly and the class from the target applies (304 g, ZONE2_LOW).
func TestX2LegacyFrozenPlanUnderAvailabilityREDThroughTheLiveWalk(t *testing.T) {
	v := x2RedRig(t, true)
	before := v.frozenRows()
	out := v.brief()
	x2AssertRED(t, out)
	t.Run("the read leaves the saved rows as they were", func(t *testing.T) {
		if after := v.frozenRows(); !slices.Equal(before, after) {
			t.Fatalf("the read changed the saved rows:\nbefore %q\nafter  %q", before, after)
		}
	})
}

// backfillWeight records a weight of kg on the day back from D, as a sync that arrives after the rows were captured
// would (the rows keep the 80 kg plan, the walk reads kg from that day on).
func (v coachVectorRig) backfillWeight(back int, kg float64) {
	v.t.Helper()
	v.exec(`INSERT INTO nutrition.wearable_weights(user_id,provider,at_time,mass_kg) VALUES($1,'garmin',$2,$3)`,
		v.user, v.day.AddDate(0, 0, -back).Add(-2*time.Hour), kg)
}

// Y4 (Codex r2), the fallback path: the same 1.2.0 rows read with a weight of 75 kg backfilled on D-3, so the walk's
// mass on D can't reproduce the row (at 75 kg Plan gives 231.5 g of carbohydrate at 1,955 kcal, not 224.75) and
// RebuildFit refuses it. The row's maintenance still validates (projected_kcal 2,300, the deficit 345 = 15 %), so RED
// pauses at exactly 2,300 kcal: protein 156 g, carbohydrate held at the frozen 224.75 g (every mass the row admits had
// a ceiling at or above it, and the class ceiling needs the mass), the rest fat (2,300 − 624 − 899) / 9 = 86.33 g,
// the plan's own class REST (no class from target without the mass). Before Y4 this served the fail-safe's 2,444 kcal,
// 144 above the maintenance.
func TestX2LegacyFrozenPlanUnderAvailabilityREDWithABackfilledWeight(t *testing.T) {
	v := x2RedRig(t, true)
	v.backfillWeight(3, 75)
	before := v.frozenRows()
	out := v.brief()
	if len(out.Guardrails) != 1 || out.Guardrails[0].Code != "availability_red" || out.Fuel == nil {
		t.Fatalf("rig: the brief's complete-day availability is not RED: %+v %+v", out.Guardrails, out.Fuel)
	}
	t.Run("paused for availability at the row's maintenance (2300 / 156 / 225 / 86)", func(t *testing.T) {
		if out.Fuel.Deficit != "paused" || x2Reason(out.Fuel) != "availability" || len(out.Fuel.DeficitSignals) != 0 {
			t.Fatalf("deficit %q reason %s signals %v, want paused for availability", out.Fuel.Deficit, x2Reason(out.Fuel), out.Fuel.DeficitSignals)
		}
		if got := [4]int{out.Fuel.EnergyKcal, out.Fuel.ProteinG, out.Fuel.CarbG, out.Fuel.FatG}; got != [4]int{2300, 156, 225, 86} {
			t.Fatalf("served %v, want [2300 156 225 86] (2,300 / 156 / 224.75 / 86.33)", got)
		}
	})
	t.Run("the plan's own class", func(t *testing.T) {
		if out.Fuel.SessionClass != periodization.Rest || out.Fuel.SessionClassSource == "target" {
			t.Fatalf("class %s from %s, want REST, not from the target", out.Fuel.SessionClass, out.Fuel.SessionClassSource)
		}
	})
	t.Run("the read leaves the saved rows as they were", func(t *testing.T) {
		if after := v.frozenRows(); !slices.Equal(before, after) {
			t.Fatalf("the read changed the saved rows:\nbefore %q\nafter  %q", before, after)
		}
	})
}

// Y4, the fallback path with two signals: E18's 1.2.0 rows with the backfilled 75 kg, on the fast-path rig (D and D-1
// saved; the fast path declines rows without a fit, so the live walk serves them) and the live-walk rig (only D
// saved). The held fit loosens at the row's maintenance: 2,300 − 345 / 2 = 2,127.5 kcal, carbohydrate held at
// 224.75 g, fat (2,127.5 − 624 − 899) / 9 = 67.17 g. Before Y4 the deficit stayed active at 1,955.
func TestX2LegacyFrozenPlanTwoSignalsWithABackfilledWeight(t *testing.T) {
	for _, tt := range []struct {
		name  string
		backs []int
	}{{"fast path", []int{0, 1}}, {"live walk", []int{0}}} {
		t.Run(tt.name, func(t *testing.T) {
			v := x2SignalsRig(t, true, tt.backs...)
			v.backfillWeight(3, 75)
			before := v.frozenRows()
			out := v.brief()
			if out.Fuel == nil || out.Fuel.Deficit != "loosened" || x2Reason(out.Fuel) != "signals" ||
				!slices.Equal(out.Fuel.DeficitSignals, []string{"load_above_usual", "recovery_low"}) {
				t.Fatalf("fuel %+v, want loosened for signals [load_above_usual recovery_low]", out.Fuel)
			}
			if got := [4]int{out.Fuel.EnergyKcal, out.Fuel.ProteinG, out.Fuel.CarbG, out.Fuel.FatG}; got != [4]int{2128, 156, 225, 67} {
				t.Fatalf("served %v, want [2128 156 225 67] (2,127.5 / 156 / 224.75 / 67.17)", got)
			}
			if after := v.frozenRows(); !slices.Equal(before, after) {
				t.Fatalf("the read changed the saved rows:\nbefore %q\nafter  %q", before, after)
			}
		})
	}
}

// X2 control (green on 51458140): the same rig with the 1.3.0 row, the fit saved, serves E18 (d).
func TestX2ControlSavedFitUnderAvailabilityRED(t *testing.T) {
	v := x2RedRig(t, false)
	x2AssertRED(t, v.brief())
}

// x2SignalsRig is the heavy-load rig with R 30: load_above_usual (fatigued) and recovery_low (R < 34) hold, and no
// intake is logged, so both fuel gates are closed and the availability is not RED. The frozen plans of the given
// days back from D are E18's, in the 1.2.0 shape (legacy) or the 1.3.0 one.
func x2SignalsRig(t *testing.T, legacy bool, backs ...int) coachVectorRig {
	t.Helper()
	v := newCoachVectorRig(t, 30, true)
	plan, protective, fit := x2Plans(t, v)
	for _, back := range backs {
		if legacy {
			v.freezeLegacy(back, plan, protective)
		} else {
			v.freeze(back, plan, fit, nil)
		}
	}
	if legacy {
		v.requireNoFitKeys()
	}
	return v
}

// x2AssertTwoSignals is E18 (c): two signals loosen the deficit, maintenance - deficit / 2 = 2,127.5 kcal, the 172.5
// kcal all carbohydrate.
func x2AssertTwoSignals(t *testing.T, out model.CoachBrief) {
	t.Helper()
	if out.Fuel == nil {
		t.Fatalf("no fuel block: %+v", out)
	}
	t.Run("deficit loosened for signals", func(t *testing.T) {
		if out.Fuel.Deficit != "loosened" || x2Reason(out.Fuel) != "signals" ||
			!slices.Equal(out.Fuel.DeficitSignals, []string{"load_above_usual", "recovery_low"}) {
			t.Fatalf("deficit %q reason %s signals %v, want loosened for signals [load_above_usual recovery_low] (E18 c): %+v",
				out.Fuel.Deficit, x2Reason(out.Fuel), out.Fuel.DeficitSignals, out.Fuel)
		}
	})
	t.Run("served 2128 / 156 / 268 / 48", func(t *testing.T) {
		if got := [4]int{out.Fuel.EnergyKcal, out.Fuel.ProteinG, out.Fuel.CarbG, out.Fuel.FatG}; got != [4]int{2128, 156, 268, 48} {
			t.Fatalf("served %v, want [2128 156 268 48] (E18 c: 2,127.5 / 156 / 267.875 / 48)", got)
		}
	})
}

// X2, two signals on the frozen fast path: D and D-1 are 1.2.0 rows and no intake is logged, so frozenCoachBriefPlans
// serves both from the rows (both fuel gates closed, today not served frozen, no status). The zero fit left the
// two-signal deficit active at 1,955 kcal instead of loosened (E18 c).
func TestX2LegacyFrozenPlanTwoSignalsOnTheFrozenFastPath(t *testing.T) {
	x2AssertTwoSignals(t, x2SignalsRig(t, true, 0, 1).brief())
}

// X2, two signals on the live walk: only D is a 1.2.0 row, D-1 is planned live, so the fast path declines (it needs
// both keys saved) and the walk restores D from its row with a zero fit.
func TestX2LegacyFrozenPlanTwoSignalsOnTheLiveWalk(t *testing.T) {
	x2AssertTwoSignals(t, x2SignalsRig(t, true, 0).brief())
}

// X2 control (green on 51458140): the two signals with the 1.3.0 rows, the fit saved. It proves the rig fires both
// signals and E18 (c)'s numbers, on the fast path (D and D-1 saved) and on the live walk (only D saved).
func TestX2ControlSavedFitTwoSignals(t *testing.T) {
	t.Run("fast path", func(t *testing.T) { x2AssertTwoSignals(t, x2SignalsRig(t, false, 0, 1).brief()) })
	t.Run("live walk", func(t *testing.T) { x2AssertTwoSignals(t, x2SignalsRig(t, false, 0).brief()) })
}
