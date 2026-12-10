package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/wearables"
)

func coachingNumber(v float64) *float64 { return &v }

func TestCoachingGoalProfileVersions(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	if _, err := root.Exec(ctx, `UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	now := utc("2026-12-07T12:00:00Z")
	profile := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: 178, Version: "ignored"}
	created, err := st.PutCoachingGoal(ctx, user, nil, profile, now, GoalProfilePrecondition{CreateOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uuid.Parse(created.Version); err != nil {
		t.Fatalf("create version: %q", created.Version)
	}

	got, err := st.PutCoachingGoal(ctx, user, nil, profile, now, GoalProfilePrecondition{CreateOnly: true})
	if !errors.Is(err, ErrGoalProfileChanged) || got == nil || got.Version != created.Version {
		t.Fatalf("create over existing profile: %+v, %v", got, err)
	}
	match := GoalProfilePrecondition{Versions: []string{created.Version}}
	updated, err := st.PutCoachingGoal(ctx, user, nil, profile, now, match)
	if err != nil || updated.Version == created.Version || updated.Version == "" {
		t.Fatalf("identical replace: %+v, %v", updated, err)
	}
	got, err = st.PutCoachingGoal(ctx, user, nil, profile, now, match)
	if !errors.Is(err, ErrGoalProfileChanged) || got == nil || got.Version != updated.Version {
		t.Fatalf("stale replace: %+v, %v", got, err)
	}
	got, err = st.DeleteCoachingGoal(ctx, user, match)
	if !errors.Is(err, ErrGoalProfileChanged) || got == nil || got.Version != updated.Version {
		t.Fatalf("stale delete: %+v, %v", got, err)
	}
	var versionInSettings bool
	if err := root.QueryRow(ctx, `SELECT settings ? 'version' FROM nutrition.user_goal_profiles WHERE user_id=$1`, user).Scan(&versionInSettings); err != nil || versionInSettings {
		t.Fatalf("version in settings: %v, %v", versionInSettings, err)
	}

	removed := GoalProfilePrecondition{Versions: []string{updated.Version}}
	if _, err := st.DeleteCoachingGoal(ctx, user, removed); err != nil {
		t.Fatal(err)
	}
	if got, err := st.PutCoachingGoal(ctx, user, nil, profile, now, removed); !errors.Is(err, ErrGoalProfileChanged) || got != nil {
		t.Fatalf("replace after removal: %+v, %v", got, err)
	}
	recreated, err := st.PutCoachingGoal(ctx, user, nil, profile, now, GoalProfilePrecondition{})
	if err != nil || recreated.Version == "" || recreated.Version == updated.Version || recreated.Version == created.Version {
		t.Fatalf("unconditional recreate: %+v, %v", recreated, err)
	}
	if got, err := st.PutCoachingGoal(ctx, user, nil, profile, now, removed); !errors.Is(err, ErrGoalProfileChanged) || got == nil || got.Version != recreated.Version {
		t.Fatalf("stale replace after recreate: %+v, %v", got, err)
	}
}

func TestCoachingGoalProfileVersionsAcrossLegacyWrites(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	if _, err := root.Exec(ctx, `UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	now := utc("2026-12-07T12:00:00Z")
	date := now.Format(time.DateOnly)
	profile := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: 178}
	created, err := st.PutCoachingGoal(ctx, user, nil, profile, now, GoalProfilePrecondition{})
	if err != nil {
		t.Fatal(err)
	}
	const settings = `{"goal":"CYCLING_RACE","height_cm":178,"gut_trained":false,"recreational":false,"train_low":false}`
	readVersion := func() string {
		t.Helper()
		got, err := st.CoachingGoal(ctx, user)
		if err != nil || got == nil {
			t.Fatalf("read goal profile: %v", err)
		}
		return got.Version
	}
	if n := countRows(t, root, `SELECT count(*) FROM nutrition.user_goal_profiles WHERE user_id=$1 AND settings=$2::jsonb`, user, settings); n != 1 {
		t.Fatal("legacy upsert fixture must use the existing settings")
	}
	previous := created.Version
	for range 2 {
		if err := st.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO nutrition.user_goal_profiles AS c(user_id,settings,goal,active_from)
			VALUES($1,$2::jsonb,$3,$4::date) ON CONFLICT(user_id) DO UPDATE
			SET settings=excluded.settings,goal=excluded.goal,
			switched_on=CASE WHEN c.goal<>excluded.goal THEN excluded.active_from ELSE c.switched_on END`,
				user, settings, profile.Goal, date)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		version := readVersion()
		if version == "" || version == previous {
			t.Error("legacy upsert reused the version")
		}
		previous = version
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		p, err := readCoachingState(ctx, tx, user, true)
		if err != nil {
			return err
		}
		return tuneCoaching(ctx, tx, user, date, now, *p, model.CoachingFeedback{})
	}); err != nil {
		t.Fatal(err)
	}
	if version := readVersion(); version != previous {
		t.Error("calibration rotated the version")
	}

	stale := GoalProfilePrecondition{Versions: []string{created.Version}}
	if got, err := st.DeleteCoachingGoal(ctx, user, stale); !errors.Is(err, ErrGoalProfileChanged) || got == nil || got.Version != previous {
		t.Fatalf("stale DELETE after a legacy write: %v", err)
	}
	if got, err := st.PutCoachingGoal(ctx, user, nil, profile, now, stale); !errors.Is(err, ErrGoalProfileChanged) || got == nil || got.Version != previous {
		t.Fatalf("stale PUT after a legacy write: %v", err)
	}
}

func TestCoachingGoalProfileConcurrentCreate(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if _, err := root.Exec(ctx, `UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	// Let both locked reads see an absent profile, then release the competing inserts together.
	blocker, err := root.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(context.Background()) }()
	if _, err := blocker.Exec(ctx, `LOCK TABLE nutrition.user_goal_profiles IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}

	type result struct {
		profile *model.GoalProfile
		err     error
	}
	results := make(chan result, 2)
	now := utc("2026-12-07T12:00:00Z")
	for _, height := range []float64{178, 179} {
		go func() {
			profile := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: height}
			got, err := st.PutCoachingGoal(ctx, user, nil, profile, now, GoalProfilePrecondition{CreateOnly: true})
			results <- result{got, err}
		}()
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting int
		if err := root.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted AND mode='RowExclusiveLock'
			AND relation='nutrition.user_goal_profiles'::regclass
			AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("both creates did not reach the insert")
		case <-tick.C:
		}
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || winner.profile == nil || winner.profile.Version == "" ||
		!errors.Is(loser.err, ErrGoalProfileChanged) || loser.profile == nil ||
		loser.profile.Version != winner.profile.Version || loser.profile.HeightCM != winner.profile.HeightCM {
		t.Fatalf("concurrent creates: winner %+v (%v), loser %+v (%v)", winner.profile, winner.err, loser.profile, loser.err)
	}
}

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
	_, err := st.PutN2RProfile(ctx, athlete, nil, model.N2RProfile{Sex: "female", BodyMassKG: 70, ExpectedBedtime: "23:00"})
	check(err)
	race := now.AddDate(0, 0, 2).Format(time.DateOnly)
	goal := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: 172, BodyFatPct: coachingNumber(20), RaceDate: &race,
		FTP: coachingNumber(245), HRMax: coachingNumber(190), HRRest: coachingNumber(52)}
	if _, err := st.PutCoachingGoal(ctx, other, nil, goal, start, GoalProfilePrecondition{}); !errors.Is(err, nutrition.ErrInvalid) {
		t.Fatalf("account without adult birth year: %v", err)
	}
	original := goal
	original.Goal = periodization.FatLoss
	original.RaceDate = nil
	_, err = st.PutCoachingGoal(ctx, athlete, nil, original, start, GoalProfilePrecondition{})
	check(err)
	_, err = st.PutCoachingGoal(ctx, athlete, nil, goal, start.AddDate(0, 0, 1), GoalProfilePrecondition{})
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
		_, err = st.PutCoachingFeedback(ctx, athlete, nil, at.Format(time.DateOnly), feedback, now)
		check(err)
	}
	if _, err := st.PutCoachingFeedback(ctx, other, nil, now.Format(time.DateOnly), model.CoachingFeedback{}, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("feedback without enrollment: %v", err)
	}
	if _, err := st.PutCoachingFeedback(ctx, athlete, nil, "invalid", model.CoachingFeedback{}, now); !errors.Is(err, nutrition.ErrInvalid) {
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
	allowCoachingAccounts(t, st, athlete)
	enabled := func(id uuid.UUID) bool { return id == athlete }
	check(st.RefreshCoaching(ctx, now, policy, enabled))
	tomorrow := now.AddDate(0, 0, 1)
	_, err = st.PutCoachingFeedback(ctx, athlete, nil, tomorrow.Format(time.DateOnly), model.CoachingFeedback{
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
	// Keep the athlete eligible so this assertion exercises the ten-account threshold.
	st.PrivacyPolicyVersion = "2026-12-17"
	check(st.GrantConsent(ctx, athlete, st.PrivacyPolicyVersion, nil))
	if cohorts, err := st.CoachingCohorts(ctx, start.Format(time.DateOnly)); err != nil || len(cohorts) != 0 {
		t.Fatalf("cohort privacy threshold: %+v %v", cohorts, err)
	}
	_, err = st.DeleteCoachingGoal(ctx, athlete, GoalProfilePrecondition{})
	check(err)
	if n := countRows(t, root, "SELECT count(*) FROM nutrition.model_evaluation_logs WHERE user_id=$1", athlete); n != 0 {
		t.Fatalf("opt-out evaluation rows: %d", n)
	}
}

func TestLatestFrozenTDEEFillsForecastGapC26(t *testing.T) {
	day := utc("2026-11-20T00:00:00Z")
	frozen := map[string]frozenCoachDay{
		"2026-11-16": {tdee: 2700, version: coachingModelVersion},
		"2026-11-18": {tdee: 2600, version: coachingModelVersion},
		"2026-11-20": {tdee: 2800, version: coachingModelVersion},
	}
	if got := latestFrozenTDEE(frozen, day); got != 2600 {
		t.Errorf("latest frozen TDEE = %g, want 2600", got)
	}
	frozen["2026-11-19"] = frozenCoachDay{version: coachingModelVersion}
	if got := latestFrozenTDEE(frozen, day); got != 2600 {
		t.Errorf("zero-valued row hid the previous TDEE: %g", got)
	}
	if got := latestFrozenTDEE(frozen, utc("2026-11-16T00:00:00Z")); got != 0 {
		t.Errorf("a row on or after the day was used: %g", got)
	}
}

// Review (M3, D346): a forecast older than the 45-day window still seeds the learned expenditure, so a longer gap
// (a consent lapse) does not restart the account from the prior.
func TestLatestFrozenTDEEReachesPastTheWindow(t *testing.T) {
	day := utc("2026-11-20T00:00:00Z")
	gap := day.AddDate(0, 0, -(coachingHistoryDays + 1)).Format(time.DateOnly)
	frozen := map[string]frozenCoachDay{gap: {tdee: 2450, version: coachingModelVersion}, day.Format(time.DateOnly): {tdee: 2800, version: coachingModelVersion}}
	if got := latestFrozenTDEE(frozen, day); got != 2450 {
		t.Errorf("46-day gap: TDEE %g, want 2450", got)
	}
}

func TestCoachingREC1DoesNotTuneCaffeineOrAlcohol(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	day := utc("2026-11-20T00:00:00Z")
	seedCoachingN2R(t, st, root, user, day.AddDate(0, 0, -22))
	before, err := st.CoachingGoal(ctx, user)
	if err != nil || before == nil || before.Version == "" {
		t.Fatalf("profile before calibration: %+v, %v", before, err)
	}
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
		p, err := readCoachingState(ctx, tx, user, true)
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
	after, err := st.CoachingGoal(ctx, user)
	if err != nil || after == nil || after.Version != before.Version {
		t.Fatalf("profile version after calibration: %+v, %v", after, err)
	}
}

// The planned session keeps counting from its start until measured exercise replaces it (H1, D344): the plan that
// dropped out at the start shrank the budget while the fueling card was still active.
func TestPlannedExerciseCountsFromTheStartUntilMeasured(t *testing.T) {
	day := utc("2026-12-02T00:00:00Z")
	session := &model.PlannedSession{Start: utc("2026-12-02T08:00:00Z"), Sport: "cycling", Minutes: 240, Class: periodization.Key}
	rest := *session
	rest.Class = periodization.Rest
	phys := energy.Physiology{MassKG: 60, RMR: 1300, GME: .239, MaxHR: 190, RestHR: 50}
	for _, tc := range []struct {
		name     string
		session  *model.PlannedSession
		measured float64
		asOf     string
		counts   bool
	}{
		{"before the start", session, 0, "2026-12-02T07:00:00Z", true},
		{"during the session", session, 0, "2026-12-02T09:30:00Z", true},
		{"after the end, nothing synced", session, 0, "2026-12-02T13:00:00Z", true},
		{"a measured workout replaces it", session, 45, "2026-12-02T13:00:00Z", false},
		{"the day has closed", session, 0, "2026-12-03T00:00:00Z", false},
		{"no session", nil, 0, "2026-12-02T07:00:00Z", false},
		{"a rest session", &rest, 0, "2026-12-02T07:00:00Z", false},
	} {
		got, ok := plannedExerciseKcal(tc.session, tc.measured, day.AddDate(0, 0, 1), utc(tc.asOf), phys)
		if ok != tc.counts || ok && got <= 0 {
			t.Errorf("%s: counts=%v kcal=%g, want counts=%v", tc.name, ok, got, tc.counts)
		}
	}
}

// Review (M2, D346): a stored strain of 0 is a measurement and a NULL one is not. Coaching must hand N2R the same
// two facts as the ordinary path, or a 150-minute easy activity with a heart rate counts 75 load minutes.
func TestCoachingKeepsMeasuredZeroStrain(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	now := utc("2026-11-20T21:00:00Z")
	day := now.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	measured, unscored := now.Add(-4*time.Hour), now.AddDate(0, 0, -1).Add(-4*time.Hour)
	for _, w := range []struct {
		start  time.Time
		strain *float64
	}{{measured, coachingNumber(0)}, {unscored, nil}} {
		if _, err := root.Exec(ctx, `INSERT INTO workouts(id,user_id,activity,start_at,end_at,avg_hr,energy_kcal,strain)
			VALUES($1,$2,'walking',$3,$4,95,300,$5)`, uuid.New(), user, w.start, w.start.Add(150*time.Minute), w.strain); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		h, err := readN2RHistoryWith(ctx, tx, user, *p, day, day, now, false, "")
		if err != nil {
			return err
		}
		var seen int
		for _, w := range h.Workouts {
			switch {
			case w.Start.Equal(measured):
				seen++
				if w.Strain == nil || *w.Strain != 0 {
					t.Errorf("measured zero strain became %v", w.Strain)
				}
			case w.Start.Equal(unscored):
				seen++
				if w.Strain != nil {
					t.Errorf("an unscored workout got strain %v", *w.Strain)
				}
			}
		}
		if seen != 2 {
			t.Fatalf("workouts in the coaching history: %d of 2", seen)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCoachingBaseSurvivesMissingFrozenForecast(t *testing.T) {
	// A row two days back is a gap inside the window; a row 46 days back (a consent lapse) is one beyond it (M3).
	for _, gap := range []int{2, coachingHistoryDays + 1} {
		t.Run(fmt.Sprintf("%d days", gap), func(t *testing.T) { baseSurvivesForecastGap(t, gap) })
	}
}

func baseSurvivesForecastGap(t *testing.T, gap int) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	now := utc("2026-11-20T21:00:00Z")
	day := now.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
		(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
		VALUES($1,$2::date-$4::int,'FAT_LOSS_RECOMP',$5,'none','none',2600,2600,.239,7700,'{}',$3)`,
		user, day, now.AddDate(0, 0, -gap), gap, coachingModelVersion); err != nil {
		t.Fatal(err)
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		h, err := readN2RHistoryWith(ctx, tx, user, *p, day, day, now, false, "")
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

func TestCoachingProfileSexRequiresNamingConsent(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	const policy = "2026-10-01"
	now := utc("2026-11-20T12:00:00Z")
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	plan := func(sex string) model.CoachingPlan {
		t.Helper()
		if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, Sex: sex}); err != nil {
			t.Fatal(err)
		}
		b, err := st.CoachingBriefing(ctx, user, now)
		if err != nil || b.Plan == nil {
			t.Fatalf("briefing: %v, plan %v", err, b.Plan)
		}
		return *b.Plan
	}
	neutral, male := plan("unspecified"), plan("male")
	if male.EnergyKcal != neutral.EnergyKcal {
		t.Errorf("unnamed policy: male energy target %g, want midpoint target %g", male.EnergyKcal, neutral.EnergyKcal)
	}
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		profile, err := readCoachingState(ctx, tx, user, false)
		if err != nil {
			return err
		}
		calendar := n2rCalendar{loc: p.Location, served: true}
		date := now.Format(time.DateOnly)
		day := calendar.date(date)
		out, err := loadCoaching(ctx, tx, user, *p, date, date, now, profile, false, nil, calendar,
			func(version string) bool { return version == policy }, false)
		if err != nil {
			return err
		}
		state := out.plans[date]
		wantRMR := energy.MifflinStJeor(70, 172, day.Year()-1990, "male")
		if state.Physiology.Sex != "male" || state.Physiology.RMR != wantRMR || state.Plan.EnergyKcal <= neutral.EnergyKcal {
			t.Errorf("named policy: got sex %q, RMR %g and energy %g, want male RMR %g and an energy target above %g",
				state.Physiology.Sex, state.Physiology.RMR, state.Plan.EnergyKcal, wantRMR, neutral.EnergyKcal)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCoachingCohortsWithoutPilotPolicySkipsDatabase(t *testing.T) {
	for _, policy := range []string{"", "2026-12-08"} {
		st := &Store{PrivacyPolicyVersion: policy}
		cohorts, err := st.CoachingCohorts(t.Context(), "2026-12-01")
		if err != nil || len(cohorts) != 0 {
			t.Fatalf("serving %q: want no cohorts, got %d (%v)", policy, len(cohorts), err)
		}
	}
}

func allowCoachingAccounts(t *testing.T, st *Store, users ...uuid.UUID) {
	t.Helper()
	if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: users}); err != nil {
		t.Fatal(err)
	}
}

