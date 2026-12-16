package store

// Reproductions of the Codex round-1 findings on #314 (D375). Every symbol here exists at 7c477e2, so this file
// runs alone against that commit: each test below fails there and passes with the fixes.
// Tests that need the new column or helpers are in n2r_r1_fix_test.go.

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
)

// ---- F2: learning from unverified pairs ------------------------------------------------------------------------

// A saved night keeps its half-life snapshot on live refresh only when its version is verified (D354, D375).
func TestR1KeptHalfLifeOnlyForVerifiedVersions(t *testing.T) {
	v100, v110, v120 := "1.0.0", "1.1.0", "1.2.0"
	for _, tc := range []struct {
		name    string
		version *string
		want    float64
	}{
		{"unversioned", nil, 0},
		{"1.0.0", &v100, 0},
		{"1.1.0 may come from partial pairs", &v110, 0},
		{"1.2.0 is verified", &v120, 7.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := keptN2RHalfLife(7.5, tc.version, false); got != tc.want {
				t.Fatalf("kept %g, want %g", got, tc.want)
			}
		})
	}
	found := false
	for _, v := range verifiedN2RExposureVersions {
		found = found || v == score.N2RVersion
	}
	if !found {
		t.Fatalf("the current N2R version %s is not in the verified list %v: the calibration it tunes would be read as unverified",
			score.N2RVersion, verifiedN2RExposureVersions)
	}
}

// r1Account is an account in UTC with a consent and a profile, ready for nights.
func r1Account(t *testing.T, tz, expectedBedtime string) (*Store, *pgxpool.Pool, uuid.UUID, string) {
	t.Helper()
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-11-26"
	if _, err := root.Exec(ctx, "UPDATE users SET tz=$2 WHERE id=$1", user, tz); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: expectedBedtime}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	return st, root, user, policy
}

func r1Refresh(t *testing.T, st *Store, user uuid.UUID, date string, now time.Time, policy string) {
	t.Helper()
	if written, err := st.refreshN2RNight(context.Background(), dueNight{UserID: user, Date: date}, now, policy); err != nil || !written {
		t.Fatalf("refresh %s: %v, %v", date, written, err)
	}
}

// r1Stored is what a night persisted.
func r1Stored(t *testing.T, root *pgxpool.Pool, user uuid.UUID, date string) (bed, exposure, half, rhrDelta *float64) {
	t.Helper()
	if err := root.QueryRow(context.Background(), `SELECT caffeine_bed_mg,caffeine_calibration_mg,effective_caffeine_half_life_h,rhr_delta
		FROM nutrition.daily_biometric_baselines WHERE user_id=$1 AND wake_date=$2::date`, user, date).Scan(&bed, &exposure, &half, &rhrDelta); err != nil {
		t.Fatalf("night %s: %v", date, err)
	}
	return
}

func near(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-6 }

// An account whose half-life and watermark were learned by an older version (the new column is NULL) starts from
// the prior on the live path, even though that version learned 7.5 h and the verified pairs do not support raising.
func TestR1LiveRefreshIgnoresLegacyCalibration(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 9, "2026-11-20")
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-19T08:00:00Z"), n2rCoffee100)
	// Five verified pairs with the same exposure: no correlation, nothing to raise.
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,rhr_delta,change,alcohol_g_kg,caffeine_calibration_mg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		SELECT $1,'2026-11-14'::date+i,0,'stable',0,20,0,5,'{"version":"1.2.0"}'::jsonb FROM generate_series(0,4) i`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=7.5,last_calibrated_day='2026-11-19' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	r1Refresh(t, st, user, "2026-11-20", utc("2026-11-21T12:00:00Z"), policy)
	_, _, half, _ := r1Stored(t, root, user, "2026-11-20")
	var calibrated *float64
	var tuned string
	if err := root.QueryRow(ctx, `SELECT calibrated_half_life_h,coalesce(last_calibrated_day::text,'') FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&calibrated, &tuned); err != nil {
		t.Fatal(err)
	}
	if !near(half, 5) || calibrated != nil || tuned != "2026-11-20" {
		t.Fatalf("night half-life %v, stored calibration %v tuned through %q. Want the prior 5, no calibration and the night's watermark",
			half, calibrated, tuned)
	}
}

