package store

// Tests of the Codex round-1 fixes (D375) that need what the fixes add: the calibration_version column (0096),
// civilDay and addCivilDays. n2r_r1_test.go holds the reproductions that compile against 7c477e2.

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
	"github.com/timkrebs/ryft/internal/periodization"
)

func TestCivilDayStepsAcrossASkippedMidnight(t *testing.T) {
	for _, tc := range []struct {
		date string
		n    int
		want string
	}{
		{"2026-09-06", -1, "2026-09-05"},
		{"2026-09-07", -1, "2026-09-06"},
		{"2026-09-07", -2, "2026-09-05"},
		{"2026-09-05", 1, "2026-09-06"},
		{"2026-03-01", -1, "2026-02-28"},
		{"2026-01-01", -13, "2025-12-19"},
	} {
		if got := addCivilDays(tc.date, tc.n); got != tc.want {
			t.Errorf("addCivilDays(%s, %d) = %s, want %s", tc.date, tc.n, got, tc.want)
		}
	}
}

// Consecutive Santiago nights across the skipped midnight each see the day before them (the stored path's instants
// stay legacy, the keys do not drift).
func TestSkippedMidnightNeighbourKeys(t *testing.T) {
	loc := santiago(t)
	m5 := r1Meal(utc("2026-09-05T16:00:00Z"), "2026-09-05", nil)
	m6 := r1Meal(utc("2026-09-06T16:00:00Z"), "2026-09-06", nil)
	h := r1History(loc, "", m5, m6)
	for date, want := range map[string]model.NutritionMeal{"2026-09-06": m5, "2026-09-07": m6} {
		in := h.input(date, true)
		if len(in.PriorMeals) != 1 || in.PriorMeals[0].ID != want.ID {
			t.Errorf("%s: prior meals %v, want the meal of the day before", date, in.PriorMeals)
		}
	}
}