type coachingCaptureState struct {
	calibration            string
	forecasts, evaluations int
}

const coachingCapturePolicy = "2026-12-17"

func seedDueCoachingCapture(t *testing.T, st *Store, root *pgxpool.Pool, user, other uuid.UUID) (time.Time, func() coachingCaptureState) {
	t.Helper()
	ctx := t.Context()
	yesterday := utc("2026-12-19T12:00:00Z")
	today := yesterday.AddDate(0, 0, 1)
	seedCoachingN2R(t, st, root, user, yesterday.AddDate(0, 0, -2))
	if err := st.GrantConsent(ctx, user, coachingCapturePolicy, nil); err != nil {
		t.Fatal(err)
	}
	allowCoachingAccounts(t, st, user, other)
	enabled := func(id uuid.UUID) bool { return id == user }
	if err := st.RefreshCoaching(ctx, yesterday, coachingCapturePolicy, enabled); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCoachingFeedback(ctx, user, nil, yesterday.Format(time.DateOnly),
		model.CoachingFeedback{SweatPatch: coachingNumber(850)}, yesterday); err != nil {
		t.Fatal(err)
	}

	return today, func() coachingCaptureState {
		t.Helper()
		var s coachingCaptureState
		if err := root.QueryRow(ctx, `SELECT jsonb_build_array(gme,tissue_density,sweat_rate_lph,sweat_sodium_mg_l,last_calibrated)::text,
			(SELECT count(*) FROM nutrition.daily_energy_states WHERE user_id=$1),
			(SELECT count(*) FROM nutrition.model_evaluation_logs WHERE user_id=$1)
			FROM nutrition.user_goal_profiles WHERE user_id=$1`, user).Scan(&s.calibration, &s.forecasts, &s.evaluations); err != nil {
			t.Fatal(err)
		}
		return s
	}
}

