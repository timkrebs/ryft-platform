package store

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

// n2rMealWithNutrients logs one apple and replaces its nutrient snapshot, so a test says exactly which caffeine
// amount (if any) the item carries.
func n2rMealWithNutrients(t *testing.T, st *Store, root *pgxpool.Pool, user uuid.UUID, at time.Time, nutrients string) {
	t.Helper()
	ctx := context.Background()
	meal, _, err := st.CreateNutritionMeal(ctx, user, diaryGrant(t, st, user), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: "UTC", MealType: "snack", InputMethod: "manual_search",
		Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 100, Unit: "g"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET nutrients=$2::jsonb WHERE meal_id=$1`, meal.ID, nutrients); err != nil {
		t.Fatal(err)
	}
}

const (
	n2rZeroCaffeine = `{"caffeine":{"amount":0,"unit":"mg"}}`
	n2rCoffee100    = `{"caffeine":{"amount":100,"unit":"mg"}}`
	n2rNoCaffeine   = `{"energy_kcal":{"amount":2,"unit":"kcal"}}` // a coffee logged without an amount
)

func seedN2RRecoveryDays(t *testing.T, root *pgxpool.Pool, user uuid.UUID, from string, days int, spike string) {
	t.Helper()
	// Seven calm resting-heart-rate days before each date and one raised day: a measured outcome for the spike's night.
	if _, err := root.Exec(context.Background(), `INSERT INTO daily_scores(user_id,day,rhr)
		SELECT $1,$2::date+i,CASE WHEN $2::date+i=$4::date THEN 55 ELSE 50 END FROM generate_series(0,$3) i`, user, from, days, spike); err != nil {
		t.Fatal(err)
	}
}

// Review H2, from the meal log to the calibration pair: an explicit 0 mg item beside a coffee without a caffeine
// amount shows its partial subtotal, but the night writes no calibration exposure and does not move the watermark.
func TestN2RCalibrationIgnoresIncompleteCaffeineLog(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-11-26"
	wake := utc("2026-11-20T00:00:00Z")
	if _, err := root.Exec(ctx, "UPDATE users SET tz='UTC' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 7, "2026-11-20")
	intake := wake.AddDate(0, 0, -1)
	n2rMealWithNutrients(t, st, root, user, intake.Add(8*time.Hour), n2rZeroCaffeine)
	n2rMealWithNutrients(t, st, root, user, intake.Add(9*time.Hour), n2rNoCaffeine)
	now := wake.Add(36 * time.Hour)
	date := wake.Format(time.DateOnly)
	night := func() (shown, exposure *float64, calibrated string) {
		t.Helper()
		if written, err := st.refreshN2RNight(ctx, dueNight{UserID: user, Date: date}, now, policy); err != nil || !written {
			t.Fatalf("refresh: %v, %v", written, err)
		}
		if err := root.QueryRow(ctx, `SELECT b.caffeine_bed_mg,b.caffeine_calibration_mg,coalesce(p.last_calibrated_day::text,'')
			FROM nutrition.daily_biometric_baselines b JOIN nutrition.n2r_profiles p USING(user_id)
			WHERE b.user_id=$1 AND b.wake_date=$2::date`, user, date).Scan(&shown, &exposure, &calibrated); err != nil {
			t.Fatal(err)
		}
		return shown, exposure, calibrated
	}
	shown, exposure, calibrated := night()
	if shown == nil || *shown != 0 || exposure != nil || calibrated != "" {
		t.Fatalf("incomplete night: shown %v, calibration exposure %v, tuned through %q. Want the subtotal 0, no exposure and no tuning", shown, exposure, calibrated)
	}
	// The same night with the amount filled in is evidence, and tunes.
	if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET nutrients=$1::jsonb WHERE user_id=$2 AND nutrients=$3::jsonb`,
		n2rCoffee100, user, n2rNoCaffeine); err != nil {
		t.Fatal(err)
	}
	if _, exposure, calibrated = night(); exposure == nil || calibrated != date {
		t.Fatalf("complete night: calibration exposure %v, tuned through %q. Want an exposure and %s", exposure, calibrated, date)
	}
}

