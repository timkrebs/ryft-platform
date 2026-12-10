package store

// Reproductions of the Codex round-2 findings on #314 (D375). Every symbol here exists at f9a5f43, so this file runs
// alone against that commit: each test fails there and passes with the fixes.

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

// n2rMealIn logs a meal whose items carry nutrients, in the zone the phone was in.
func n2rMealIn(t *testing.T, st *Store, root *pgxpool.Pool, user uuid.UUID, at time.Time, zone, nutrients string) {
	t.Helper()
	ctx := context.Background()
	meal, _, err := st.CreateNutritionMeal(ctx, user, model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: zone, MealType: "snack", InputMethod: "manual_search",
		Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 100, Unit: "g"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET nutrients=$2::jsonb WHERE meal_id=$1`, meal.ID, nutrients); err != nil {
		t.Fatal(err)
	}
}

// ---- F1: a late bedtime correction ------------------------------------------------------------------------------

// Codex r2 F1 (#314): the night of the 19th is saved while only the expected 01:30 bedtime is known, so the 01:00
// coffee on the 20th is its evidence. Two days later the wearable backfills that night (asleep at 00:30, before the
// coffee). The live tick on the 22nd reaches only the wake dates 21 and 22; the 21st's window now opens at 00:30 and
// takes the coffee. The 20th's saved exposure must not stay verified beside it: one coffee, one verified night.
func TestR2LateBedtimeLeavesOneVerifiedExposure(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "01:30")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-12", 10, "2026-11-21") // 12 to 22 November
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-20T01:00:00Z"), n2rCoffee100)
	r1Refresh(t, st, user, "2026-11-20", utc("2026-11-20T12:00:00Z"), policy)
	if _, exposure, _, _ := r1Stored(t, root, user, "2026-11-20"); !near(exposure, 100*math.Exp2(-0.5/5)) {
		t.Fatalf("setup: the night of the 19th has exposure %v, want the coffee half an hour before the expected bedtime", exposure)
	}
	if _, err := root.Exec(ctx, `UPDATE daily_scores SET sleep_start='2026-11-20T00:30:00Z',sleep_end='2026-11-20T07:30:00Z',
		sleep_actual_min=420,computed_at=now() WHERE user_id=$1 AND day='2026-11-20'`, user); err != nil {
		t.Fatal(err)
	}
	if err := st.RefreshN2RNights(ctx, utc("2026-11-22T12:00:00Z"), policy, func(uuid.UUID) bool { return true }); err != nil {
		t.Fatal(err)
	}
	_, first, _, _ := r1Stored(t, root, user, "2026-11-20")
	_, second, _, _ := r1Stored(t, root, user, "2026-11-21")
	if want := 100 * math.Exp2(-24.5/5); first != nil || !near(second, want) {
		t.Fatalf("verified exposures: night of the 19th %v, of the 20th %v. Want none on the 19th (asleep before the coffee) and %g on the 20th",
			first, second, want)
	}
}

// The other side of the shared boundary (internal review of the r2 fix): the night of the 20th is saved first, its
// window opening at the expected 01:30 on the 20th. The wearable then reports the night of the 19th asleep at 02:00,
// and the night of the 19th is rewritten: its window now runs to 02:00 and takes the 01:45 coffee, so the later
// night, whose saved floor is 01:30, loses its verified exposure.
func TestR2EarlierBedtimeChangeClearsLaterExposure(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "01:30")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-12", 10, "2026-11-21")
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-20T01:45:00Z"), n2rCoffee100)
	now := utc("2026-11-22T12:00:00Z")
	r1Refresh(t, st, user, "2026-11-21", now, policy)
	if _, exposure, _, _ := r1Stored(t, root, user, "2026-11-21"); !near(exposure, 100*math.Exp2(-23.75/5)) {
		t.Fatalf("setup: the night of the 20th has exposure %v, want the 01:45 coffee", exposure)
	}
	if _, err := root.Exec(ctx, `UPDATE daily_scores SET sleep_start='2026-11-20T02:00:00Z',sleep_end='2026-11-20T08:00:00Z',
		sleep_actual_min=360,computed_at=now() WHERE user_id=$1 AND day='2026-11-20'`, user); err != nil {
		t.Fatal(err)
	}
	r1Refresh(t, st, user, "2026-11-20", now, policy)
	_, first, _, _ := r1Stored(t, root, user, "2026-11-20")
	_, second, _, _ := r1Stored(t, root, user, "2026-11-21")
	if want := 100 * math.Exp2(-0.25/5); !near(first, want) || second != nil {
		t.Fatalf("verified exposures: night of the 19th %v, of the 20th %v. Want %g on the 19th (asleep after the coffee) and none on the 20th",
			first, second, want)
	}
}

// A night without any bedtime (no expected bedtime, the watch not worn) has no caffeine window: it must leave the
// previous night's verified exposure alone (internal review of the r2 fix).
func TestR2NightWithoutBedtimeKeepsPreviousExposure(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-12", 9, "2026-11-21")
	if _, err := root.Exec(ctx, `UPDATE daily_scores SET sleep_start='2026-11-19T23:00:00Z',sleep_end='2026-11-20T07:00:00Z',
		sleep_actual_min=480 WHERE user_id=$1 AND day='2026-11-20'`, user); err != nil {
		t.Fatal(err)
	}
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-19T18:00:00Z"), n2rCoffee100)
	now := utc("2026-11-21T12:00:00Z")
	r1Refresh(t, st, user, "2026-11-20", now, policy)
	r1Refresh(t, st, user, "2026-11-21", now, policy)
	if _, exposure, _, _ := r1Stored(t, root, user, "2026-11-20"); !near(exposure, 50) {
		t.Fatalf("night of the 19th: exposure %v after the next night without a bedtime, want 50 mg kept", exposure)
	}
}

// ---- F2: N2R without coaching -------------------------------------------------------------------------------

// Codex r2 F2 (#314): an N2R enrollee without a coaching profile reads workouts through the shared query. A 60-minute
// walk that scoring measured at strain 0 from a sampled curve (strain_measured, no average heart rate) is a light
// day: the low tier, 3.5 g/kg (245 g at 70 kg), not the unknown-intensity weight that makes it moderate (350 g).
func TestR2N2ROnlyMeasuredZeroWalkIsLow(t *testing.T) {
	st, root, user, _ := r1Account(t, "UTC", "23:00")
	ctx := context.Background()
	start := utc("2026-11-20T08:00:00Z")
	if _, err := root.Exec(ctx, `INSERT INTO workouts(id,user_id,activity,start_at,end_at,energy_kcal,strain,strain_measured)
		VALUES($1,$2,'walking',$3,$4,200,0,true)`, uuid.New(), user, start, start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var budget model.N2RBudget
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if coaching, err := readCoachingState(ctx, tx, user, false); err != nil || coaching != nil {
			t.Fatalf("setup: want an N2R-only enrollee, coaching profile %+v, %v", coaching, err)
		}
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil || p == nil {
			t.Fatalf("profile %+v, %v", p, err)
		}
		h, err := readN2RHistory(ctx, tx, user, *p, "2026-11-20", "2026-11-20", utc("2026-11-21T12:00:00Z"), "", namesAthleteStatus)
		budget = h.n2r("2026-11-20", true).Budget
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if budget.Strain != "low" || math.Abs(budget.CarbTarget-245) > 1e-6 {
		t.Fatalf("measured-zero walk: tier %q, carb target %g. Want low and 245 g", budget.Strain, budget.CarbTarget)
	}
}

// ---- F4: the coaching evaluation across a skipped midnight -------------------------------------------------------

// Codex r2 F4 (#314): America/Santiago skips 2026-09-06 00:00. The capture of the 7th evaluates the 6th, the plan
// frozen on the 6th, never the 5th.
func TestR2CoachingEvaluationAfterSkippedMidnight(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-08-01"
	allowCoachingAccounts(t, st, user)
	seedCoachingN2R(t, st, root, user, utc("2026-08-20T12:00:00Z"))
	if _, err := root.Exec(ctx, "UPDATE users SET tz='America/Santiago' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.captureCoachingDay(ctx, user, "2026-09-06", utc("2026-09-06T23:00:00Z"), policy); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, root, `SELECT count(*) FROM nutrition.daily_energy_states WHERE user_id=$1 AND day='2026-09-06'`, user); n != 1 {
		t.Fatalf("setup: frozen plans for the 6th: %d, want 1", n)
	}
	if err := st.captureCoachingDay(ctx, user, "2026-09-07", utc("2026-09-07T23:00:00Z"), policy); err != nil {
		t.Fatal(err)
	}
	var days []string
	rows, err := root.Query(ctx, `SELECT day::text FROM nutrition.model_evaluation_logs WHERE user_id=$1 ORDER BY day`, user)
	if err != nil {
		t.Fatal(err)
	}
	if days, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	if len(days) != 1 || days[0] != "2026-09-06" {
		t.Fatalf("evaluated days %v, want [2026-09-06]", days)
	}
}

// ---- F5: caffeine logged in a zone ahead -----------------------------------------------------------------------

// Codex r2 F5 (#314): a Honolulu account with a 01:30 bedtime drinks a coffee at 00:45 on the 20th (Honolulu), logged
// in Pacific/Kiritimati where it is already the 21st. It belongs to the night of the 19th (wake date 20th) once.
func TestR2CaffeineLoggedInAZoneAheadCounts(t *testing.T) {
	st, root, user, policy := r1Account(t, "Pacific/Honolulu", "01:30")
	seedN2RRecoveryDays(t, root, user, "2026-11-12", 9, "2026-11-20") // 12 to 21 November
	n2rMealIn(t, st, root, user, utc("2026-11-20T10:45:00Z"), "Pacific/Kiritimati", n2rCoffee100)
	r1Refresh(t, st, user, "2026-11-20", utc("2026-11-21T12:00:00Z"), policy)
	bed, exposure, _, _ := r1Stored(t, root, user, "2026-11-20")
	if want := 100 * math.Exp2(-0.75/5); !near(bed, want) || !near(exposure, want) {
		t.Fatalf("night of the 19th: bed %v, exposure %v. Want %g mg (the coffee 45 minutes before the bedtime)", bed, exposure, want)
	}
}