func TestRefreshCoachingRechecksPilotAfterBatchAdmission(t *testing.T) {
	st, root, user, other := nutritionTestStore(t)
	ctx := t.Context()
	today, read := seedDueCoachingCapture(t, st, root, user, other)
	enabled := func(id uuid.UUID) bool { return id == user }
	before := read()
	called := false
	if err := st.RefreshCoaching(ctx, today, coachingCapturePolicy, func(id uuid.UUID) bool {
		if id != user {
			return false
		}
		called = true
		allowCoachingAccounts(t, st, other)
		return true // The batch still considers this account eligible.
	}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("account was not due for capture")
	}
	if after := read(); after != before {
		t.Fatalf("capture after removal: calibration changed=%t, new forecasts=%d, new evaluations=%d",
			after.calibration != before.calibration, after.forecasts-before.forecasts, after.evaluations-before.evaluations)
	}
	if err := st.DeleteFlag(ctx, model.FlagNutrition); err != nil {
		t.Fatal(err)
	}
	if err := st.RefreshCoaching(ctx, today, coachingCapturePolicy, enabled); err != nil || read() != before {
		t.Fatalf("absent pilot flag must skip capture: %v", err)
	}
	allowCoachingAccounts(t, st, user, other)
	if err := st.RefreshCoaching(ctx, today, coachingCapturePolicy, enabled); err != nil {
		t.Fatal(err)
	}
	if after := read(); after.calibration == before.calibration || after.forecasts != before.forecasts+1 || after.evaluations != before.evaluations+1 {
		t.Fatal("eligible retry must tune calibration and add one forecast and one evaluation")
	}
}