func n2rRebuildState(t *testing.T, root *pgxpool.Pool, user uuid.UUID) string {
	t.Helper()
	var state string
	if err := root.QueryRow(context.Background(), `SELECT
		(SELECT coalesce(calibrated_half_life_h::text,'-')||'/'||coalesce(last_calibrated_day::text,'-') FROM nutrition.n2r_profiles WHERE user_id=$1)||' '||
		(SELECT coalesce(string_agg(wake_date||':'||coalesce(n2r_score_breakdown->>'version','')||':'||effective_caffeine_half_life_h||':'||
			coalesce(caffeine_calibration_mg::text,'-'),',' ORDER BY wake_date),'') FROM nutrition.daily_biometric_baselines WHERE user_id=$1)`,
		user).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

// Review H2 (rebuild) and M4: the recompute returns the account's learning to the prior before it rewrites the
// window, so a watermark the live tick advanced past an older night does not skip that night's tuning, and a
// rerun gives the same result.
func TestN2RRecomputeRebuildsCalibration(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	allowNutritionRollout(t, st, user)
	ctx := context.Background()
	const policy = "2026-11-26"
	now := utc("2026-11-21T12:00:00Z")
	if _, err := root.Exec(ctx, "UPDATE users SET tz='UTC' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	seedN2RRecoveryDays(t, root, user, "2026-11-05", 16, "2026-11-15")
	// Legacy state: partial pairs of old nights outside the window, a learned half-life and a watermark the live
	// tick advanced past the night of 15 November.
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,rhr_delta,change,alcohol_g_kg,caffeine_calibration_mg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		SELECT $1,'2026-10-01'::date+i,i*.5,'stable',0,i*5,0,6,'{"version":"1.0.0"}'::jsonb FROM generate_series(0,12) i`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=6,last_calibrated_day='2026-11-20' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-14T18:00:00Z"), n2rCoffee100)

	run := func() {
		t.Helper()
		if n, enrolled, eligible, err := st.RecomputeN2RNights(ctx, user, 10, now, policy); err != nil || n != 10 || !enrolled || !eligible {
			t.Fatalf("recompute: %d nights, enrolled %v, eligible %v, %v", n, enrolled, eligible, err)
		}
	}
	run()
	var legacyPairs, legacyKept int
	if err := root.QueryRow(ctx, `SELECT count(*) FILTER (WHERE caffeine_calibration_mg IS NOT NULL),count(*)
		FROM nutrition.daily_biometric_baselines WHERE user_id=$1 AND wake_date<'2026-11-12'`, user).Scan(&legacyPairs, &legacyKept); err != nil || legacyPairs != 0 || legacyKept != 13 {
		t.Fatalf("partial legacy pairs after the rebuild: %d of %d rows, %v", legacyPairs, legacyKept, err)
	}
	var half *float64
	var tuned string
	if err := root.QueryRow(ctx, `SELECT calibrated_half_life_h,coalesce(last_calibrated_day::text,'') FROM nutrition.n2r_profiles WHERE user_id=$1`,
		user).Scan(&half, &tuned); err != nil || half != nil || tuned != "2026-11-15" {
		t.Fatalf("relearned calibration %v through %q, %v. Want the prior and the night of 15 November (the old watermark must not skip it)", half, tuned, err)
	}
	first := n2rRebuildState(t, root, user)
	run()
	if second := n2rRebuildState(t, root, user); second != first {
		t.Fatalf("a rerun changed the result:\n first %s\nsecond %s", first, second)
	}
}

// Review M4: the recompute holds the account's profile row from its first write to the commit, the row the live
// tick locks for every night, so the tick cannot interleave between two rewritten nights.
func TestN2RRecomputeHoldsAccountLock(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	allowNutritionRollout(t, st, user)
	ctx := context.Background()
	const policy = "2026-11-26"
	now := utc("2026-11-21T12:00:00Z")
	if _, err := root.Exec(ctx, "UPDATE users SET tz='UTC' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	seedN2RRecoveryDays(t, root, user, "2026-11-05", 16, "2026-11-15")
	held, err := root.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(ctx)
	if _, err := held.Exec(ctx, `SELECT 1 FROM nutrition.n2r_profiles WHERE user_id=$1 FOR UPDATE`, user); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, _, err := st.RecomputeN2RNights(ctx, user, 10, now, policy)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("recompute finished while another writer held the account's profile row: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A single legacy row would complete a 14-pair tuning window and raise the
// half-life if the query admitted it.
func TestN2RTuningRequiresVerifiedExposureVersion(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	wake := utc("2026-11-20T00:00:00Z")
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70}); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,rhr_delta,change,alcohol_g_kg,caffeine_calibration_mg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		SELECT $1,$2::date-13+i,i*.5,'stable',0,i*5,0,5,
			jsonb_build_object('version',CASE WHEN i=12 THEN '1.1.0' ELSE '1.2.0' END)
		FROM generate_series(0,13) i`, user, wake.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		return tuneN2R(ctx, tx, user, n2rProfile{}, wake)
	}); err != nil {
		t.Fatal(err)
	}
	var half float64
	if err := root.QueryRow(ctx, `SELECT coalesce(calibrated_half_life_h,5) FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&half); err != nil || half != 5 {
		t.Fatalf("half-life %g, want 5 after excluding the legacy exposure: %v", half, err)
	}
}

func TestN2RNightIncludesCaffeineAfterMidnightBeforeBed(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-11-26"
	const date = "2026-11-20"
	serveTestPilot(st, policy)
	bed := utc("2026-11-20T01:30:00Z")
	now := utc("2026-11-20T09:00:00Z")
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -5))
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO daily_scores(user_id,day,rhr,sleep_start,sleep_end,sleep_actual_min)
		VALUES($1,$2::date,55,$3,$4,390)`, user, date, bed, bed.Add(390*time.Minute)); err != nil {
		t.Fatal(err)
	}
	n2rMealWithNutrients(t, st, root, user, bed.Add(-time.Hour), n2rCoffee100)
	n2rMealWithNutrients(t, st, root, user, bed.Add(time.Hour), n2rNoCaffeine)
	refresh := func() (shown, exposure *float64) {
		t.Helper()
		if written, err := st.refreshN2RNight(ctx, dueNight{UserID: user, Date: date}, now, policy); err != nil || !written {
			t.Fatalf("refresh: %v, %v", written, err)
		}
		if err := root.QueryRow(ctx, `SELECT caffeine_bed_mg,caffeine_calibration_mg
			FROM nutrition.daily_biometric_baselines WHERE user_id=$1 AND wake_date=$2::date`, user, date).Scan(&shown, &exposure); err != nil {
			t.Fatal(err)
		}
		return
	}
	shown, exposure := refresh()
	want := 100 * math.Exp2(-1.0/5)
	if shown == nil || exposure == nil || math.Abs(*shown-want) > .001 || math.Abs(*exposure-want) > .001 {
		t.Fatalf("want %g mg at bed and for calibration from the pre-bed coffee; got %v, %v", want, shown, exposure)
	}
	briefing, err := st.CoachingBriefing(ctx, user, now)
	if err != nil || briefing.Yesterday == nil || briefing.Yesterday.CaffeineBedMg == nil || math.Abs(*briefing.Yesterday.CaffeineBedMg-want) > .001 {
		t.Fatalf("briefing should show the same exposure: %+v, %v", briefing.Yesterday, err)
	}
	// The daily summary fetches only the intake date. Exercise the expected
	// fallback there with no recorded bedtime and the coffee on the wake date.
	if _, err := root.Exec(ctx, `UPDATE daily_scores SET sleep_start=NULL WHERE user_id=$1 AND day=$2::date`, user, date); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "01:30"}); err != nil {
		t.Fatal(err)
	}
	days := []model.NutritionDaily{{LocalDate: bed.AddDate(0, 0, -1).Format(time.DateOnly)}}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return addN2RDays(ctx, tx, user, days, now, "")
	}); err != nil {
		t.Fatal(err)
	}
	daily := days[0].N2R
	if daily == nil || daily.BedtimeSource != model.N2RBedtimeExpected ||
		daily.CaffeineBedMg == nil || math.Abs(*daily.CaffeineBedMg-want) > .001 {
		t.Fatalf("daily score should include the coffee before expected bedtime: %+v", daily)
	}
	n2rMealWithNutrients(t, st, root, user, bed.Add(-30*time.Minute), n2rNoCaffeine)
	shown, exposure = refresh()
	if shown == nil || math.Abs(*shown-want) > .001 || exposure != nil {
		t.Fatalf("pre-bed item of unknown amount: want the partial subtotal and no calibration exposure, got %v, %v", shown, exposure)
	}
}