// The stored refresh path (served=false) plans the last intake day too where the zone skips midnight: its instant is
// the day before, but loadCoaching walks the date keys, so the night waking 2026-09-07 holds the plan for the
// intake of 2026-09-06 (D375, F5).
func TestSkippedMidnightStoredNightHasItsCoachingPlan(t *testing.T) {
	st, root, user, _ := r1Account(t, "America/Santiago", "23:00")
	ctx := context.Background()
	if _, err := root.Exec(ctx, "UPDATE users SET birth_year=1990 WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCoachingGoal(ctx, user, nil, model.GoalProfile{Goal: periodization.FatLoss, HeightCM: 172}, utc("2026-08-01T12:00:00Z"), GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		h, err := readN2RHistoryWith(ctx, tx, user, *p, "2026-09-06", "2026-09-06", utc("2026-09-07T12:00:00Z"), false, "")
		if err != nil {
			return err
		}
		for _, key := range []string{"2026-09-05", "2026-09-06"} {
			if _, ok := h.Coaching.plans[key]; !ok {
				t.Errorf("no coaching plan for %s; plans: %d days", key, len(h.Coaching.plans))
			}
		}
		if in := h.input("2026-09-06", true); in.Coaching == nil {
			t.Error("the night waking 2026-09-07 scores without the coaching plan of its intake day")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Every meal belongs to exactly one night's window.
func TestCaffeineWindowsPartitionMeals(t *testing.T) {
	var meals []model.NutritionMeal
	for at := utc("2026-11-18T12:00:00Z"); at.Before(utc("2026-11-22T12:00:00Z")); at = at.Add(20 * time.Minute) {
		meals = append(meals, r1Meal(at, at.Format(time.DateOnly), f64(10)))
	}
	h := r1History(time.UTC, "01:30", meals...)
	dates := []string{"2026-11-18", "2026-11-19", "2026-11-20", "2026-11-21"}
	owners := map[string][]string{}
	for _, date := range dates {
		for _, m := range h.input(date, true).BedtimeMeals() {
			owners[m.ID.String()] = append(owners[m.ID.String()], date)
		}
	}
	// Meals from the first bedtime (19 November 01:30, the night of the 18th) to the last (22 November 01:30).
	count := 0
	for _, m := range meals {
		if !m.ConsumedAt.After(utc("2026-11-19T01:30:00Z")) || m.ConsumedAt.After(utc("2026-11-22T01:30:00Z")) {
			continue
		}
		count++
		if n := len(owners[m.ID.String()]); n != 1 {
			t.Errorf("meal at %s is in %d windows %v, want 1", m.ConsumedAt.Format(time.RFC3339), n, owners[m.ID.String()])
		}
	}
	if count == 0 {
		t.Fatal("no meal in range")
	}
}

// A measured bedtime of the night before closes that night's window, not the expected one.
func TestCaffeineWindowUsesMeasuredPreviousBedtime(t *testing.T) {
	coffee := r1Meal(utc("2026-11-20T01:00:00Z"), "2026-11-20", f64(100))
	h := r1History(time.UTC, "23:00", coffee)
	late := utc("2026-11-20T02:00:00Z")
	h.Bedtimes = map[string]*time.Time{"2026-11-19": &late}
	h.BedSource = map[string]string{"2026-11-19": model.N2RBedtimeWearable}
	if len(h.input("2026-11-19", true).BedtimeMeals()) != 1 {
		t.Error("the night that went to bed at 02:00 should hold the 01:00 coffee")
	}
	if len(h.input("2026-11-20", true).BedtimeMeals()) != 0 {
		t.Error("the next night must not hold it again")
	}
}

// Without a previous bedtime (none measured, none expected) the window opens at the start of the intake date, and
// the window is never nil, so an empty window does not fall back to the calendar day's meals.
func TestCaffeineWindowWithoutPreviousBedtime(t *testing.T) {
	yesterday := r1Meal(utc("2026-11-19T23:30:00Z"), "2026-11-19", f64(100))
	coffee := r1Meal(utc("2026-11-20T00:30:00Z"), "2026-11-20", f64(100))
	late := r1Meal(utc("2026-11-21T03:00:00Z"), "2026-11-20", f64(100)) // after the bedtime
	h := r1History(time.UTC, "", yesterday, coffee, late)
	bed := utc("2026-11-21T01:30:00Z")
	h.Bedtimes = map[string]*time.Time{"2026-11-20": &bed}
	h.BedSource = map[string]string{"2026-11-20": model.N2RBedtimeWearable}
	got := h.input("2026-11-20", true).BedtimeMeals()
	if len(got) != 1 || got[0].ID != coffee.ID {
		t.Fatalf("window %v, want only the 00:30 coffee", got)
	}
	// An empty window is empty, not "all of the day's meals".
	h.Meals = map[string][]model.NutritionMeal{"2026-11-20": {late}}
	if in := h.input("2026-11-20", true); in.CaffeineMeals == nil || len(in.BedtimeMeals()) != 0 {
		t.Fatalf("empty window %v", in.CaffeineMeals)
	}
}

// A meal logged in a far zone under the next local date still counts for the night it was drunk before.
func TestCaffeineWindowIgnoresLoggedDate(t *testing.T) {
	coffee := r1Meal(utc("2026-11-20T20:00:00Z"), "2026-11-21", f64(100)) // logged under the 21st elsewhere
	h := r1History(time.UTC, "23:00", coffee)
	if got := h.input("2026-11-20", true).BedtimeMeals(); len(got) != 1 {
		t.Errorf("night of the 20th: window %v, want the coffee", got)
	}
	if got := h.input("2026-11-21", true).BedtimeMeals(); len(got) != 0 {
		t.Errorf("night of the 21st: window %v, want none (20:00 on the 20th is before the 20th's 23:00 bedtime)", got)
	}
}

// ---- F2: the version stamp, in the database -----------------------------------------------------------------

func TestN2RCalibrationIsReadOnlyWhenVerified(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70}); err != nil {
		t.Fatal(err)
	}
	v110, v120 := "1.1.0", "1.2.0"
	for _, tc := range []struct {
		name    string
		version *string
		half    float64
		through string // calibration_verified_through as the stamping write set it
		tuned   string
	}{
		{"stamped by a verified version", &v120, 6.5, "2026-11-19", "2026-11-19"},
		{"learned by the previous version", &v110, 0, "2026-11-19", ""},
		{"unstamped (old code never writes the column)", nil, 0, "", ""},
		{"stamped, then the watermark moved by an old write", &v120, 0, "2026-11-18", ""},
		{"stamped with no verified watermark", &v120, 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=6.5,last_calibrated_day='2026-11-19',
				calibration_version=$2,calibration_verified_through=nullif($3,'')::date WHERE user_id=$1`, user, tc.version, tc.through); err != nil {
				t.Fatal(err)
			}
			var p *n2rProfile
			if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
				p, err = readN2RProfile(ctx, tx, user, false)
				return err
			}); err != nil || p == nil {
				t.Fatalf("read: %v, %v", p, err)
			}
			tuned := ""
			if p.LastCalibratedDay != nil {
				tuned = p.LastCalibratedDay.Format(time.DateOnly)
			}
			if p.Calibrated != tc.half || tuned != tc.tuned {
				t.Fatalf("calibration %g through %q, want %g through %q", p.Calibrated, tuned, tc.half, tc.tuned)
			}
		})
	}
}

// A verified calibration carries on in live refresh, and what the tick tunes is stamped with the current version.
func TestN2RLiveRefreshKeepsAndStampsVerifiedCalibration(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 9, "2026-11-20")
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-19T08:00:00Z"), n2rCoffee100)
	if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=6,last_calibrated_day='2026-11-19',
		calibration_version=$2,calibration_verified_through='2026-11-19' WHERE user_id=$1`, user, score.N2RVersion); err != nil {
		t.Fatal(err)
	}
	r1Refresh(t, st, user, "2026-11-20", utc("2026-11-21T12:00:00Z"), policy)
	var half *float64
	var tuned, stamp, through string
	if err := root.QueryRow(ctx, `SELECT calibrated_half_life_h,last_calibrated_day::text,coalesce(calibration_version,''),
		coalesce(calibration_verified_through::text,'') FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&half, &tuned, &stamp, &through); err != nil {
		t.Fatal(err)
	}
	if _, _, night, _ := r1Stored(t, root, user, "2026-11-20"); !near(night, 6) || !near(half, 6) || tuned != "2026-11-20" ||
		stamp != score.N2RVersion || through != tuned {
		t.Fatalf("night half-life %v, stored %v through %q stamped %q verified through %q. Want 6 kept, the watermark moved, the stamp %s and the verified watermark equal to it",
			night, half, tuned, stamp, through, score.N2RVersion)
	}
}

// An old pod running during the rollout tunes a row a new pod already stamped: it moves the watermark and the
// half-life and leaves the stamp and calibration_verified_through, so the pair no longer matches and the live refresh
// starts from the prior, then tunes and stamps the pair again.
func TestN2RLiveRefreshIgnoresCalibrationAnOldPodWrote(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-13", 9, "2026-11-20")
	n2rMealWithNutrients(t, st, root, user, utc("2026-11-19T08:00:00Z"), n2rCoffee100)
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,rhr_delta,change,alcohol_g_kg,caffeine_calibration_mg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		SELECT $1,'2026-11-14'::date+i,0,'stable',0,20,0,5,'{"version":"1.2.0"}'::jsonb FROM generate_series(0,4) i`, user); err != nil {
		t.Fatal(err)
	}
	// A new pod stamped the row through the 18th; an old pod then tuned through the 19th (it never touches the new columns).
	if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=6,last_calibrated_day='2026-11-18',
		calibration_version=$2,calibration_verified_through='2026-11-18' WHERE user_id=$1`, user, score.N2RVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=7.5,last_calibrated_day='2026-11-19' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	r1Refresh(t, st, user, "2026-11-20", utc("2026-11-21T12:00:00Z"), policy)
	_, _, half, _ := r1Stored(t, root, user, "2026-11-20")
	var calibrated *float64
	var tuned, through string
	if err := root.QueryRow(ctx, `SELECT calibrated_half_life_h,coalesce(last_calibrated_day::text,''),coalesce(calibration_verified_through::text,'')
		FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&calibrated, &tuned, &through); err != nil {
		t.Fatal(err)
	}
	if !near(half, 5) || calibrated != nil || tuned != "2026-11-20" || through != tuned {
		t.Fatalf("night half-life %v, stored calibration %v through %q verified through %q. Want the prior 5, no calibration and the watermark tuned again",
			half, calibrated, tuned, through)
	}
}

// The tick stamps legacy state it re-tunes; a rebuild clears calibration, watermark and stamp together.
func TestN2RRecomputeClearsCalibrationStamp(t *testing.T) {
	st, root, user, policy := r1Account(t, "UTC", "23:00")
	allowNutritionRollout(t, st, user)
	ctx := context.Background()
	seedN2RRecoveryDays(t, root, user, "2026-11-05", 16, "2026-11-15")
	if _, err := root.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=6,last_calibrated_day='2026-11-20',
		calibration_version=$2,calibration_verified_through='2026-11-20' WHERE user_id=$1`, user, score.N2RVersion); err != nil {
		t.Fatal(err)
	}
	if n, _, _, err := st.RecomputeN2RNights(ctx, user, 10, utc("2026-11-21T12:00:00Z"), policy); err != nil || n != 10 {
		t.Fatalf("recompute: %d, %v", n, err)
	}
	var half *float64
	var tuned, stamp, through *string
	if err := root.QueryRow(ctx, `SELECT calibrated_half_life_h,last_calibrated_day::text,calibration_version,calibration_verified_through::text
		FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&half, &tuned, &stamp, &through); err != nil {
		t.Fatal(err)
	}
	if half != nil || tuned != nil || stamp != nil || through != nil { // no exposure in the window: nothing was learned again
		t.Fatalf("after the rebuild: %v, %v, %v, %v. Want all four cleared", half, tuned, stamp, through)
	}
}