func requireCoachingSerializationFailure(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "40001" {
		t.Fatalf("want serialization failure (40001), got %v", err)
	}
}

func TestCaptureAbortsWhenConsentReplacedAfterCheck(t *testing.T) {
	st, root, user, other := nutritionTestStore(t)
	today, read := seedDueCoachingCapture(t, st, root, user, other)
	before := read()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	enabled := func(id uuid.UUID) bool { return id == user }

	previous := afterCoachingConsentCheck
	t.Cleanup(func() { afterCoachingConsentCheck = previous })
	called := false
	afterCoachingConsentCheck = func(id uuid.UUID) {
		if id != user || called {
			return
		}
		called = true
		if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
			t.Fatalf("replace consent: %v", err)
		}
	}
	err := st.RefreshCoaching(ctx, today, coachingCapturePolicy, enabled)
	if !called {
		t.Fatal("capture did not reach the consent check")
	}
	requireCoachingSerializationFailure(t, err)
	if read() != before {
		t.Fatal("capture changed state after consent was replaced")
	}

	afterCoachingConsentCheck = nil
	if err := st.RefreshCoaching(ctx, today, coachingCapturePolicy, enabled); err != nil || read() != before {
		t.Fatalf("retry with non-pilot consent must skip capture: %v", err)
	}
}