// A 1.1.0 night keeps no half-life snapshot on live refresh: it takes the account's current calibration.
func TestR1LiveRefreshDropsUnverifiedSnapshot(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 9, "2026-11-20")
	if _, err := root.Exec(context.Background(), `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,change,alcohol_g_kg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		VALUES($1,'2026-11-20','unavailable',0,0,7.5,'{"version":"1.1.0"}')`, user); err != nil {
		t.Fatal(err)
	}
	r1Refresh(t, st, user, "2026-11-20", utc("2026-11-21T12:00:00Z"), policy)
	if _, _, half, _ := r1Stored(t, root, user, "2026-11-20"); !near(half, 5) {
		t.Fatalf("refreshed 1.1.0 night kept half-life %v, want the prior 5", half)
	}
}

// ---- F3: one after-midnight coffee supplies one night ---------------------------------------------------------

func r1Meal(at time.Time, localDate string, mg *float64) model.NutritionMeal {
	item := model.NutritionMealItem{Nutrients: map[string]model.NutritionSnapValue{"energy_kcal": {Amount: 2, Unit: "kcal"}}}
	if mg != nil {
		item.Nutrients["caffeine"] = model.NutritionSnapValue{Amount: *mg, Unit: "mg"}
	}
	return model.NutritionMeal{ID: uuid.New(), ConsumedAt: at, LocalDate: localDate, Items: []model.NutritionMealItem{item}}
}

func r1History(loc *time.Location, expectedBedtime string, meals ...model.NutritionMeal) n2rHistory {
	h := n2rHistory{Profile: n2rProfile{N2RProfile: model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: expectedBedtime}, Location: loc},
		Meals: map[string][]model.NutritionMeal{}}
	for _, m := range meals {
		h.Meals[m.LocalDate] = append(h.Meals[m.LocalDate], m)
	}
	return h
}

func f64(v float64) *float64 { return &v }

// A 00:30 coffee before a 01:30 bedtime is the first night's evidence; the next night (its own meals start at
// midnight) must not count it again.
func TestR1AfterMidnightCoffeeSuppliesOneNight(t *testing.T) {
	coffee := r1Meal(utc("2026-11-20T00:30:00Z"), "2026-11-20", f64(100))
	h := r1History(time.UTC, "01:30", coffee)
	var nights []string
	for _, date := range []string{"2026-11-19", "2026-11-20"} {
		if n := h.n2r(date, true); n.CaffeineBedMg != nil {
			nights = append(nights, date)
		}
	}
	if len(nights) != 1 || nights[0] != "2026-11-19" {
		t.Fatalf("the coffee counts for nights %v, want only 2026-11-19 (bedtime 01:30 on the 20th)", nights)
	}
}

// An item of unknown caffeine that belongs to the first night's window cannot disqualify the second night.
func TestR1UnknownCaffeineItemDisqualifiesOneNight(t *testing.T) {
	h := r1History(time.UTC, "01:30",
		r1Meal(utc("2026-11-19T18:00:00Z"), "2026-11-19", f64(100)),
		r1Meal(utc("2026-11-20T00:30:00Z"), "2026-11-20", nil), // before the first night's 01:30 bedtime
		r1Meal(utc("2026-11-20T20:00:00Z"), "2026-11-20", f64(100)))
	exposure := func(date string) *float64 {
		in := h.input(date, true)
		return score.CaffeineCalibrationMg(score.N2R(in), in.BedtimeMeals())
	}
	if got := exposure("2026-11-19"); got != nil {
		t.Errorf("night with the unknown item in its window: exposure %v, want none", *got)
	}
	if got, want := exposure("2026-11-20"), 100*math.Exp2(-5.5/5); !near(got, want) {
		t.Errorf("next night: exposure %v, want %g from its own coffee", got, want)
	}
}

