package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/wearables"
)

func coachingNumber(v float64) *float64 { return &v }

func TestCoachingReplayAndEvaluationWithAPIRole(t *testing.T) {
	st, root, athlete, other := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-10-26"
	now := time.Date(2026, 11, 24, 19, 30, 0, 0, time.UTC)
	start := now.AddDate(0, 0, -15)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := root.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.GrantConsent(ctx, athlete, policy, nil))
	exec("UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1", athlete)
	_, err := st.PutN2RProfile(ctx, athlete, model.N2RProfile{Sex: "female", BodyMassKG: 70, ExpectedBedtime: "23:00"})
	check(err)
	race := now.AddDate(0, 0, 2).Format(time.DateOnly)
	goal := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: 172, BodyFatPct: coachingNumber(20), RaceDate: &race,
		FTP: coachingNumber(245), HRMax: coachingNumber(190), HRRest: coachingNumber(52)}
	if _, err := st.PutCoachingGoal(ctx, other, goal, start); !errors.Is(err, nutrition.ErrInvalid) {
		t.Fatalf("account without adult birth year: %v", err)
	}
	original := goal
	original.Goal = periodization.FatLoss
	original.RaceDate = nil
	_, err = st.PutCoachingGoal(ctx, athlete, original, start)
	check(err)
	_, err = st.PutCoachingGoal(ctx, athlete, goal, start.AddDate(0, 0, 1))
	check(err)
	got, err := st.CoachingGoal(ctx, athlete)
	if err != nil || got == nil || got.Goal != goal.Goal {
		t.Fatalf("persisted goal: %+v %v", got, err)
	}
	if got, err := st.CoachingGoal(ctx, other); err != nil || got != nil {
		t.Fatalf("isolated goal: %+v %v", got, err)
	}

	exec("INSERT INTO nutrition.wearable_links(provider,provider_user,user_id) VALUES('suunto','coaching-fixture',$1)", athlete)
	exerciseStart := now.Add(-2 * time.Hour)
	workout := wearables.Workout{ExternalID: "exercise", Provider: wearables.SuuntoFIT, Sport: "cycling", Start: exerciseStart,
		End: now.Add(-20 * time.Minute), WorkKJ: 710, AvgHR: 158, FTP: 245, NormalizedPower: 210,
		HasRR: true, SuuntoPlus: map[string]float64{"running_power": 190}}
	delivery := wearables.Delivery{User: "coaching-fixture", RemoteID: "exercise",
		Workouts: []wearables.Workout{workout, {}},
		Nights: []wearables.Overnight{{}, {WakeAt: now.Add(-12 * time.Hour), RMSSD: coachingNumber(34), RHR: coachingNumber(56),
			Deep: coachingNumber(75), REM: coachingNumber(90)}},
		Weights:  []wearables.WeighIn{{At: now.Add(-10 * time.Hour), Mass: 70.4}, {At: now, Mass: 1}},
		Activity: []wearables.ActivitySample{{At: now.Add(-time.Hour), Kcal: 14}, {At: now.Add(time.Hour), Kcal: 30}}}
	check(st.EnqueueWearable(ctx, "suunto", policy, []wearables.Delivery{delivery, delivery}))
	exec("UPDATE nutrition.wearable_inbox SET due_at=$1", now.Add(-time.Minute))
	if job, err := st.ClaimWearable(ctx, now, policy, nil); err != nil || job != nil {
		t.Fatalf("claimed job without enabled providers: %+v %v", job, err)
	}
	providers := []string{"suunto"}
	job, err := st.ClaimWearable(ctx, now, policy, providers)
	if err != nil || job == nil || job.User != athlete || job.Delivery.RemoteID != delivery.RemoteID {
		t.Fatalf("claimed wearable: %+v %v", job, err)
	}
	if other, err := st.ClaimWearable(ctx, now, policy, providers); err != nil || other != nil {
		t.Fatalf("duplicate job: %+v %v", other, err)
	}
	check(st.FinishWearable(ctx, *job, now, false))
	if early, err := st.ClaimWearable(ctx, now, policy, providers); err != nil || early != nil {
		t.Fatalf("retry was due immediately: %+v %v", early, err)
	}
	retryAt := now.Add(16 * time.Minute)
	job, err = st.ClaimWearable(ctx, retryAt, policy, providers)
	if err != nil || job == nil || job.Attempt != 2 {
		t.Fatalf("retry: %+v %v", job, err)
	}
	check(st.ApplyWearable(ctx, *job, job.Delivery, policy, retryAt))
	check(st.FinishWearable(ctx, *job, retryAt, true))
	check(st.PurgeWearableInbox(ctx, retryAt))
	if n := countRows(t, root, "SELECT count(*) FROM nutrition.canonical_workouts WHERE user_id=$1 AND rr_intervals_available", athlete); n != 1 {
		t.Fatalf("canonical workouts: %d", n)
	}
	if n := countRows(t, root, "SELECT count(*) FROM nutrition.wearable_activity WHERE user_id=$1", athlete); n != 1 {
		t.Fatalf("validated activity: %d", n)
	}

	for day := 0; day <= 15; day++ {
		at := start.AddDate(0, 0, day)
		exec(`INSERT INTO nutrition.wearable_weights(user_id,provider,at_time,mass_kg) VALUES($1,'suunto',$2,$3)`, athlete, at.Add(-5*time.Hour), 70+float64(day)*.02)
		meal, _, err := st.CreateNutritionMeal(ctx, athlete, model.NutritionMealInput{
			ClientRequestID: uuid.New(), ConsumedAt: at.Add(-6 * time.Hour), Timezone: "UTC", MealType: "lunch", InputMethod: "manual_search",
			Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 200, Unit: "g"}},
		})
		check(err)
		exec(`UPDATE nutrition.meal_items SET nutrients='{"energy_kcal":{"amount":2500},"carbohydrates":{"amount":300},"protein":{"amount":130},"fat":{"amount":85}}'
			WHERE meal_id=$1`, meal.ID)
		feedback := model.CoachingFeedback{IntakeComplete: true, TrackedCycles: 2, CycleWaterKG: coachingNumber(.2)}
		if day == 15 {
			feedback.PreMass, feedback.PostMass = coachingNumber(71), coachingNumber(70)
			feedback.WorkoutMinutes, feedback.SweatPatch = coachingNumber(100), coachingNumber(850)
			feedback.RPE, feedback.GIDistress, feedback.IntraCarbs = coachingNumber(7), coachingNumber(2), coachingNumber(50)
			feedback.MeasuredRMR = coachingNumber(1500)
		}
		_, err = st.PutCoachingFeedback(ctx, athlete, at.Format(time.DateOnly), feedback, now)
		check(err)
	}
	if _, err := st.PutCoachingFeedback(ctx, other, now.Format(time.DateOnly), model.CoachingFeedback{}, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("feedback without enrollment: %v", err)
	}
	if _, err := st.PutCoachingFeedback(ctx, athlete, "invalid", model.CoachingFeedback{}, now); !errors.Is(err, nutrition.ErrInvalid) {
		t.Fatalf("invalid feedback date: %v", err)
	}
	briefing, err := st.CoachingBriefing(ctx, athlete, now)
	if err != nil || briefing.Plan == nil || briefing.Plan.Fuel == nil || briefing.Plan.NetExercise <= 0 ||
		briefing.N2R == nil || briefing.N2R.Budget.EnergyTarget != briefing.Plan.EnergyKcal || briefing.Yesterday == nil {
		t.Fatalf("briefing: %+v %v", briefing, err)
	}
	if !slices.ContainsFunc(briefing.Cards, func(c model.N2RGuidanceCard) bool { return c.Code == "EVENING_FUEL" }) {
		t.Fatalf("evening guidance: %+v", briefing.Cards)
	}
	enabled := func(id uuid.UUID) bool { return id == athlete }
	check(st.RefreshCoaching(ctx, now, policy, enabled))
	tomorrow := now.AddDate(0, 0, 1)
	_, err = st.PutCoachingFeedback(ctx, athlete, tomorrow.Format(time.DateOnly), model.CoachingFeedback{
		Session: &model.PlannedSession{Start: tomorrow.Add(2 * time.Hour), Sport: "cycling", Minutes: 100, Class: periodization.Moderate},
	}, now)
	check(err)
	check(st.RefreshCoaching(ctx, tomorrow, policy, enabled))
	gotBriefing, err := st.CoachingBriefing(ctx, athlete, tomorrow)
	if err != nil || !slices.ContainsFunc(gotBriefing.Cards, func(c model.N2RGuidanceCard) bool { return c.Code == "PLANNED_SESSION_FUEL" }) {
		t.Fatalf("planned fueling guidance: %+v %v", gotBriefing.Cards, err)
	}
	if n := countRows(t, root, `SELECT count(*) FROM nutrition.model_evaluation_logs
		WHERE user_id=$1 AND workout_source='SUUNTO_FIT' AND adherence?'gi_distress' AND sws_min IS NULL`, athlete); n != 1 {
		t.Fatalf("evaluation with adherence and unknown next-morning stages: %d", n)
	}
	if cohorts, err := st.CoachingCohorts(ctx, start.Format(time.DateOnly)); err != nil || len(cohorts) != 0 {
		t.Fatalf("cohort privacy threshold: %+v %v", cohorts, err)
	}
	check(st.DeleteCoachingGoal(ctx, athlete))
	if n := countRows(t, root, "SELECT count(*) FROM nutrition.model_evaluation_logs WHERE user_id=$1", athlete); n != 0 {
		t.Fatalf("opt-out evaluation rows: %d", n)
	}
}

