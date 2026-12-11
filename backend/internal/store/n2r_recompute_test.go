package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
	"github.com/timkrebs/ryft/internal/periodization"
)

func allowNutritionRollout(t *testing.T, st *Store, users ...uuid.UUID) {
	t.Helper()
	if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: users}); err != nil {
		t.Fatal(err)
	}
}

func TestN2RRecomputeRewritesPastNight(t *testing.T) {
	st, root, user, unenrolled := nutritionTestStore(t)
	allowNutritionRollout(t, st, user, unenrolled)
	ctx := context.Background()
	const policy = "2026-11-26"
	now := utc("2026-11-20T23:30:00Z") // 21 November in Berlin.
	if _, err := root.Exec(ctx, "UPDATE users SET tz='Europe/Berlin' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO daily_scores(user_id,day,rhr) VALUES
		($1,'2026-11-16',51),($1,'2026-11-18',52),($1,'2026-11-21',53),($1,'2026-11-22',54)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,change,alcohol_g_kg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		VALUES($1,'2026-11-18','unavailable',0,0,6.125,'{"version":"1.0.0"}')`, user); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		user     uuid.UUID
		enrolled bool
	}{{user, true}, {unenrolled, false}} {
		if n, enrolled, eligible, err := st.RecomputeN2RNights(ctx, c.user, 4, now, policy); err != nil || n != 0 || eligible || enrolled != c.enrolled {
			t.Fatalf("account without profile or consent: %d, enrolled %v, eligible %v, %v", n, enrolled, eligible, err)
		}
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if n, enrolled, eligible, err := st.RecomputeN2RNights(ctx, user, 4, now, policy); err != nil || n != 2 || !enrolled || !eligible {
			t.Fatalf("recompute: %d nights, enrolled %v, eligible %v, %v", n, enrolled, eligible, err)
		}
	}
	// Both nights are rewritten at the current N2R version from the rebuilt calibration. The saved 1.0.0 night has no recorded
	// provenance, so its 6.125 h (which could be a retired coaching value) is not kept, whatever the account is
	// now: both nights take the default.
	var total, current int
	if err := root.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE n2r_score_breakdown->>'version'=$2
		AND effective_caffeine_half_life_h=5)
		FROM nutrition.daily_biometric_baselines WHERE user_id=$1`,
		user, score.N2RVersion).Scan(&total, &current); err != nil || total != 2 || current != 2 {
		t.Fatalf("expected two current-model nights in the local date range: %d/%d, %v", current, total, err)
	}
}

func seedCoachingN2R(t *testing.T, st *Store, root *pgxpool.Pool, user uuid.UUID, enrolled time.Time) {
	t.Helper()
	ctx := context.Background()
	if _, err := root.Exec(ctx, "UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, Sex: "female", ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCoachingGoal(ctx, user, nil, model.GoalProfile{Goal: periodization.FatLoss, HeightCM: 172}, enrolled, GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}
}

func TestCoachingN2RCalibrationExcludesMissingExposure(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-11-26"
	wake := utc("2026-11-20T00:00:00Z")
	seedCoachingN2R(t, st, root, user, wake.AddDate(0, 0, -21))
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	// Twelve correlated pairs plus a row with an outcome and missing caffeine exposure.
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines
		(user_id,wake_date,rhr_delta,change,alcohol_g_kg,caffeine_calibration_mg,late_meal_penalty,effective_caffeine_half_life_h,n2r_score_breakdown)
		SELECT $1,$2::date-14+i,i*.5,'stable',0,CASE WHEN i<12 THEN i*5 END,0,5,jsonb_build_object('version',$3::text)
		FROM generate_series(0,12) i`, user, wake.Format(time.DateOnly), score.N2RVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO daily_scores(user_id,day,rhr)
		SELECT $1,$2::date+i,CASE WHEN i=0 THEN 55 WHEN i=1 THEN 56 ELSE 50 END
		FROM generate_series(-7,1) i`, user, wake.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		intake := wake.AddDate(0, 0, i-1)
		meal, _, err := st.CreateNutritionMeal(ctx, user, diaryGrant(t, st, user), model.NutritionMealInput{
			ClientRequestID: uuid.New(), ConsumedAt: intake.Add(18 * time.Hour), Timezone: "UTC", MealType: "dinner", InputMethod: "manual_search",
			Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 200, Unit: "g"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET nutrients='{"caffeine":{"amount":100,"unit":"mg"}}'
			WHERE meal_id=$1`, meal.ID); err != nil {
			t.Fatal(err)
		}
	}
	now := wake.Add(36 * time.Hour)
	for i, want := range []float64{0, 5.5, 5.5} {
		date := wake.AddDate(0, 0, min(i, 1)).Format(time.DateOnly)
		if written, err := st.refreshN2RNight(ctx, dueNight{UserID: user, Date: date}, now, policy); err != nil || !written {
			t.Fatalf("refresh: %v, %v", written, err)
		}
		var half, exposure float64
		var calibrated string
		if err := root.QueryRow(ctx, `SELECT coalesce(p.calibrated_half_life_h,0),coalesce(p.last_calibrated_day::text,''),b.caffeine_calibration_mg
			FROM nutrition.n2r_profiles p JOIN nutrition.daily_biometric_baselines b USING(user_id)
			WHERE p.user_id=$1 AND b.wake_date=$2::date`, user, date).Scan(&half, &calibrated, &exposure); err != nil {
			t.Fatal(err)
		}
		if half != want || calibrated != date || exposure != 50 {
			t.Fatalf("night %d: calibration %g on %q, fixed exposure %g. Want %g on %s and 50mg", i, half, calibrated, exposure, want, date)
		}
	}
}