// The same two nights through the store: one coffee, one persisted exposure.
func TestR1AfterMidnightCoffeePersistsOnce(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "01:30")
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 9, "2026-11-20")
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-20T00:30:00Z"), n2rCoffee100)
	now := utc("2026-11-22T12:00:00Z")
	r1Refresh(t, st, user, "2026-11-20", now, policy)
	r1Refresh(t, st, user, "2026-11-21", now, policy)
	first, firstExposure, _, _ := r1Stored(t, root, user, "2026-11-20")
	second, secondExposure, _, _ := r1Stored(t, root, user, "2026-11-21")
	want := 100 * math.Exp2(-1.0/5)
	if !near(first, want) || !near(firstExposure, want) || second != nil || secondExposure != nil {
		t.Fatalf("first night %v/%v, second night %v/%v. Want %g mg on the first and nothing on the second", first, firstExposure, second, secondExposure, want)
	}
}

// ---- F4: the rebuild and consent changes --------------------------------------------------------------------

func r1WaitForLockWaiters(t *testing.T, root *pgxpool.Pool, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := root.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event_type='Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d sessions wait on a lock, want %d", n, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type r1Recompute struct {
	nights             int
	enrolled, eligible bool
	err                error
}

func r1StartRecompute(st *Store, user uuid.UUID, now time.Time, policy string) <-chan r1Recompute {
	done := make(chan r1Recompute, 1)
	go func() {
		var r r1Recompute
		r.nights, r.enrolled, r.eligible, r.err = st.RecomputeN2RNights(context.Background(), user, 10, now, policy)
		done <- r
	}()
	return done
}

// The rebuild takes the account's apply lock (the lock GrantConsent and RevokeConsent take) before anything else.
func TestR1RecomputeWaitsForAccountApplyLock(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	allowNutritionRollout(t, st, user)
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-05", 16, "2026-11-15")
	held, err := root.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(ctx)
	if _, err := held.Exec(ctx, lockApply, user); err != nil {
		t.Fatal(err)
	}
	done := r1StartRecompute(st, user, utc("2026-11-21T12:00:00Z"), policy)
	r1WaitForLockWaiters(t, root, 1)
	select {
	case r := <-done:
		t.Fatalf("the rebuild finished while another transaction held the account's apply lock: %+v", r)
	default:
	}
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.err != nil || r.nights != 10 || !r.eligible {
		t.Fatalf("rebuild after the lock was released: %+v", r)
	}
}

// A grant of a newer policy cannot commit while a rebuild runs: it waits for the rebuild's commit, and the rebuild
// replays every night.
func TestR1GrantWaitsForRebuild(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	allowNutritionRollout(t, st, user)
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-05", 16, "2026-11-15")
	held, err := root.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(ctx)
	if _, err := held.Exec(ctx, `SELECT 1 FROM nutrition.n2r_profiles WHERE user_id=$1 FOR UPDATE`, user); err != nil {
		t.Fatal(err)
	}
	done := r1StartRecompute(st, user, utc("2026-11-21T12:00:00Z"), policy) // stops at the profile row, after the consent gate
	r1WaitForLockWaiters(t, root, 1)
	granted := make(chan error, 1)
	go func() { granted <- st.GrantConsent(ctx, user, "2026-12-01", nil) }()
	r1WaitForLockWaiters(t, root, 2) // the grant waits for the rebuild
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.err != nil || r.nights != 10 || !r.eligible {
		t.Fatalf("rebuild: %+v", r)
	}
	if err := <-granted; err != nil {
		t.Fatal(err)
	}
}