func TestLatestFrozenTDEEFillsForecastGapC26(t *testing.T) {
	day := utc("2026-11-20T00:00:00Z")
	frozen := map[string]frozenCoachDay{
		"2026-11-16": {tdee: 2700},
		"2026-11-18": {tdee: 2600},
		"2026-11-20": {tdee: 2800},
	}
	if got := latestFrozenTDEE(frozen, day, coachingHistoryDays); got != 2600 {
		t.Errorf("latest frozen TDEE = %g, want 2600", got)
	}
	frozen["2026-11-19"] = frozenCoachDay{}
	if got := latestFrozenTDEE(frozen, day, 2); got != 2600 {
		t.Errorf("zero-valued row hid the previous TDEE: %g", got)
	}
	if got := latestFrozenTDEE(frozen, day, 1); got != 0 {
		t.Errorf("TDEE outside lookback: %g", got)
	}
}

func TestCoachingREC1DoesNotTuneCaffeineOrAlcohol(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	day := utc("2026-11-20T00:00:00Z")
	seedCoachingN2R(t, st, root, user, day.AddDate(0, 0, -22))
	if _, err := root.Exec(ctx, `UPDATE nutrition.user_goal_profiles SET caffeine_half_h=5,alcohol_sensitivity=1 WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.model_evaluation_logs
		(user_id,day,goal,model_version,workout_source,sport,intake_confidence,cycling_power_kcal,
		 caffeine_exposure,hrv_delta,confounder_attributed,adherence)
		SELECT $1,$2::date-i,'FAT_LOSS_RECOMP','1.0.0','none','none',0,0,
		 75*(i%2),-.2*(i%2),false,'{}'::jsonb FROM generate_series(0,20) i`, user, day.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		p, err := readCoachingProfile(ctx, tx, user, true)
		if err != nil {
			return err
		}
		return tuneCoaching(ctx, tx, user, day.Format(time.DateOnly), day, *p, model.CoachingFeedback{})
	}); err != nil {
		t.Fatal(err)
	}
	var caffeine, alcohol float64
	var calibrated bool
	if err := root.QueryRow(ctx, `SELECT caffeine_half_h,alcohol_sensitivity,last_calibrated=$2::date
		FROM nutrition.user_goal_profiles WHERE user_id=$1`, user, day.Format(time.DateOnly)).Scan(&caffeine, &alcohol, &calibrated); err != nil {
		t.Fatal(err)
	}
	if caffeine != 5 || alcohol != 1 || !calibrated {
		t.Fatalf("evaluation changed a retired setting or did not run: %g, %g, %v", caffeine, alcohol, calibrated)
	}
}

func TestCoachingBaseSurvivesMissingFrozenForecast(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	now := utc("2026-11-20T21:00:00Z")
	day := now.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
		(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
		VALUES($1,$2::date-2,'FAT_LOSS_RECOMP','1.0.0','none','none',2600,2600,.239,7700,'{}',$3)`,
		user, day, now.AddDate(0, 0, -2)); err != nil {
		t.Fatal(err)
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		h, err := readN2RHistoryWith(ctx, tx, user, *p, day, day, now, false)
		if err != nil {
			return err
		}
		if base := h.Coaching.plans[day].Adaptive.Base; base != 2600 {
			t.Fatalf("base after a missing forecast: %g, want 2600", base)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
