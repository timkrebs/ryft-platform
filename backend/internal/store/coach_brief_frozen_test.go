package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/periodization"
)

// This file calls liveCoachBriefPlans and frozenCoachBriefPlans, which d59ca80 lacks; the other brief tests compile there.

// frozenBriefReads runs both readers of the brief's plans for day in one snapshot.
func frozenBriefReads(t *testing.T, r frozenBriefRig, day string, now time.Time, checkins bool) (frozen, live CoachBriefNutrition, served bool) {
	t.Helper()
	ctx := t.Context()
	err := r.st.nutritionTx(ctx, r.athlete, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		goal, err := readCoachingState(ctx, tx, r.athlete, false)
		if err != nil || goal == nil {
			t.Fatalf("goal profile: %v, %v", goal, err)
		}
		current, err := currentConsent(ctx, tx, r.athlete)
		if err != nil || current == nil {
			t.Fatalf("consent: %v, %v", current, err)
		}
		if frozen, served, err = frozenCoachBriefPlans(ctx, tx, r.athlete, day, now, time.UTC, goal, checkins, namingStatusPolicy); err != nil {
			return err
		}
		live, err = liveCoachBriefPlans(ctx, tx, r.athlete, day, now, time.UTC, goal, current, checkins, namingStatusPolicy, statusTestVersion)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return frozen, live, served
}

// The bounded read of a frozen day is the live walk's answer: the plan and its day before (the sick day's protective
// variant, the plain day's saved plan, with the recovery flag on and off), the planned-session evidence and the gate's
// fourteen days with their intake, fasting rule, confirmation and frozen energy.
func TestFrozenCoachBriefPlansEqualTheLiveWalk(t *testing.T) {
	r := newFrozenBriefRig(t)
	for _, tt := range []struct {
		name, day string
		sick      bool
	}{
		{"plain day", "2026-11-23", false},
		{"sick day with a protective variant", "2026-11-24", true},
	} {
		for _, checkins := range []bool{false, true} {
			frozen, live, served := frozenBriefReads(t, r, tt.day, r.read, checkins)
			if tt.sick {
				if served || live.Plan == nil || live.Plan.CarbsG < sickCarbFloor {
					t.Fatalf("%s: open fuel gate must walk the live evidence", tt.name)
				}
				continue
			}
			if !served {
				t.Fatalf("%s (check-ins %v): not served from the frozen rows", tt.name, checkins)
			}
			if !reflect.DeepEqual(frozen.Plan, live.Plan) || !reflect.DeepEqual(frozen.Yesterday, live.Yesterday) ||
				!reflect.DeepEqual(frozen.TodayEvidence.History, live.TodayEvidence.History) {
				t.Fatalf("%s (check-ins %v) differs:\nfrozen %+v\nlive   %+v", tt.name, checkins, frozen, live)
			}
			if frozen.Plan == nil || frozen.Yesterday == nil || tt.sick && frozen.Plan.CarbsG < sickCarbFloor {
				t.Fatalf("%s: plan %+v, yesterday %+v", tt.name, frozen.Plan, frozen.Yesterday)
			}
			// 11-24 was frozen with its planned ZONE2_LOW session (newFrozenBriefRig): the true case, not only false.
			if frozen.Plan.PlannedSession != (tt.day == "2026-11-24") || tt.day == "2026-11-24" && frozen.Plan.SessionClass != periodization.Zone2 {
				t.Fatalf("%s: planned session %v for class %q", tt.name, frozen.Plan.PlannedSession, frozen.Plan.SessionClass)
			}

		}
	}
}

// Anything the frozen rows cannot answer takes the live walk, whose answer the brief serves unchanged.
func TestFrozenCoachBriefPlansFallBackToTheLiveWalk(t *testing.T) {
	r := newFrozenBriefRig(t)
	ctx := t.Context()
	fallsBack := func(name, day string, now time.Time) {
		t.Helper()
		frozen, live, served := frozenBriefReads(t, r, day, now, false)
		if served || !reflect.DeepEqual(frozen, CoachBriefNutrition{}) {
			t.Fatalf("%s: served from the frozen rows: %+v", name, frozen)
		}
		got, err := r.st.ReadCoachBriefNutrition(ctx, r.athlete, day, now, time.UTC, r.grant, true, true, false, namingStatusPolicy)
		if err != nil || !reflect.DeepEqual(got.Plan, live.Plan) || !reflect.DeepEqual(got.Yesterday, live.Yesterday) ||
			!reflect.DeepEqual(got.TodayEvidence.History, live.TodayEvidence.History) {
			t.Fatalf("%s: %+v, %v\nlive %+v", name, got, err, live)
		}
	}
	fallsBack("today", "2026-11-24", r.now)
	fallsBack("the day before has no row", "2026-11-22", r.read)
	r.exec(t, `UPDATE nutrition.daily_energy_states SET plan=plan-'protective'-'protective_recovery_off' WHERE user_id=$1 AND day='2026-11-24'`, r.athlete)
	fallsBack("a sick day without a protective variant", "2026-11-24", r.read)
	r.exec(t, `UPDATE nutrition.user_goal_profiles SET active_from='2026-11-24' WHERE user_id=$1`, r.athlete)
	fallsBack("the day before the goal's active date", "2026-11-24", r.read)
}

func TestFrozenShownVsRecoveryOff(t *testing.T) {
	r := newFrozenBriefRig(t)
	// Close the gate for this fixture. Install a pair whose exact macro targets
	// differ without requiring the live check-in to remain readable.
	r.exec(t, `UPDATE nutrition.coaching_feedback SET data=data-'intake_complete' WHERE user_id=$1`, r.athlete)
	// A 1.3.0 capture saves recovery_off with its fit beside it (frozenPlan); a recovery_off without one is a 1.2.0
	// row, which the fast path leaves to the walk (X2), so the pair carries the row's fit as recovery_off_fit.
	r.exec(t, `UPDATE nutrition.daily_energy_states SET plan=
		plan || '{"energy_target_kcal":2450,"protein_target_g":156,"carb_target_g":320,"fat_target_g":60,
		"recovery_off":{"energy_target_kcal":2200,"protein_target_g":156,"carb_target_g":230,"fat_target_g":73}}'
		|| jsonb_build_object('recovery_off_fit',plan->'fit')
		WHERE user_id=$1 AND day='2026-11-23'`, r.athlete)
	for _, test := range []struct {
		on                 bool
		energy, carbs, fat float64
	}{{true, 2450, 320, 60}, {false, 2200, 230, 73}} {
		frozen, live, served := frozenBriefReads(t, r, "2026-11-23", r.read, test.on)
		if !served || frozen.Plan == nil || !reflect.DeepEqual(frozen.Plan, live.Plan) {
			t.Fatal("frozen and live paths did not select the same variant")
		}
		if p := frozen.Plan; p.EnergyKcal != test.energy || p.ProteinG != 156 || p.CarbsG != test.carbs || p.FatG != test.fat {
			t.Fatalf("recovery on %t: energy and macros differ from the selected snapshot", test.on)
		}
	}
}
