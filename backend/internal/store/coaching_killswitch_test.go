package store

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
)

// TestFrozenPlanDoesNotOutliveTheKillSwitch pins D295 for the coaching plan saved by the coaching tick: a check-in's
// readiness moves the plan of a day while recovery.checkin is on; once the flag is off, the day's historical N2R and
// its stored night must equal those of an account that never had the flag on.
//
// Two accounts with the same data: a (the flag on at the capture, then off) and b (never on). Both have a check-in
// on D with an unexplained drop and no overnight HRV, so the HRV path is UNKNOWN and, with the flag, the check-in
// gives LOW_RECOVERY_UNEXPLAINED: the protective plan raises the rest day's carbohydrate from 3.5 to 4.5 g/kg.
func TestFrozenPlanDoesNotOutliveTheKillSwitch(t *testing.T) {
	st, root, a, b := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-10-26"
	const dDay, wDay = "2026-11-20", "2026-11-21"
	capturedAt := utc(dDay + "T20:00:00Z")
	later := utc(wDay + "T10:00:00Z")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := root.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	allowCoachingAccounts(t, st, a, b)
	for _, u := range []uuid.UUID{a, b} {
		exec(`UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1`, u)
		if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := st.PutN2RProfile(ctx, u, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}); err != nil {
			t.Fatal(err)
		}
		// No body fat: availability stays UNKNOWN, so only the readiness can move the plan.
		if _, err := st.PutCoachingGoal(ctx, u, nil, model.GoalProfile{Goal: periodization.FatLoss, HeightCM: 172}, utc("2026-11-17T08:00:00Z"), GoalProfilePrecondition{}); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO recovery_checkins(user_id,wake_date,bedtime,wake_time,tz_offset_sec,perceived_sleep_quality,perceived_freshness,
			soreness,sleep_duration_min,recovery_score,components,acute_drop,drop_reason,model_version)
			VALUES($1,$2::date,$3,$4,0,2,2,false,300,25,'{}'::jsonb,true,'checkin_low_quality_and_freshness','test.1')`,
			u, dDay, utc("2026-11-20T01:00:00Z"), utc("2026-11-20T06:00:00Z"))
		// The morning after D has a resting heart rate (no HRV), so the stored night of W exists.
		exec(`INSERT INTO daily_scores(user_id,day,rhr) VALUES($1,$2::date,55)`, u, wDay)
		// A complete lunch on D (200 g carbohydrate), so the evaluation of D has an adherence.
		meal, _, err := st.CreateNutritionMeal(ctx, u, model.NutritionMealInput{
			ClientRequestID: uuid.New(), ConsumedAt: utc(dDay + "T12:00:00Z"), Timezone: "UTC", MealType: "lunch", InputMethod: "manual_search",
			Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 200, Unit: "g"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE nutrition.meal_items SET nutrients='{"energy_kcal":{"amount":1800},"carbohydrates":{"amount":200},"protein":{"amount":120},"fat":{"amount":60}}'
			WHERE meal_id=$1`, meal.ID)
	}
	recoveryFlag(t, New(root), a)

	type dayView struct {
		plan model.CoachingPlan
		n2r  model.N2RScore
	}
	view := func(u uuid.UUID, asOf time.Time, recovery bool) dayView {
		t.Helper()
		var out dayView
		err := st.nutritionTx(ctx, u, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			p, err := readN2RProfile(ctx, tx, u, false)
			if err != nil || p == nil {
				t.Fatalf("n2r profile: %v %v", p, err)
			}
			h, err := readN2RHistoryWith(ctx, tx, u, *p, dDay, dDay, asOf, recovery, "")
			if err != nil {
				return err
			}
			state, ok := h.Coaching.plans[dDay]
			if !ok {
				t.Fatalf("no coaching plan for %s", dDay)
			}
			out = dayView{plan: state.Plan, n2r: h.n2r(dDay, true)}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// The check-in moves the live plan of D (else the test proves nothing).
	shown, off := view(a, capturedAt, true), view(a, capturedAt, false)
	if shown.plan.CarbsG <= off.plan.CarbsG || reflect.DeepEqual(shown.plan, off.plan) {
		t.Fatalf("the check-in did not move the plan: with %+v, without %+v", shown.plan, off.plan)
	}

	for _, u := range []uuid.UUID{a, b} {
		if err := st.captureCoachingDay(ctx, u, dDay, capturedAt, policy); err != nil {
			t.Fatal(err)
		}
	}
	// With the flag still on, a's saved day keeps the plan a was shown.
	if got := view(a, later, true); !reflect.DeepEqual(got.plan, shown.plan) {
		t.Fatalf("flag on: the saved plan is %+v, want the one shown %+v", got.plan, shown.plan)
	}

	// The kill switch.
	if _, _, err := New(root).PutFlag(ctx, model.FeatureFlag{Key: model.FlagRecoveryCheckin, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if on, err := st.RecoveryEnabled(ctx, a); err != nil || on {
		t.Fatalf("flag still on for a: %v %v", on, err)
	}

	// Historical N2R of D, flag off (what readN2RHistory decides from the flag).
	gotA, gotB := view(a, later, false), view(b, later, false)
	// (Carbohydrate against the live plan without the check-in: the tick's calibration may move the energy target.)
	if !reflect.DeepEqual(gotA.plan, gotB.plan) || gotA.plan.CarbsG != off.plan.CarbsG {
		t.Fatalf("historical plan after the kill switch: a %+v, never on %+v, live without the check-in %+v", gotA.plan, gotB.plan, off.plan)
	}
	if !reflect.DeepEqual(gotA.n2r, gotB.n2r) {
		t.Fatalf("historical N2R after the kill switch: a %+v, never on %+v", gotA.n2r, gotB.n2r)
	}

	// The stored night of W (its intake day is D): the same for both accounts.
	stored := map[uuid.UUID]string{}
	for _, u := range []uuid.UUID{a, b} {
		if _, err := st.refreshN2RNight(ctx, dueNight{UserID: u, Date: wDay}, later, policy); err != nil {
			t.Fatal(err)
		}
		var breakdown string
		if err := root.QueryRow(ctx, `SELECT n2r_score_breakdown::text FROM nutrition.daily_biometric_baselines
			WHERE user_id=$1 AND wake_date=$2::date`, u, wDay).Scan(&breakdown); err != nil {
			t.Fatal(err)
		}
		stored[u] = breakdown
	}
	if stored[a] != stored[b] {
		t.Fatalf("stored night after the kill switch: a %s, never on %s", stored[a], stored[b])
	}

	// The saved projection (evaluation and calibration input) never carried the check-in either.
	var projA, projB string
	if err := root.QueryRow(ctx, `SELECT n2r_projection::text FROM nutrition.daily_energy_states WHERE user_id=$1 AND day=$2::date`, a, dDay).Scan(&projA); err != nil {
		t.Fatal(err)
	}
	if err := root.QueryRow(ctx, `SELECT n2r_projection::text FROM nutrition.daily_energy_states WHERE user_id=$1 AND day=$2::date`, b, dDay).Scan(&projB); err != nil {
		t.Fatal(err)
	}
	if projA != projB {
		t.Fatalf("saved projection: a %s, never on %s", projA, projB)
	}

	// The evaluation of D (written by W's tick, flag off) measures adherence against recovery_off: carbohydrate
	// 200 g against the rest day's 3.5 g/kg, not the 4.5 g/kg a was shown, and the same as the never-on account's.
	adherence := map[uuid.UUID]float64{}
	for _, u := range []uuid.UUID{a, b} {
		if err := st.captureCoachingDay(ctx, u, wDay, later, policy); err != nil {
			t.Fatal(err)
		}
		var carbs float64
		if err := root.QueryRow(ctx, `SELECT (adherence->>'carbs')::float8 FROM nutrition.model_evaluation_logs
			WHERE user_id=$1 AND day=$2::date`, u, dDay).Scan(&carbs); err != nil {
			t.Fatal(err)
		}
		adherence[u] = carbs
	}
	if adherence[a] != adherence[b] || adherence[a] != 200/off.plan.CarbsG || adherence[a] == 200/shown.plan.CarbsG {
		t.Fatalf("carbohydrate adherence of D: a %v, never on %v, want 200/%v (not 200/%v as shown)",
			adherence[a], adherence[b], off.plan.CarbsG, shown.plan.CarbsG)
	}
}

// The N2R budget and the evaluation's adherence read the saved, rule-independent plan, never the variant the
// brief serves (D360). The test needs a day the brief actually moves, or it proves nothing: Jonas's shape (F2),
// a fat-loss goal, a deficit the plan runs and two coinciding signals, which loosen it to maintenance minus half
// the deficit. The rig's frozen days run no deficit (no complete intake), so 11-22's saved plan is replaced by
// one that does, with its Fit beside it, as the capture saves it.
func TestVariantsLeaveN2RAndAdherence(t *testing.T) {
	r := newFrozenBriefRig(t)
	const day, evaluated = "2026-11-23", "2026-11-22" // the evaluation of 11-22 is written on 11-23
	fit := periodization.Fit{Maintenance: 2700, Deficit: 500, Mass: 70, ProteinG: 130, CarbFloorG: 130, CarbCeilingG: 400}
	stored := model.CoachingPlan{EnergyKcal: 2200, ProteinG: 130, CarbsG: 310, FatG: 48.9, SessionClass: periodization.Rest}
	saved, err := json.Marshal(map[string]any{
		"energy_target_kcal": stored.EnergyKcal, "protein_target_g": stored.ProteinG, "carb_target_g": stored.CarbsG,
		"fat_target_g": stored.FatG, "session_class": stored.SessionClass, "deficit_suspended": false, "deficit_suspended_reason": nil,
		"fit": fit,
	})
	if err != nil {
		t.Fatal(err)
	}
	r.exec(t, `UPDATE nutrition.daily_energy_states SET plan=(plan-'recovery_off') || $2::jsonb WHERE user_id=$1 AND day=$3::date`, r.athlete, string(saved), evaluated)
	// The rig's lunch is the seeded apple, which has no carbohydrate value (the seed gives energy, protein and fat),
	// so its day has no carbohydrate intake and the evaluation no carbohydrate adherence. Give it the 200 g the
	// assertions below read, as TestFrozenPlanDoesNotOutliveTheKillSwitch does.
	r.exec(t, `UPDATE nutrition.meal_items i SET nutrients = i.nutrients || '{"carbohydrates":{"amount":200}}'::jsonb
		FROM nutrition.meals m WHERE m.id=i.meal_id AND m.user_id=i.user_id AND m.user_id=$1 AND m.local_date=$2::date`, r.athlete, evaluated)

	// What the brief serves for that day with two signals: not the stored plan.
	decision := periodization.DecideDeficit(stored, periodization.FatLoss, false,
		periodization.DeficitSignals{LoadAboveUsual: true, FuelLow: true})
	served := periodization.Variant(stored, fit, decision, "")
	if decision.State != periodization.DeficitLoosened || !decision.Moved || served.EnergyKcal != 2450 ||
		served.CarbsG == stored.CarbsG || served.EnergyKcal == stored.EnergyKcal {
		t.Fatalf("the day must be one the brief loosens: decision %+v, stored %+v, served %+v", decision, stored, served)
	}

	observe := func() (model.N2RScore, string, float64) {
		t.Helper()
		var result model.N2RScore
		err := r.st.nutritionTx(t.Context(), r.athlete, pgx.TxOptions{}, func(tx pgx.Tx) error {
			profile, err := readN2RProfile(t.Context(), tx, r.athlete, false)
			if err != nil {
				return err
			}
			history, err := readN2RHistoryWith(t.Context(), tx, r.athlete, *profile, evaluated, day, r.read, false, statusTestVersion)
			if err != nil {
				return err
			}
			result = history.n2r(evaluated, false)
			return writeCoachingEvaluation(t.Context(), tx, r.athlete, day, time.UTC, r.read, history, false)
		})
		if err != nil {
			t.Fatal(err)
		}
		var evaluation string
		var carbs float64
		if err := r.root.QueryRow(t.Context(), `SELECT to_jsonb(e)::text,(adherence->>'carbs')::float8 FROM nutrition.model_evaluation_logs e
			WHERE user_id=$1 AND day=$2::date`, r.athlete, evaluated).Scan(&evaluation, &carbs); err != nil {
			t.Fatal(err)
		}
		return result, evaluation, carbs
	}
	with, before, carbs := observe()

	// The budget is the saved plan's, not the served variant's.
	if with.Budget.EnergyTarget != stored.EnergyKcal || with.Budget.CarbTarget != stored.CarbsG {
		t.Fatalf("N2R budget %+v, want the saved plan's %v kcal and %v g (served: %v kcal, %v g)",
			with.Budget, stored.EnergyKcal, stored.CarbsG, served.EnergyKcal, served.CarbsG)
	}
	// The adherence is the logged carbohydrate (200 g, the rig's lunch on 11-22) against the saved plan's target.
	if want := 200 / stored.CarbsG; math.Abs(carbs-want) > 1e-9 || math.Abs(carbs-200/served.CarbsG) < 1e-9 {
		t.Fatalf("carbohydrate adherence %v, want %v against the saved plan (not %v against the served variant)", carbs, want, 200/served.CarbsG)
	}

	// Without the saved Fit nothing a variant is built from exists, and the numbers stay the same.
	r.exec(t, `UPDATE nutrition.daily_energy_states SET plan=plan-'fit'-'recovery_off_fit'-'protective_fit'-'protective_recovery_off_fit'
		WHERE user_id=$1`, r.athlete)
	r.exec(t, `DELETE FROM nutrition.model_evaluation_logs WHERE user_id=$1`, r.athlete)
	without, after, _ := observe()
	if !reflect.DeepEqual(with, without) || before != after {
		t.Fatal("removing the brief fits changed the N2R budget or the adherence evaluation")
	}
}