func TestN2RRecomputePreservesOlderVerifiedPairs(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	allowNutritionRollout(t, st, user)
	ctx := context.Background()
	const policy = "2026-11-26"
	now := utc("2026-11-30T12:00:00Z") // window starts 1 November
	if _, err := root.Exec(ctx, "UPDATE users SET tz='UTC' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	// Thirteen verified pairs just outside the rebuild, within the first
	// rebuilt night's lookback. The evening coffee completes the window. Each saved breakdown carries the bedtime it
	// used (the expected 23:00 of its intake date), as every saved night with an exposure does: the rebuilt night of
	// 1 November checks its neighbour's against its own window (D375, r2 F1).
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,rhr_delta,change,alcohol_g_kg,caffeine_calibration_mg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		SELECT $1,'2026-10-18'::date+i,i*.5,'stable',0,i*5,0,5,
			jsonb_build_object('version',CASE WHEN i=0 THEN '1.1.0' ELSE '1.2.0' END,
				'bedtime',('2026-10-18'::date+i-1+time '23:00') AT TIME ZONE 'UTC')
		FROM generate_series(0,13) i`, user); err != nil {
		t.Fatal(err)
	}
	seedN2RRecoveryDays(t, root, user, "2026-10-25", 7, "2026-11-01")
	n2rMealWithNutrients(t, st, root, user, utc("2026-10-31T23:00:00Z"), n2rCoffee100)
	if n, enrolled, eligible, err := st.RecomputeN2RNights(ctx, user, 30, now, policy); err != nil || n != 1 || !enrolled || !eligible {
		t.Fatalf("recompute: %d nights, enrolled %v, eligible %v, %v", n, enrolled, eligible, err)
	}
	var verified, legacy int
	if err := root.QueryRow(ctx, `SELECT count(caffeine_calibration_mg) FILTER (WHERE wake_date>'2026-10-18'),
		count(caffeine_calibration_mg) FILTER (WHERE wake_date='2026-10-18')
		FROM nutrition.daily_biometric_baselines WHERE user_id=$1 AND wake_date<'2026-11-01'`, user).Scan(&verified, &legacy); err != nil || verified != 13 || legacy != 0 {
		t.Errorf("older pairs: %d verified, %d legacy; want 13 and 0: %v", verified, legacy, err)
	}
	var half float64
	if err := root.QueryRow(ctx, `SELECT coalesce(calibrated_half_life_h,5) FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&half); err != nil || half != 5.5 {
		t.Fatalf("half-life %g, want 5.5 with preserved pairs: %v", half, err)
	}
}