func TestCaptureWaitsForUncommittedPilotRemoval(t *testing.T) {
	st, root, user, other := nutritionTestStore(t)
	today, read := seedDueCoachingCapture(t, st, root, user, other)
	before := read()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := root.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	})
	if _, err := tx.Exec(ctx, `UPDATE feature_flags SET allow_user_ids=array_remove(allow_user_ids,$1)
		WHERE key='nutrition.enabled'`, user); err != nil {
		t.Fatal(err)
	}

	enabled := func(id uuid.UUID) bool { return id == user }
	done := make(chan error, 1)
	go func() { done <- st.RefreshCoaching(ctx, today, coachingCapturePolicy, enabled) }()

	pollCtx, stopPolling := context.WithTimeout(ctx, 10*time.Second)
	defer stopPolling()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := root.QueryRow(pollCtx, `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE wait_event_type='Lock' AND query ILIKE '%feature_flags%' AND query ILIKE '%FOR SHARE%'
			AND $1::integer=ANY(pg_blocking_pids(pid)))`, tx.Conn().PgConn().PID()).Scan(&waiting)
		select {
		case <-done:
			t.Fatal("capture did not wait for the flag removal")
		default:
		}
		if err != nil {
			t.Fatalf("observe flag lock wait: %v", err)
		}
		if waiting {
			break
		}
		select {
		case <-done:
			t.Fatal("capture did not wait for the flag removal")
		case <-pollCtx.Done():
			t.Fatal("timed out waiting for capture at the flag lock")
		case <-ticker.C:
		}
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		requireCoachingSerializationFailure(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("capture did not finish after flag removal committed")
	}
	if read() != before {
		t.Fatal("capture changed state after pilot removal")
	}
	if err := st.RefreshCoaching(ctx, today, coachingCapturePolicy, enabled); err != nil || read() != before {
		t.Fatalf("retry after pilot removal must skip capture: %v", err)
	}
}