// A night of a rebuild that finds the consent gone is an error that rolls the account back, not a skipped night.
func TestR1RebuildNightWithoutConsentFails(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 9, "2026-11-20")
	if err := st.GrantConsent(ctx, user, "2026-12-01", nil); err != nil { // the newer policy is now the current grant
		t.Fatal(err)
	}
	err := st.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := refreshN2RNightTx(ctx, tx, dueNight{UserID: user, Date: "2026-11-20"}, utc("2026-11-21T12:00:00Z"), policy, true)
		return err
	})
	if err == nil {
		t.Fatal("a rebuild night without consent returned no error: the rebuild would commit a partial replay and report success")
	}
}

// ---- F5: a skipped midnight --------------------------------------------------------------------------------

func santiago(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// America/Santiago skips 2026-09-06 00:00: the date keys around it must still be the calendar's.
func TestR1SkippedMidnightKeepsDateKeys(t *testing.T) {
	loc := santiago(t)
	prior := r1Meal(utc("2026-09-05T16:00:00Z"), "2026-09-05", f64(80))
	h := r1History(loc, "23:00", prior, r1Meal(utc("2026-09-06T16:00:00Z"), "2026-09-06", f64(80)))
	h.Omega = map[string]float64{"2026-09-05": 120}
	in := h.input("2026-09-06", true)
	if len(in.PriorMeals) != 1 || in.PriorMeals[0].ID != prior.ID {
		t.Errorf("prior meals %d, want the 5 September meal", len(in.PriorMeals))
	}
	if len(in.Omega) != 1 || in.Omega[0].Age != 1 {
		t.Errorf("omega history %+v, want one entry at age 1 (5 September)", in.Omega)
	}
	if want := utc("2026-09-07T02:00:00Z"); in.Bedtime == nil || !in.Bedtime.Equal(want) { // 23:00 -03 on the 6th
		t.Errorf("expected bedtime %v, want %v", in.Bedtime, want)
	}
}

func r1SantiagoNight(t *testing.T, mealZone string) {
	st, root, user, policy := r1Account(t, "America/Santiago", "23:00")
	ctx := context.Background()
	// Eight calm days, 5 September raised: the 6th's baseline is the seven days before it, its own value 50.
	seedN2RRecoveryDays(t, root, user, "2026-08-28", 10, "2026-09-05")
	meal, _, err := st.CreateNutritionMeal(ctx, user, diaryGrant(t, st, user), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: utc("2026-09-06T00:00:00Z"), Timezone: mealZone, MealType: "snack", InputMethod: "manual_search",
		Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 100, Unit: "g"}},
	}) // 20:00 on the 5th in Santiago, three hours before the expected bedtime
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET nutrients=$2::jsonb WHERE meal_id=$1`, meal.ID, n2rCoffee100); err != nil {
		t.Fatal(err)
	}
	r1Refresh(t, st, user, "2026-09-06", utc("2026-09-07T12:00:00Z"), policy)
	bed, exposure, _, delta := r1Stored(t, root, user, "2026-09-06")
	var tuned string
	if err := root.QueryRow(ctx, `SELECT coalesce(last_calibrated_day::text,'') FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&tuned); err != nil {
		t.Fatal(err)
	}
	wantBed, wantDelta := 100*math.Exp2(-3.0/5), 50-355.0/7
	if !near(bed, wantBed) || !near(exposure, wantBed) || !near(delta, wantDelta) || tuned != "2026-09-06" {
		t.Fatalf("night of 6 September: bed %v, exposure %v, rhr delta %v, tuned through %q. Want %g mg, %g and 2026-09-06 (the 5th's intake and the 6th's heart rate)",
			bed, exposure, delta, tuned, wantBed, wantDelta)
	}
}

func TestR1SkippedMidnightPersistsTheRightPair(t *testing.T) { r1SantiagoNight(t, "America/Santiago") }

// The same night with the coffee logged in another zone (its local date is the 6th there): the bedtime window is
// instants, so it still counts for the night it was drunk before.
func TestR1SkippedMidnightMealLoggedInAnotherZone(t *testing.T) { r1SantiagoNight(t, "Europe/Berlin") }
