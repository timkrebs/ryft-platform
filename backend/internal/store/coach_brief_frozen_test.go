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
func frozenBriefReads(t *testing.T, r frozenBriefRig, day string, now time.Time, checkins bool) (frozen, live coachBriefPlans, served bool) {
	t.Helper()
	ctx := t.Context()
	err := r.st.nutritionTx(ctx, r.athlete, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		goal, err := readCoachingProfile(ctx, tx, r.athlete, false)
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
		live, err = liveCoachBriefPlans(ctx, tx, r.athlete, day, now, time.UTC, goal, current, checkins, namingStatusPolicy)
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
			if !served {
				t.Fatalf("%s (check-ins %v): not served from the frozen rows", tt.name, checkins)
			}
			if !reflect.DeepEqual(frozen, live) {
				t.Fatalf("%s (check-ins %v) differs:\nfrozen %+v\nlive   %+v", tt.name, checkins, frozen, live)
			}
			if frozen.plan == nil || frozen.yesterday == nil || tt.sick && frozen.plan.CarbsG < sickCarbFloor {
				t.Fatalf("%s: plan %+v, yesterday %+v", tt.name, frozen.plan, frozen.yesterday)
			}
			// 11-24 was frozen with its planned ZONE2_LOW session (newFrozenBriefRig): the true case, not only false.
			if frozen.plan.PlannedSession != (tt.day == "2026-11-24") || tt.day == "2026-11-24" && frozen.plan.SessionClass != periodization.Zone2 {
				t.Fatalf("%s: planned session %v for class %q", tt.name, frozen.plan.PlannedSession, frozen.plan.SessionClass)
			}
			// 11-22 holds a confirmed meal and a frozen row, 11-23 a confirmed fasting day with a frozen row.
			gate := frozen.history
			if tt.day == "2026-11-24" {
				if gate[13].Intake == nil || *gate[13].Intake != 0 || !gate[13].Fasting || !gate[13].IntakeConfirmed || frozen.frozenEnergy[13] <= 0 {
					t.Fatalf("%s: fasting day %+v, frozen energy %v", tt.name, gate[13], frozen.frozenEnergy[13])
				}
				if gate[12].Intake == nil || *gate[12].Intake <= 0 || !gate[12].IntakeConfirmed || frozen.frozenEnergy[12] <= 0 {
					t.Fatalf("%s: meal day %+v, frozen energy %v", tt.name, gate[12], frozen.frozenEnergy[12])
				}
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
		if served || !reflect.DeepEqual(frozen, coachBriefPlans{}) {
			t.Fatalf("%s: served from the frozen rows: %+v", name, frozen)
		}
		got, err := r.st.ReadCoachBriefNutrition(ctx, r.athlete, day, now, time.UTC, r.grant, true, true, false, namingStatusPolicy)
		if err != nil || !reflect.DeepEqual(got.Plan, live.plan) || !reflect.DeepEqual(got.Yesterday, live.yesterday) ||
			!reflect.DeepEqual(got.History, live.history) || !reflect.DeepEqual(got.FrozenEnergy, live.frozenEnergy) {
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
