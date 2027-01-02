package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/train"
)

// The operator's erasure of an account's health data after a withdrawal (erase_health.go). The Postgres-backed tests
// need RYFT_TEST_POSTGRES_URL like the other store tests, and run as ryft_api, the role that serves the route.

// erasureRecords is the recompute the tests hand in: the set with the most reps holds max_reps (the store cannot
// import scoring; cmd/api's test runs scoring.PersonalRecords).
func erasureRecords(sets []LoggedSet, ex model.Exercise) []model.PR {
	var best *LoggedSet
	for i := range sets {
		if sets[i].ExerciseID != ex.ID || sets[i].Reps == nil || sets[i].CompletedAt == nil {
			continue
		}
		if best == nil || *sets[i].Reps > *best.Reps {
			best = &sets[i]
		}
	}
	if best == nil {
		return nil
	}
	return []model.PR{{ExerciseID: ex.ID, Kind: model.PRMaxReps, Value: float64(*best.Reps), SetID: best.ID,
		SessionID: best.SessionID, AchievedAt: *best.CompletedAt}}
}

// erasureRules is what the tests hand in for scoring.PersonalRecords and scoring.EstimatedMaxHR (the store cannot
// import scoring; cmd/api's test runs the real ones).
var erasureRules = ErasureRules{Records: erasureRecords, MaxHR: func(birthYear, year int) int { return (2080 - 7*(year-birthYear) + 5) / 10 }}

func TestHealthErasureTableIsWellFormed(t *testing.T) {
	pinned := 0
	for table, rule := range HealthErasureClasses {
		cols, ok := ErasureColumns[table]
		switch rule.Class {
		case ErasureCleared:
			pinned++
			if !ok || len(cols.Cleared) == 0 || len(cols.Kept) == 0 {
				t.Errorf("%s is cleared and needs a line in erasureColumns with its cleared and its kept columns", table)
			}
		case ErasurePartial:
			pinned++
			if !ok || len(cols.Cleared) != 0 || len(cols.Kept) == 0 {
				t.Errorf("%s is partly erased and needs a line in erasureColumns with its kept columns and no cleared one", table)
			}
		default:
			if ok {
				t.Errorf("%s is %s and has a line in erasureColumns: only cleared and partly erased tables have one", table, rule.Class)
			}
		}
	}
	if pinned != len(ErasureColumns) {
		t.Errorf("%d cleared or partly erased tables but %d lines in erasureColumns", pinned, len(ErasureColumns))
	}
	for table, cols := range ErasureColumns {
		seen := map[string]bool{}
		for _, c := range append(slices.Clone(cols.Cleared), cols.Kept...) {
			if seen[c] {
				t.Errorf("%s: column %s is in the lists twice", table, c)
			}
			seen[c] = true
		}
	}
	lines := 0
	for _, line := range strings.Split(erasureTable, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines++
		parts := strings.SplitN(line, " | ", 3)
		if len(parts) != 3 {
			t.Errorf("not 'schema.table | class | reason': %.80s", line)
			continue
		}
		schema, _, ok := strings.Cut(parts[0], ".")
		if !ok || (schema != "public" && schema != "nutrition") {
			t.Errorf("%s: the table is schema.table of public or nutrition", parts[0])
		}
		if c := ErasureClass(parts[1]); c != ErasureErased && c != ErasureCleared && c != ErasurePartial && c != ErasureKept {
			t.Errorf("%s: class %q is none of erased, cleared, partial, kept", parts[0], parts[1])
		}
		if strings.TrimSpace(parts[2]) == "" {
			t.Errorf("%s: a decision needs its reason", parts[0])
		}
	}
	if lines != len(HealthErasureClasses) {
		t.Errorf("%d lines but %d classified tables: a line is malformed or a table is listed twice", lines, len(HealthErasureClasses))
	}
	seen := map[string]bool{}
	for _, g := range HealthErasureGroups {
		if seen[g] {
			t.Errorf("group %s is listed twice", g)
		}
		seen[g] = true
	}
	if got := len(newHealthErasure()); got != len(HealthErasureGroups) {
		t.Errorf("an erasure holds %d groups, want %d", got, len(HealthErasureGroups))
	}
}

// The contract names every group the answer carries.
func TestHealthErasureGroupsAreDocumented(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range HealthErasureGroups {
		if !strings.Contains(string(doc), `"`+g+`":`) {
			t.Errorf("docs/API.md has no example line for the erasure group %q", g)
		}
	}
}

// A table with a user column that the erasure has no decision for fails here: the next migration that adds one
// decides in erasureTable what the operator's erasure does with it.
func TestHealthErasureClassifiesEveryUserTable(t *testing.T) {
	_, pool := testStore(t)
	ctx := context.Background()
	tables := map[string]string{} // schema.table → the column that made it a user table
	for _, c := range userKeyedColumns(t, pool) {
		tables[c.schema+"."+c.table] = c.column
	}
	// Independently of the foreign keys: any uuid column of a base table in the two schemas that names a user.
	rows, err := pool.Query(ctx, `SELECT c.table_schema, c.table_name, c.column_name
		FROM information_schema.columns c JOIN information_schema.tables t
		  ON t.table_schema = c.table_schema AND t.table_name = c.table_name AND t.table_type = 'BASE TABLE'
		WHERE c.table_schema IN ('public', 'nutrition') AND c.udt_name IN ('uuid', '_uuid') AND c.column_name ILIKE '%user%'
		ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var schema, table, column string
		if err := rows.Scan(&schema, &table, &column); err != nil {
			t.Fatal(err)
		}
		tables[schema+"."+table] = column
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for table, column := range tables {
		if _, ok := HealthErasureClasses[table]; !ok {
			t.Errorf("%s (%s) holds a user column and the erasure of health data has no decision for it: add a line to erasureTable "+
				"(erased, cleared or kept, with the reason) and, when it is erased or cleared, the statement to EraseHealthData", table, column)
		}
	}
	for table := range HealthErasureClasses {
		schema, name, _ := strings.Cut(table, ".")
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables
			WHERE table_schema = $1 AND table_name = $2 AND table_type = 'BASE TABLE')`, schema, name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("%s is classified but no such table exists: remove its line from erasureTable", table)
		}
	}
	if _, ok := tables["public.samples"]; !ok {
		t.Error("the live schema listed no public.samples: the query reads nothing")
	}
}

// A column that a migration adds to a table the erasure clears (the account row, sessions, devices, personal records,
// the hydration tables) fails here until erasureColumns says whether the erasure clears it or keeps it.
func TestHealthErasurePinsTheColumnsOfClearedTables(t *testing.T) {
	_, pool := testStore(t)
	for table, pinned := range ErasureColumns {
		schema, name, _ := strings.Cut(table, ".")
		rows, err := pool.Query(context.Background(), `SELECT column_name FROM information_schema.columns
			WHERE table_schema=$1 AND table_name=$2 ORDER BY ordinal_position`, schema, name)
		if err != nil {
			t.Fatal(err)
		}
		live, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		if len(live) == 0 {
			t.Errorf("%s has no columns: no such table", table)
		}
		for _, c := range live {
			if !slices.Contains(pinned.Cleared, c) && !slices.Contains(pinned.Kept, c) {
				t.Errorf("%s.%s is new: decide in erasureColumns whether the erasure of health data clears it or keeps it, and make EraseHealthData do it", table, c)
			}
		}
		for _, c := range append(slices.Clone(pinned.Cleared), pinned.Kept...) {
			if !slices.Contains(live, c) {
				t.Errorf("%s.%s is listed in erasureColumns but the table has no such column", table, c)
			}
		}
	}
}

// erasable is what seedErasable adds to seedUser: the pieces the erasure must tell apart.
type erasable struct {
	shared         uuid.UUID // a custom bodyweight exercise an import and a session logged in the app both use: it stays
	importOnly     uuid.UUID // a custom exercise only an import used: it goes
	logged         uuid.UUID // the session logged in the app on the shared (bodyweight) exercise
	loggedWeighted uuid.UUID // the session logged in the app on a weight exercise, without a body weight
	loggedFlipped  uuid.UUID // a session on a weight exercise that carries a body weight (its type may have changed since)
	plan           uuid.UUID // the imported plan
}

// seedErasable is seedUser plus: a logged session with a body weight and computed load next to the imports, a second
// imported session on an exercise nothing else uses, drinks and stickers (one tombstone already), a meal, glucose, a
// coaching enrolment with a partner weight, and the profile fields the erasure clears.
func seedErasable(t *testing.T, st *Store, pool *pgxpool.Pool, id uuid.UUID) erasable {
	t.Helper()
	ctx := context.Background()
	seedUser(t, st, pool, id)
	var out erasable
	if err := pool.QueryRow(ctx, `SELECT id FROM exercises WHERE user_id=$1`, id).Scan(&out.shared); err != nil {
		t.Fatal(err)
	}
	out.importOnly = train2Bodyweight(t, st, id)
	imp := New(pool).WithImportRules(testImportRules())
	x := imported(out.importOnly, time.Now().UTC().Add(-72*time.Hour).Truncate(time.Second), 0)
	if o, err := imp.ImportSession(ctx, id, currentGrant(t, st, id), "alpha_progression", x, time.UTC, DayWindow{}); err != nil || o.Status != ImportCreated {
		t.Fatalf("import: %+v %v", o, err)
	}
	if err := imp.ReplacePRs(ctx, id, out.importOnly, []model.PR{{ExerciseID: out.importOnly, Kind: model.PRMaxReps, Value: 5,
		SetID: x.Exercises[0].Sets[0].ID, SessionID: x.ID, AchievedAt: x.StartedAt}}); err != nil {
		t.Fatal(err)
	}

	// A session logged in the app, on the exercise the import also used.
	app := newSession(out.shared, lift(0, 8, 60, t0))
	app.Title = "Logged"
	if _, err := st.SaveSession(ctx, id, app); err != nil {
		t.Fatal(err)
	}
	out.logged = app.ID
	if _, err := pool.Exec(ctx, `UPDATE sessions SET status='completed', ended_at=started_at + interval '1 hour', bodyweight_kg=82,
		muscular_trimp=11, strain=6.5, volume_kg=480, workout_id=$3 WHERE user_id=$1 AND id=$2`, id, app.ID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	// And one on a weight exercise: its volume is the sets' alone and stays, its body weight and load go.
	curl, err := train.NewExercise(model.ExerciseInput{ID: uuid.New(), Name: "Curl", Kind: model.KindBarbell,
		PrimaryMuscles: []string{"biceps"}, LoadType: model.LoadWeight})
	if err != nil {
		t.Fatal(err)
	}
	curl.LoadFactor = 1
	if _, _, err := st.SaveCustomExercise(ctx, id, curl); err != nil {
		t.Fatal(err)
	}
	weighted := newSession(curl.ID, lift(0, 10, 20, t0.Add(24*time.Hour)))
	weighted.StartedAt = t0.Add(24 * time.Hour)
	if _, err := st.SaveSession(ctx, id, weighted); err != nil {
		t.Fatal(err)
	}
	out.loggedWeighted = weighted.ID
	if _, err := pool.Exec(ctx, `UPDATE sessions SET status='completed', ended_at=started_at + interval '1 hour',
		muscular_trimp=4, strain=3, volume_kg=200, workout_id=$3 WHERE user_id=$1 AND id=$2`, id, weighted.ID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	// A session on the weight exercise that carries a body weight: the exercise may have been a bodyweight one when the
	// session was logged (the load type can be changed), so its volume and shown target cannot be proven free of it.
	flipped := newSession(curl.ID, lift(0, 10, 20, t0.Add(48*time.Hour)))
	flipped.StartedAt = t0.Add(48 * time.Hour)
	if _, err := st.SaveSession(ctx, id, flipped); err != nil {
		t.Fatal(err)
	}
	out.loggedFlipped = flipped.ID
	if _, err := pool.Exec(ctx, `UPDATE sessions SET status='completed', ended_at=started_at + interval '1 hour', bodyweight_kg=82,
		volume_kg=100 WHERE user_id=$1 AND id=$2`, id, flipped.ID); err != nil {
		t.Fatal(err)
	}
	// The targets the app showed: a share of an e1RM that uses the body weight for a bodyweight exercise (cleared), and
	// for the weight session without a body weight (stays).
	for session, kg := range map[uuid.UUID]float64{app.ID: 50, weighted.ID: 40, flipped.ID: 30} {
		if _, err := pool.Exec(ctx, `UPDATE session_exercises SET shown_target_kg=$3 WHERE user_id=$1 AND session_id=$2`, id, session, kg); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM plans WHERE user_id=$1 AND imported_at IS NOT NULL`, id).Scan(&out.plan); err != nil {
		t.Fatal(err)
	}

	// Drinks and stickers: one sticker, three drinks, one of them already a tombstone.
	tag := uuid.New()
	allowFlag(t, st, model.FlagHydration, id)
	if _, _, err := st.PutHydrationTag(ctx, id, nil, tag, model.HydrationTagInput{Revision: ptr(0), Name: "Bottle", VolumeML: 500,
		DrinkType: "water", DefaultMode: model.HydrationInstant}); err != nil {
		t.Fatal(err)
	}
	var logs []uuid.UUID
	for range 3 {
		in := model.HydrationLogInput{ClientLogID: uuid.New(), VolumeML: 300, DrinkType: "water", LoggedAt: time.Now().UTC().Truncate(time.Second),
			Timezone: "UTC", Source: model.HydrationManual}
		if len(logs) == 0 {
			in.TagID = &tag
		}
		if _, _, err := st.CreateHydrationLog(ctx, id, nil, in); err != nil {
			t.Fatal(err)
		}
		logs = append(logs, in.ClientLogID)
	}
	if err := st.DeleteHydrationLog(ctx, id, logs[2], true); err != nil {
		t.Fatal(err)
	}

	// Nutrition: a meal (with its food), glucose, and a coaching enrolment with a partner weight.
	food, err := st.CreateCustomFood(ctx, id, diaryGrant(t, st, id), model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Test apple"})
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := st.CreateNutritionMeal(ctx, id, diaryGrant(t, st, id), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: time.Now(), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
		Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}},
	}); err != nil || !created {
		t.Fatalf("seed meal: created=%t err=%v", created, err)
	}
	for _, q := range []string{
		`INSERT INTO nutrition.glucose_samples (user_id, measured_at, glucose_mg_dl) VALUES ($1, now(), 95)`,
		`INSERT INTO nutrition.user_goal_profiles (user_id, settings, goal, active_from) VALUES ($1, '{}', 'HYPERTROPHY', current_date)`,
		`INSERT INTO nutrition.wearable_weights (user_id, provider, at_time, mass_kg) VALUES ($1, 'garmin', now(), 80)`,
		`INSERT INTO nutrition.wearable_nights (user_id, provider, wake_at) VALUES ($1, 'garmin', now())`,
		`INSERT INTO nutrition.wearable_activity (user_id, provider, slot, active_kcal) VALUES ($1, 'garmin', now(), 10)`,
		`INSERT INTO nutrition.wearable_links (provider, provider_user, user_id) VALUES ('garmin', 'gu-' || $1::uuid::text, $1)`,
		`INSERT INTO nutrition.coaching_feedback (user_id, day, data) VALUES ($1, current_date, '{}')`,
		`INSERT INTO nutrition.daily_energy_states (user_id, day, goal, model_version, workout_source, sport, tdee_kcal, projected_kcal,
			gme, tissue_density, plan, captured_at) VALUES ($1, current_date, 'HYPERTROPHY', 'v', 'none', 'run', 2500, 2500, .239, 7700, '{}', now())`,
		`INSERT INTO nutrition.model_evaluation_logs (user_id, day, goal, model_version, workout_source, sport, intake_confidence,
			cycling_power_kcal, confounder_attributed, adherence) VALUES ($1, current_date, 'HYPERTROPHY', 'v', 'none', 'run', 1, 0, false, '{}')`,
		`INSERT INTO nutrition.canonical_workouts (user_id, source_provider, source_priority, external_id, start_at, end_at, tz_offset_sec,
			was_user_entered, sport_type, duration_sec, active_kcal_raw, mechanical_work_kj, distance_m, avg_hr, max_hr, normalized_power_w,
			ftp_w, rr_intervals_available) VALUES ($1, 'MANUAL', 1, 'x', now() - interval '1 hour', now(), 0, true, 'run', 3600, 1, 0, 0, 0, 0, 0, 0, false)`,
		`INSERT INTO nutrition.wearable_sync_cursors (user_id, device_id, stream, sequence, cursor) VALUES ($1, gen_random_uuid(), 'steps', 1, 'c')`,
		`INSERT INTO nutrition.n2r_profiles (user_id, body_mass_kg, sex) VALUES ($1, 70, 'female')`,
		`INSERT INTO nutrition.daily_biometric_baselines (user_id, wake_date, change, alcohol_g_kg, late_meal_penalty,
			effective_caffeine_half_life_h, n2r_score_breakdown) VALUES ($1, current_date, 'stable', 0, 0, 5, '{}')`,
		`INSERT INTO nutrition.goal_revisions (user_id, revision, targets) VALUES ($1, 1, '{}')`,
		`INSERT INTO workout_folds (user_id, id, kept_id) VALUES ($1, gen_random_uuid(), gen_random_uuid())`,
		`INSERT INTO workout_deletions (user_id, id) VALUES ($1, gen_random_uuid())`,
		`UPDATE devices SET last_sync_summary='{"samples": 3}' WHERE user_id=$1`,
		// A push for a PR and one for a stale sync say nothing about health: their claims stay.
		`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'PR')`,
		`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'SYNC_STALE')`,
		`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'ACTIVITY_SCORED:` + uuid.NewString() + `')`,
		// The profile: what is cleared and what stays.
		`UPDATE users SET sex='female', weight_manual_kg=70, weight_manual_at=now(), sleep_base_learned_min=420, sleep_base_learned_at=now(),
			sleep_base_min=420, sleep_base_source='learned', sleep_base_reconciled_model='m', sleep_base_reconciled_outcome='applied',
			age_rebuild_from=current_date, birth_year=1990, goal='health', tz='Europe/Berlin', max_hr=170, max_hr_source='manual' WHERE id=$1`,
		`INSERT INTO athlete_status_periods (user_id, status, from_date, until_date) VALUES ($1, 'sick', '2026-11-29', '2026-12-03')`,
	} {
		if _, err := pool.Exec(ctx, q, id); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO nutrition.submissions (id, user_id, food_id) VALUES (gen_random_uuid(), $1, $2)`, []any{id, food.ID}},
		{`INSERT INTO plan_enrollments (id, user_id, plan_id, status) VALUES (gen_random_uuid(), $1, $2, 'active')`, []any{id, out.plan}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%.60s: %v", q.sql, err)
		}
	}
	if err := st.PutFoodFavorite(ctx, id, food.ID, diaryGrant(t, st, id)); err != nil {
		t.Fatal(err)
	}
	return out
}

// seedLeftovers adds, after a withdrawal, what the withdrawal itself erases and an earlier version or a writer that
// raced it can still have left: RYFT Age weeks, the coach's rows, meal-photo drafts and memory, the journal.
func seedLeftovers(t *testing.T, st *Store, pool *pgxpool.Pool, id uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	seedAgeWeek(t, pool, id, "2026-11-22")
	behavior, admission := uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO coach_decisions(user_id,day,brief,model_version,coaching_version,grant_id)
			SELECT $1,current_date,'{}','test','test',id FROM consents WHERE user_id=$1 ORDER BY id DESC LIMIT 1`, []any{id}},
		{`INSERT INTO coach_decision_pending(user_id,day,kind,grant_id)
			SELECT $1,current_date,'row',id FROM consents WHERE user_id=$1 ORDER BY id DESC LIMIT 1`, []any{id}},
		{`INSERT INTO coach_guardrail_periods(user_id,claimed_on,seen_on) VALUES ($1,current_date,current_date)`, []any{id}},
		{`INSERT INTO behaviors (id, user_id, slug, name_en, name_de, category, kind) VALUES ($2, $1, 'mine', 'Mine', 'Meins', 'custom', 'yes_no')`, []any{id, behavior}},
		{`INSERT INTO user_behaviors (user_id, behavior_id, enabled) VALUES ($1, $2, true)`, []any{id, behavior}},
		{`INSERT INTO journal_days (user_id, day) VALUES ($1, '2026-11-29')`, []any{id}},
		{`INSERT INTO journal_entries (user_id, day, behavior_id, value_bool) VALUES ($1, '2026-11-29', $2, true)`, []any{id, behavior}},
		{`INSERT INTO nutrition_recognition_admissions (id, attempt_id, user_id, client_request_id, admitted_at, quota_day, ai_revision, ai_decided_at, consent_rev)
			VALUES ($2, gen_random_uuid(), $1, gen_random_uuid(), now(), current_date, 'x', now(), 0)`, []any{id, admission}},
		{`INSERT INTO nutrition_recognition_drafts (id, user_id, state, created_at, expires_at) VALUES ($2, $1, 'ready', now(), now() + interval '1 day')`, []any{id, admission}},
		{`INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit) VALUES ($1,'apple','en',gen_random_uuid(),50,'g')`, []any{id}},
		// A scoring event a pause held back (D469).
		{`INSERT INTO scoring_deferred (event_id, user_id, event) VALUES (gen_random_uuid()::text, $1, '{}')`, []any{id}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%.60s: %v", q.sql, err)
		}
	}
	recognitionOK(t, st.withApplyLock(ctx, id, func(tx pgx.Tx) error {
		return recordRecognitionRateCells(ctx, tx, id, recognitionWeek(time.Now()), "en", []string{""}, []string{"kept"})
	}))
}

// pred is the rows of one table that the erasure removes, for an account: a WHERE clause and its arguments.
type pred struct {
	where string
	args  []any
}

// erasedTables is every table classified as erased with the rows of the account the erasure removes. A table that the
// erasure removes only in part (an exercise, a session's sets, the claims of some pushes) has its own clause.
func erasedTables(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, ids erasable) map[string]pred {
	t.Helper()
	column := map[string]string{}
	for _, c := range userKeyedColumns(t, pool) {
		table := c.schema + "." + c.table
		if c.array {
			continue
		}
		// user_id names the account of a row; owner_user_id the owner of a food.
		if cur, ok := column[table]; !ok || c.column == "user_id" || (c.column == "owner_user_id" && cur != "user_id") {
			column[table] = c.column
		}
	}
	own := map[string]pred{
		"public.outbox":             {`user_id=$1 AND routing_key <> 'plus.changed'`, []any{user}},
		"public.notifications_sent": {`user_id=$1 AND category NOT IN ('PR', 'SYNC_STALE')`, []any{user}},
		"public.plans":              {`user_id=$1 AND imported_at IS NOT NULL`, []any{user}},
		"public.exercises":          {`user_id=$1 AND id=$2`, []any{user, ids.importOnly}},
		"public.session_exercises":  {`user_id=$1 AND session_id NOT IN ($2, $3, $4)`, []any{user, ids.logged, ids.loggedWeighted, ids.loggedFlipped}},
		"public.session_sets": {`user_id=$1 AND session_exercise_id NOT IN (SELECT id FROM session_exercises WHERE user_id=$1 AND session_id IN ($2, $3, $4))`,
			[]any{user, ids.logged, ids.loggedWeighted, ids.loggedFlipped}},
		"public.plan_days":        {`plan_id=$1`, []any{ids.plan}},
		"public.plan_exercises":   {`plan_day_id IN (SELECT id FROM plan_days WHERE plan_id=$1)`, []any{ids.plan}},
		"public.plan_enrollments": {`plan_id=$1`, []any{ids.plan}},
	}
	out := map[string]pred{}
	for table, rule := range HealthErasureClasses {
		if rule.Class != ErasureErased && rule.Class != ErasurePartial && own[table].where == "" {
			continue
		}
		if p, ok := own[table]; ok {
			out[table] = p
			continue
		}
		col, ok := column[table]
		if !ok {
			t.Fatalf("%s is erased but has no user column in the live schema", table)
		}
		out[table] = pred{col + `=$1`, []any{user}}
	}
	return out
}

// erasedCounts counts, per table classified as erased, the rows the erasure removes.
func erasedCounts(t *testing.T, pool *pgxpool.Pool, preds map[string]pred) map[string]int {
	t.Helper()
	out := map[string]int{}
	for table, p := range preds {
		out[table] = count(t, pool, `SELECT count(*) FROM `+table+` WHERE `+p.where, p.args...)
	}
	return out
}

// kept is what the erasure leaves alone, as one comparable text: the account's settings and the kept tables' counts.
func kept(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) string {
	t.Helper()
	var profile string
	if err := pool.QueryRow(context.Background(), `SELECT concat_ws('|', name, email, provider, tz, birth_year, goal,
		sleep_base_manual, import_lease_until IS NOT NULL) FROM users WHERE id=$1`, id).Scan(&profile); err != nil {
		t.Fatal(err)
	}
	parts := []string{profile}
	for _, q := range []string{
		`SELECT count(*) FROM devices WHERE user_id=$1`,
		`SELECT count(*) FROM push_tokens WHERE user_id=$1`,
		`SELECT count(*) FROM consents WHERE user_id=$1`,
		`SELECT count(*) FROM consents WHERE user_id=$1 AND revoked_at IS NOT NULL`,
		`SELECT count(*) FROM feedback WHERE user_id=$1`,
		`SELECT count(*) FROM beta_invite_uses WHERE user_id=$1`,
		`SELECT count(*) FROM app_attest_keys WHERE user_id=$1`,
		`SELECT count(*) FROM connections WHERE user_id=$1`,
		`SELECT count(*) FROM connection_tokens WHERE user_id=$1`,
		`SELECT count(*) FROM connection_pending WHERE user_id=$1`,
		`SELECT count(*) FROM connection_states WHERE user_id=$1`,
		`SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='app'`,
		`SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1`,
		`SELECT count(*) FROM devices WHERE user_id=$1 AND last_sync_at IS NOT NULL`,
		`SELECT count(*) FROM notifications_sent WHERE user_id=$1 AND category IN ('PR', 'SYNC_STALE')`,
		`SELECT count(*) FROM hydration_sync_state WHERE user_id=$1`,
	} {
		parts = append(parts, fmt.Sprint(count(t, pool, q, id)))
	}
	return strings.Join(parts, " ")
}

// healthRows counts the rows the erasure removes, per table, as a text: for the account it erased and, unchanged, the
// one it did not.
func healthRows(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) string {
	t.Helper()
	var parts []string
	for _, q := range []string{
		`SELECT count(*) FROM samples WHERE user_id=$1`,
		`SELECT count(*) FROM sleep_segments WHERE user_id=$1`,
		`SELECT count(*) FROM workouts WHERE user_id=$1`,
		`SELECT count(*) FROM workout_folds WHERE user_id=$1`,
		`SELECT count(*) FROM workout_deletions WHERE user_id=$1`,
		`SELECT count(*) FROM workout_ratings WHERE user_id=$1`,
		`SELECT count(*) FROM daily_scores WHERE user_id=$1`,
		`SELECT count(*) FROM user_sources WHERE user_id=$1`,
		`SELECT count(*) FROM score_queue WHERE user_id=$1`,
		`SELECT count(*) FROM outbox WHERE user_id=$1 AND routing_key <> 'plus.changed'`,
		`SELECT count(*) FROM provider_inbox WHERE user_id=$1`,
		`SELECT count(*) FROM recovery_checkins WHERE user_id=$1`,
		`SELECT count(*) FROM athlete_status_periods WHERE user_id=$1`,
		`SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`,
		`SELECT count(*) FROM journal_days WHERE user_id=$1`,
		`SELECT count(*) FROM coach_decisions WHERE user_id=$1`,
		`SELECT count(*) FROM coach_decision_pending WHERE user_id=$1`,
		`SELECT count(*) FROM coach_decision_due WHERE user_id=$1`,
		`SELECT count(*) FROM coach_guardrail_periods WHERE user_id=$1`,
		`SELECT count(*) FROM notifications_sent WHERE user_id=$1 AND category NOT IN ('PR', 'SYNC_STALE')`,
		`SELECT count(*) FROM nutrition_recognition_admissions WHERE user_id=$1`,
		`SELECT count(*) FROM nutrition.meals WHERE user_id=$1`,
		`SELECT count(*) FROM nutrition.glucose_samples WHERE user_id=$1`,
		`SELECT count(*) FROM nutrition.user_goal_profiles WHERE user_id=$1`,
		`SELECT count(*) FROM nutrition.wearable_weights WHERE user_id=$1`,
		`SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='import'`,
		`SELECT count(*) FROM plans WHERE user_id=$1 AND imported_at IS NOT NULL`,
		`SELECT count(*) FROM hydration_tags WHERE user_id=$1 AND deleted_at IS NULL`,
		`SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND deleted_at IS NULL`,
		`SELECT count(*) FROM users WHERE id=$1 AND (sex IS NOT NULL OR weight_manual_kg IS NOT NULL OR sleep_base_learned_min IS NOT NULL)`,
		`SELECT count(*) FROM sessions WHERE user_id=$1 AND (bodyweight_kg IS NOT NULL OR strain IS NOT NULL OR workout_id IS NOT NULL)`,
	} {
		parts = append(parts, fmt.Sprint(count(t, pool, q, id)))
	}
	return strings.Join(parts, " ")
}

func TestEraseHealthData(t *testing.T) {
	root, pool := testStore(t)
	api := New(dupRolePool(t, pool, "ryft_api")) // the role that serves the route: a missing grant fails here
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	ids := seedErasable(t, root, pool, a)
	idsB := seedErasable(t, root, pool, b)
	// The change feed a device has read before the erasure.
	feed, err := api.HydrationChanges(ctx, a, "", 100)
	if err != nil || len(feed.Tags) != 1 || len(feed.Logs) != 3 {
		t.Fatalf("seeded feed: %d tags, %d logs, %v", len(feed.Tags), len(feed.Logs), err)
	}
	revisions := map[uuid.UUID]int{}
	for _, tg := range feed.Tags {
		revisions[tg.TagID] = tg.Revision
	}
	for _, l := range feed.Logs {
		revisions[l.ClientLogID] = l.Revision
	}

	// An active consent: the erasure refuses and touches nothing.
	beforeRows := healthRows(t, pool, a)
	if _, err := api.EraseHealthData(ctx, a, erasureRules, false); !errors.Is(err, ErrConsentActive) {
		t.Fatalf("with a current consent: %v, want ErrConsentActive", err)
	}
	if _, err := api.EraseHealthData(ctx, a, erasureRules, true); !errors.Is(err, ErrConsentActive) {
		t.Fatalf("a dry run with a current consent: %v, want ErrConsentActive", err)
	}
	if got := healthRows(t, pool, a); got != beforeRows {
		t.Fatalf("a refused erasure changed rows:\n%s\nwas\n%s", got, beforeRows)
	}
	// An unknown account, an account that never withdrew, and a call without the scoring rules.
	if _, err := api.EraseHealthData(ctx, uuid.New(), erasureRules, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown account: %v, want ErrNotFound", err)
	}
	never := uuid.New()
	if _, err := root.EnsureUser(ctx, Identity{ID: never}); err != nil {
		t.Fatal(err)
	}
	if _, err := api.EraseHealthData(ctx, never, erasureRules, false); !errors.Is(err, ErrNoWithdrawal) {
		t.Fatalf("an account that never consented: %v, want ErrNoWithdrawal", err)
	}
	if _, err := api.EraseHealthData(ctx, a, ErasureRules{}, false); !errors.Is(err, ErrRecordsRule) {
		t.Fatalf("without the scoring rules: %v", err)
	}

	if err := root.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	// An account that withdrew and consented again is refused too, the dry run as well.
	again := uuid.New()
	if _, err := root.EnsureUser(ctx, Identity{ID: again}); err != nil {
		t.Fatal(err)
	}
	if err := root.GrantConsent(ctx, again, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	if err := root.RevokeConsent(ctx, again); err != nil {
		t.Fatal(err)
	}
	if err := root.GrantConsent(ctx, again, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := api.EraseHealthData(ctx, again, erasureRules, true); !errors.Is(err, ErrConsentActive) {
		t.Fatalf("withdrawn and granted again: %v, want ErrConsentActive", err)
	}
	// The withdrawal already erased the RYFT Age weeks and the coach's decisions. What an earlier version left, or a
	// writer that raced the withdrawal, is what the erasure still has to remove.
	seedLeftovers(t, root, pool, a)
	beforeKept := kept(t, pool, a) // the withdrawal's own effects are not the erasure's
	otherRows, otherKept := healthRows(t, pool, b), kept(t, pool, b)
	preds, predsB := erasedTables(t, pool, a, ids), erasedTables(t, pool, b, idsB)
	beforeCounts, otherCounts := erasedCounts(t, pool, preds), erasedCounts(t, pool, predsB)
	for table, n := range beforeCounts {
		if n == 0 {
			t.Errorf("%s is classified erased but the fixture holds no row of the account to erase: seed one", table)
		}
	}
	ageRev := count(t, pool, `SELECT age_rev FROM users WHERE id=$1`, a)
	rowsBefore := healthRows(t, pool, a)

	// A dry run: the same checks and counts, nothing written.
	dry, err := api.EraseHealthData(ctx, a, erasureRules, true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if rows := healthRows(t, pool, a); rows != rowsBefore {
		t.Fatalf("a dry run changed rows:\n%s\nwas\n%s", rows, rowsBefore)
	}
	if now := erasedCounts(t, pool, preds); !maps.Equal(now, beforeCounts) {
		t.Fatalf("a dry run changed rows: %v, was %v", now, beforeCounts)
	}
	if after := kept(t, pool, a); after != beforeKept {
		t.Fatalf("a dry run changed what stays")
	}
	if n := count(t, pool, `SELECT age_rev FROM users WHERE id=$1`, a); n != ageRev {
		t.Fatalf("a dry run moved age_rev: %d → %d", ageRev, n)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id=$1 AND max_hr_source='manual' AND sex IS NOT NULL`, a); n != 1 {
		t.Fatal("a dry run cleared the profile")
	}
	if feedNow, err := api.HydrationChanges(ctx, a, feed.NextCursor, 100); err != nil || len(feedNow.Tags)+len(feedNow.Logs) != 0 {
		t.Fatalf("a dry run wrote hydration changes: %+v %v", feedNow, err)
	}

	got, err := api.EraseHealthData(ctx, a, erasureRules, false)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(dry, got) {
		t.Errorf("the dry run counted %v, the erasure %v", dry, got)
	}
	for _, g := range HealthErasureGroups {
		if _, ok := got[g]; !ok {
			t.Errorf("group %s is missing from the answer", g)
		}
	}
	// What the seed holds, group by group.
	for group, want := range map[string]int64{
		"workout_folds": 1, "workout_deletions": 1,
		"imported_sessions": 2, "imported_plans": 1, "imported_exercises": 1, "records": 2, // shared recomputed, importOnly removed
		"sessions_cleared": 3, "shown_targets_cleared": 2, "meals": 1, "glucose_samples": 1, "nutrition_goals": 1, "foods": 1, "food_favorites": 1,
		"hydration_tags": 1, "hydration_logs": 2, "profile": 1, "device_summaries": 1,
		"coaching": 4, "checkins": 1, "status_periods": 1, "ryft_age_weeks": 1, "coach": 4,
		"journal_entries": 1, "journal_days": 1, "behaviors": 2,
	} {
		if got[group] != want {
			t.Errorf("group %s: %d, want %d (%v)", group, got[group], want, got)
		}
	}
	for _, group := range []string{"samples", "sleep_segments", "workouts", "daily_scores", "workout_ratings", "sources", "scoring_queue",
		"events", "notification_claims"} {
		if got[group] == 0 {
			t.Errorf("group %s: 0, the seed holds some (%v)", group, got)
		}
	}

	// Everything of the account that is health data is gone, the account and the rest stay, the other account is untouched.
	if rows := healthRows(t, pool, a); strings.Trim(rows, "0 ") != "" {
		t.Errorf("rows of the erased account are left: %s", rows)
	}
	if after := kept(t, pool, a); after != beforeKept {
		t.Errorf("the erasure changed what stays:\n%s\nwas\n%s", after, beforeKept)
	}
	if rows, k := healthRows(t, pool, b), kept(t, pool, b); rows != otherRows || k != otherKept {
		t.Errorf("the other account changed:\n%s | %s\nwas\n%s | %s", rows, k, otherRows, otherKept)
	}
	// Every table classified as erased is empty of the account's rows, and the other account's are all still there.
	for table, n := range erasedCounts(t, pool, preds) {
		if n != 0 {
			t.Errorf("%s: %d rows of the erased account are left", table, n)
		}
	}
	if now := erasedCounts(t, pool, predsB); !maps.Equal(now, otherCounts) {
		t.Errorf("the other account's rows changed: %v, was %v", now, otherCounts)
	}
	// The profile: the maximum heart rate the user entered is back to the estimate for the birth year.
	var maxHR int
	var maxSource string
	if err := pool.QueryRow(ctx, `SELECT max_hr, max_hr_source FROM users WHERE id=$1`, a).Scan(&maxHR, &maxSource); err != nil {
		t.Fatal(err)
	}
	if want := erasureRules.MaxHR(1990, time.Now().UTC().Year()); maxHR != want || maxSource != "estimated" {
		t.Errorf("max_hr %d %s, want the estimate %d for the birth year", maxHR, maxSource, want)
	}
	if n := count(t, pool, `SELECT count(*) FROM devices WHERE user_id=$1 AND last_sync_summary IS NOT NULL`, a); n != 0 {
		t.Errorf("devices that kept their last sync summary: %d", n)
	}
	if beforeKept == "" || beforeRows == "" {
		t.Fatal("the snapshots are empty")
	}
	var sex, source *string
	var base int
	var weight *float64
	if err := pool.QueryRow(ctx, `SELECT sex, weight_manual_kg::float8, sleep_base_source, sleep_base_min FROM users WHERE id=$1`, a).Scan(&sex, &weight, &source, &base); err != nil {
		t.Fatal(err)
	}
	if sex != nil || weight != nil || *source != "default" || base != defaultSleepBase {
		t.Errorf("profile: sex %v, weight %v, sleep base %s %d", sex, weight, *source, base)
	}
	if now := count(t, pool, `SELECT age_rev FROM users WHERE id=$1`, a); now <= ageRev {
		t.Errorf("age_rev %d → %d: a RYFT Age read from before the erasure must not be able to save", ageRev, now)
	}
	// The claims of PR and sync-stale pushes stay; the morning, activity and session claims are gone.
	if n := count(t, pool, `SELECT count(*) FROM notifications_sent WHERE user_id=$1`, a); n != 2 {
		t.Errorf("claims left: %d, want the PR and SYNC_STALE ones", n)
	}

	// Imported training: the exercise a session logged in the app uses stays with its records recomputed from that
	// session; the import-only exercise and its records are gone; the logged session lost its body weight and load but
	// kept its volume and sets.
	if n := count(t, pool, `SELECT count(*) FROM exercises WHERE id=$1`, ids.shared); n != 1 {
		t.Errorf("the shared exercise: %d rows, want it kept", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM exercises WHERE id=$1`, ids.importOnly); n != 0 {
		t.Errorf("the import-only exercise: %d rows, want it erased", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM personal_records WHERE user_id=$1 AND exercise_id=$2`, a, ids.importOnly); n != 0 {
		t.Errorf("records of the erased exercise: %d", n)
	}
	var recSession uuid.UUID
	var recValue float64
	if err := pool.QueryRow(ctx, `SELECT session_id, value::float8 FROM personal_records WHERE user_id=$1 AND exercise_id=$2 AND kind='max_reps'`,
		a, ids.shared).Scan(&recSession, &recValue); err != nil || recSession != ids.logged || recValue != 8 {
		t.Errorf("the record of the shared exercise: session %s value %v (%v), want the logged session's 8 reps", recSession, recValue, err)
	}
	// The body weight can be computed back from a bodyweight session's volume (scoring.EffectiveWeight), so that volume
	// goes; the volume of a session on a weight exercise is the sets' alone and stays.
	var volume, loggedWeighted *float64
	if err := pool.QueryRow(ctx, `SELECT volume_kg::float8 FROM sessions WHERE user_id=$1 AND id=$2`, a, ids.logged).Scan(&volume); err != nil || volume != nil {
		t.Errorf("the bodyweight session's volume: %v (%v), want NULL", volume, err)
	}
	if err := pool.QueryRow(ctx, `SELECT volume_kg::float8 FROM sessions WHERE user_id=$1 AND id=$2`, a, ids.loggedWeighted).Scan(&loggedWeighted); err != nil || loggedWeighted == nil || *loggedWeighted != 200 {
		t.Errorf("the weight session's volume: %v (%v), want 200", loggedWeighted, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM sessions WHERE user_id=$1 AND (bodyweight_kg IS NOT NULL OR muscular_trimp IS NOT NULL
		OR strain IS NOT NULL OR workout_id IS NOT NULL)`, a); n != 0 {
		t.Errorf("logged sessions that kept a body weight or a load: %d", n)
	}
	// A session that carries a body weight cannot be proven free of it either (the exercise's load type can change).
	var flippedVolume *float64
	if err := pool.QueryRow(ctx, `SELECT volume_kg::float8 FROM sessions WHERE user_id=$1 AND id=$2`, a, ids.loggedFlipped).Scan(&flippedVolume); err != nil || flippedVolume != nil {
		t.Errorf("the volume of the session that had a body weight: %v (%v), want NULL", flippedVolume, err)
	}
	// The plan target shown (a share of an e1RM that uses the body weight) is cleared for a bodyweight exercise and for
	// a session with a body weight, and stays for the weight session without one.
	for session, want := range map[uuid.UUID]*float64{ids.logged: nil, ids.loggedFlipped: nil, ids.loggedWeighted: ptr(40.0)} {
		var got *float64
		if err := pool.QueryRow(ctx, `SELECT shown_target_kg::float8 FROM session_exercises WHERE user_id=$1 AND session_id=$2`, a, session).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (want == nil) || (want != nil && *got != *want) {
			t.Errorf("shown_target_kg of session %s: %v, want %v", session, got, want)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM session_sets WHERE user_id=$1`, a); n != 3 {
		t.Errorf("sets left: %d, want the three logged sessions' one each", n)
	}

	// Drinks and stickers: tombstones the change feed hands to the devices, one revision higher, in sequence order.
	changes, err := api.HydrationChanges(ctx, a, feed.NextCursor, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Tags) != 1 || len(changes.Logs) != 2 {
		t.Fatalf("changes after the erasure: %d tags, %d logs, want 1 and 2 (the third drink was a tombstone already)", len(changes.Tags), len(changes.Logs))
	}
	for _, tg := range changes.Tags {
		if tg.DeletedAt == nil || tg.Name != nil || tg.VolumeML != nil || tg.DrinkType != nil || tg.CaffeineMG != nil || tg.Revision != revisions[tg.TagID]+1 {
			t.Errorf("sticker is not the tombstone of its next revision: %+v (was %d)", tg, revisions[tg.TagID])
		}
	}
	for _, l := range changes.Logs {
		if l.DeletedAt == nil || l.VolumeML != nil || l.LoggedAt != nil || l.TagID != nil || l.Revision != revisions[l.ClientLogID]+1 {
			t.Errorf("drink is not the tombstone of its next revision: %+v (was %d)", l, revisions[l.ClientLogID])
		}
	}
	if n := count(t, pool, `SELECT count(DISTINCT change_seq) FROM (
		SELECT change_seq FROM hydration_tags WHERE user_id=$1 UNION ALL SELECT change_seq FROM hydration_logs WHERE user_id=$1) s`, a); n != 4 {
		t.Errorf("distinct change_seq over the tombstones: %d, want 4: the cursor is the sequence", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM hydration_sync_state WHERE user_id=$1 AND last_seq >= (
		SELECT max(change_seq) FROM (SELECT change_seq FROM hydration_tags WHERE user_id=$1
		UNION ALL SELECT change_seq FROM hydration_logs WHERE user_id=$1) s)`, a); n != 1 {
		t.Error("the account's last_seq is behind a tombstone's change_seq")
	}

	// Repeating it is safe: 200 with zeros, nothing else moves.
	second, err := api.EraseHealthData(ctx, a, erasureRules, false)
	if err != nil {
		t.Fatalf("a second erasure: %v", err)
	}
	if second.Total() != 0 {
		t.Errorf("a second erasure counted rows: %v", second)
	}
	if after := kept(t, pool, a); after != beforeKept {
		t.Errorf("the second erasure changed what stays")
	}
	if n := count(t, pool, `SELECT age_rev FROM users WHERE id=$1`, a); n != ageRev+1 {
		t.Errorf("age_rev after two erasures: %d, want %d (only the first one changed anything)", n, ageRev+1)
	}
	if noMore, err := api.HydrationChanges(ctx, a, changes.NextCursor, 100); err != nil || len(noMore.Tags)+len(noMore.Logs) != 0 {
		t.Errorf("a second erasure wrote hydration changes: %+v %v", noMore, err)
	}
}

// A manual sleep need is the user's setting and stays; a learned one goes.
func TestEraseHealthDataKeepsAManualSleepNeed(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	manual, learned := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{manual, learned} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET sleep_base_manual=true, sleep_base_min=400, sleep_base_source='manual',
		sleep_base_learned_min=430, sleep_base_learned_at=now() WHERE id=$1`, manual); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET sleep_base_min=430, sleep_base_source='learned',
		sleep_base_learned_min=430, sleep_base_learned_at=now() WHERE id=$1`, learned); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{manual, learned} {
		if err := st.GrantConsent(ctx, id, "2026-12-01", nil); err != nil {
			t.Fatal(err)
		}
		if err := st.RevokeConsent(ctx, id); err != nil {
			t.Fatal(err)
		}
		got, err := st.EraseHealthData(ctx, id, erasureRules, false)
		if err != nil || got["profile"] != 1 {
			t.Fatalf("erase %s: %v %v", id, got, err)
		}
	}
	for id, want := range map[uuid.UUID][2]any{manual: {400, "manual"}, learned: {defaultSleepBase, "default"}} {
		var base int
		var source string
		var learnedMin *int
		if err := pool.QueryRow(ctx, `SELECT sleep_base_min, sleep_base_source, sleep_base_learned_min FROM users WHERE id=$1`, id).Scan(&base, &source, &learnedMin); err != nil {
			t.Fatal(err)
		}
		if base != want[0] || source != want[1] || learnedMin != nil {
			t.Errorf("%s: base %d %s learned %v, want %v", id, base, source, learnedMin, want)
		}
	}
}

// A grant that admitted work before the withdrawal cannot write after the erasure, whichever path the work takes: the
// recheck of each is the one the withdrawal already forces (consent_rev and the grant row, read under lockApply), and
// the erasure only runs once the withdrawal has committed.
func TestEraseHealthDataBlocksWritesAdmittedBeforeTheWithdrawal(t *testing.T) {
	root, pool := testStore(t)
	api := New(dupRolePool(t, pool, "ryft_api"))
	ctx := context.Background()
	u := newAccount(t, root)
	connectAs(t, root, u, "p1")
	if got := store1(t, root, item("sleep", "n1", "p1", 1, `{"v":1}`)); got != HookStored {
		t.Fatal(got)
	}
	record := nightRecord(u, inboxID(t, pool, "sleep", "n1"), time.Now().Add(-10*time.Hour).UTC(), model.RecordFinal, "core")
	record.MinPolicy = policy
	old := currentGrant(t, root, u)
	if old == nil {
		t.Fatal("no grant")
	}
	// The imports of a session started under the old grant.
	imp := New(pool).WithImportRules(testImportRules())
	ex := train2Bodyweight(t, root, u)
	sess := imported(ex, time.Now().UTC().Add(-24*time.Hour).Truncate(time.Second), 0)

	// The weekly sleep-need estimate under the grant it was computed for works until the withdrawal.
	if changed, err := root.SetLearnedBaseUnder(ctx, u, 450, old); err != nil || !changed {
		t.Fatalf("the estimate under the current grant: %v %v", changed, err)
	}
	if err := root.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := api.EraseHealthData(ctx, u, erasureRules, false); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id=$1 AND sleep_base_learned_min IS NULL AND sleep_base_source='default'`, u); n != 1 {
		t.Error("the erasure left the learned sleep need")
	}
	// A pass that computed the estimate before the erasure cannot write it back after: it takes the apply lock and
	// rechecks its grant.
	if _, err := root.SetLearnedBaseUnder(ctx, u, 450, old); !errors.Is(err, ErrConsentChanged) {
		t.Errorf("the weekly estimate admitted before the withdrawal wrote after the erasure: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id=$1 AND sleep_base_learned_min IS NULL`, u); n != 1 {
		t.Error("the learned sleep need is back")
	}

	// Ingest: the upload of a device that read the old grant.
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	req := model.SyncRequest{DeviceID: uuid.New(), Samples: []model.Sample{{Type: "steps", Start: start, End: start.Add(time.Minute), Value: 10, Unit: "count", Source: "x"}}}
	if _, _, err := root.WriteHealthKitRecords(ctx, u, old, req); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Errorf("an upload admitted before the withdrawal wrote after the erasure: %v", err)
	}
	if _, err := root.ApplyHealthKit(ctx, u, old, req.DeviceID, nil, Apply{Days: []string{start.Format(time.DateOnly)}, Loc: time.UTC}); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Errorf("a sync's apply admitted before the withdrawal ran after the erasure: %v", err)
	}
	// The import: a session and the records of an import request that admitted under the old grant.
	if _, err := imp.ImportSession(ctx, u, old, "alpha_progression", sess, time.UTC, DayWindow{}); !errors.Is(err, ErrConsentRequired) {
		t.Errorf("an import admitted before the withdrawal stored a session after the erasure: %v", err)
	}
	if err := imp.ImportRecords(ctx, u, old, []uuid.UUID{ex}, erasureRecords); !errors.Is(err, ErrConsentRequired) {
		t.Errorf("an import admitted before the withdrawal wrote records after the erasure: %v", err)
	}
	// A scoring pass: its day is written only under the grant it was computed for.
	if _, err := root.UpsertDailyScore(ctx, u, ScoreRow{DailyScore: model.DailyScore{Day: start.Format(time.DateOnly)}, AdmissionGrant: old}); !errors.Is(err, ErrConsentChanged) {
		t.Errorf("a scoring pass admitted before the withdrawal wrote a day after the erasure: %v", err)
	}
	// A provider record: the inbox row it read is gone with the erasure, and without a grant nothing is stored.
	if got, err := root.ApplyDirect(ctx, record); err != nil || got.Outcome != DirectNotPending {
		t.Errorf("a provider record read before the erasure: %+v %v", got, err)
	}
	// The hydration writers recheck the grant as well.
	if _, _, err := root.CreateHydrationLog(ctx, u, old, model.HydrationLogInput{ClientLogID: uuid.New(), VolumeML: 250, DrinkType: "water",
		LoggedAt: start, Timezone: "UTC", Source: model.HydrationManual}); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Errorf("a drink admitted before the withdrawal was stored after the erasure: %v", err)
	}
	for _, q := range []string{
		`SELECT count(*) FROM samples WHERE user_id=$1`, `SELECT count(*) FROM daily_scores WHERE user_id=$1`,
		`SELECT count(*) FROM sessions WHERE user_id=$1`, `SELECT count(*) FROM sleep_segments WHERE user_id=$1`,
		`SELECT count(*) FROM hydration_logs WHERE user_id=$1`, `SELECT count(*) FROM personal_records WHERE user_id=$1`,
	} {
		if n := count(t, pool, q, u); n != 0 {
			t.Errorf("%s: %d rows written after the erasure", q, n)
		}
	}
}

// A write that is in flight when the erasure starts holds the apply lock: the erasure waits for it, and what it wrote
// is erased with the rest.
func TestEraseHealthDataWaitsForAWriteInFlight(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a := uuid.New()
	seedUser(t, st, pool, a)
	if err := st.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, lockApply, a); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source)
		VALUES ($1, 'steps', now(), now(), 10, 'count', 'test')`, a); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := st.EraseHealthData(ctx, a, erasureRules, false); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("the erasure must wait for the write in flight, returned %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1`, a); n != 0 {
		t.Fatalf("the sample the in-flight write committed survived: %d", n)
	}
}

// A grant that commits while the erasure waits for the lock wins: the erasure then sees a current consent and refuses.
func TestEraseHealthDataRefusesAGrantThatWonTheLock(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a := uuid.New()
	seedUser(t, st, pool, a)
	if err := st.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	seeded := count(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1`, a)
	if seeded == 0 {
		t.Fatal("the fixture holds no samples")
	}
	// A grant's transaction, stopped after it took the apply lock and before it wrote the consent.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, lockApply, a); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := st.EraseHealthData(ctx, a, erasureRules, false); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("the erasure must wait for the grant's lock, returned %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := tx.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at) VALUES ($1, 'health_processing', '2026-12-01', now())`, a); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrConsentActive) {
		t.Fatalf("a grant committed before the erasure took the lock: %v, want ErrConsentActive", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1`, a); n != seeded {
		t.Fatalf("the refused erasure removed samples: %d left, want the seeded %d", n, seeded)
	}
}

// The restore step of docs/OPERATIONS.md → Backups (step 6) reapplies the withdrawals a backup lost and deletes what a
// withdrawal deletes at once, for the accounts it reapplied that have no current consent after it. The test runs the
// fenced SQL block of the runbook as written (the psql \copy line becomes inserts, BEGIN and COMMIT the test's own).
func TestRestoreWithdrawalsSQL(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	raw, err := os.ReadFile("../../../docs/OPERATIONS.md")
	if err != nil {
		t.Fatal(err)
	}
	var block []string
	marked, inside := false, false
	for _, line := range strings.Split(string(raw), "\n") {
		s := strings.TrimSpace(line)
		switch {
		case s == "<!-- restore-withdrawals -->":
			marked = true
		case marked && !inside && s == "```sql":
			inside = true
		case inside && s == "```":
			marked, inside = false, false
		case inside:
			block = append(block, s)
		}
	}
	var before, after []string
	copied := false
	for _, s := range block {
		switch {
		case strings.HasPrefix(s, `\copy`):
			copied = true
		case s == "BEGIN;" || s == "COMMIT;":
		case copied:
			after = append(after, s)
		default:
			before = append(before, s)
		}
	}
	if !copied || len(after) < 8 {
		t.Fatalf("the runbook has no restore-withdrawals SQL block with a \\copy line: %d lines", len(block))
	}

	// The serving policy of the withdrawals below: under it a withdrawal also makes the erasure of the health data due
	// (D442), and the CSV carries that mark.
	stDue := New(pool)
	stDue.PrivacyPolicyVersion = "2026-12-23"
	type account struct {
		id        uuid.UUID
		consent   int64
		revokedAt time.Time
		dueAt     *time.Time
	}
	// The account of a backup from before its withdrawal, and one that also has a newer, current consent.
	setup := func(again bool) account {
		a := account{id: uuid.New()}
		if _, err := st.EnsureUser(ctx, Identity{ID: a.id}); err != nil {
			t.Fatal(err)
		}
		if err := st.GrantConsent(ctx, a.id, "2026-12-01", nil); err != nil {
			t.Fatal(err)
		}
		if err := stDue.RevokeConsent(ctx, a.id); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT id, revoked_at, erase_due_at FROM consents WHERE user_id=$1`, a.id).Scan(&a.consent, &a.revokedAt, &a.dueAt); err != nil {
			t.Fatal(err)
		}
		if a.dueAt == nil {
			t.Fatal("the withdrawal under the erasing policy made no job")
		}
		// The restore: the backup has the consent without its withdrawal and without its due mark; the two marks of a
		// try and of a finished erasure are set here to prove that the block clears them (the health data of the backup
		// is back, so the erasure has to run again). Then what the withdrawal would have deleted.
		for _, q := range []string{
			`UPDATE consents SET revoked_at=NULL, erase_due_at=NULL, erase_attempted_at=now(), erased_at=now() WHERE id=$2 AND user_id=$1`,
			`INSERT INTO ryft_age_weeks (user_id, week_end, window_from, status, chronological_age, age, delta, confidence, valid_weeks, components, model_version, inputs_digest)
				VALUES ($1,'2026-11-29','2026-08-31','ok',30,29,-1,'high',5,'[]','2026.11.3',decode('00','hex'))`,
			`INSERT INTO coach_decisions(user_id,day,brief,model_version,coaching_version,grant_id)
				SELECT $1,current_date,'{}','test','test',id FROM consents WHERE user_id=$1 ORDER BY id LIMIT 1`,
			`INSERT INTO coach_decision_pending(user_id,day,kind,grant_id)
				SELECT $1,current_date,'row',id FROM consents WHERE user_id=$1 ORDER BY id LIMIT 1`,
			`INSERT INTO coach_guardrail_periods(user_id,claimed_on,seen_on) VALUES ($1,current_date,current_date)`,
			`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'COACH_GUARDRAIL')`,
			`INSERT INTO daily_scores (user_id, day, details) VALUES ($1, current_date, '{"heart_zone_minutes":{"z1":3},"hr_minutes_awake":4,"keep":1}')`,
		} {
			args := []any{a.id}
			if strings.Contains(q, "$2") {
				args = append(args, a.consent)
			}
			if _, err := pool.Exec(ctx, q, args...); err != nil {
				t.Fatalf("%.50s: %v", q, err)
			}
		}
		if again {
			if err := st.GrantConsent(ctx, a.id, "2026-12-17", nil); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	state := func(a account) string {
		return strings.Join([]string{
			fmt.Sprint(count(t, pool, `SELECT consent_rev FROM users WHERE id=$1`, a.id)),
			fmt.Sprint(count(t, pool, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, a.id)),
			fmt.Sprint(count(t, pool, `SELECT count(*) FROM coach_decisions WHERE user_id=$1`, a.id)),
			fmt.Sprint(count(t, pool, `SELECT count(*) FROM coach_decision_pending WHERE user_id=$1`, a.id)),
			fmt.Sprint(count(t, pool, `SELECT count(*) FROM coach_guardrail_periods WHERE user_id=$1`, a.id)),
			fmt.Sprint(count(t, pool, `SELECT count(*) FROM notifications_sent WHERE user_id=$1`, a.id)),
			fmt.Sprint(count(t, pool, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND details ? 'heart_zone_minutes'`, a.id)),
		}, " ")
	}
	reapplied, again := setup(false), setup(true)
	beforeAgain := state(again)
	rev := count(t, pool, `SELECT consent_rev FROM users WHERE id=$1`, reapplied.id)
	// An account whose withdrawal the backup already had, with its erasure still pending: the erasure ran only after the
	// backup. Its row is not reapplied (it is withdrawn already) and keeps its marks, so it comes back pending by itself.
	already := account{id: uuid.New()}
	if _, err := st.EnsureUser(ctx, Identity{ID: already.id}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, already.id, "2026-12-17", nil); err != nil {
		t.Fatal(err)
	}
	if err := stDue.RevokeConsent(ctx, already.id); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id, revoked_at, erase_due_at FROM consents WHERE user_id=$1`, already.id).Scan(&already.consent, &already.revokedAt, &already.dueAt); err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	run := func(lines []string) {
		t.Helper()
		if _, err := tx.Exec(ctx, strings.Join(lines, "\n"), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("the runbook's SQL: %v", err)
		}
	}
	run(before)
	// An account that consented after the backup, in a restored database whose id sequence was rewound: the CSV holds a
	// withdrawal of ANOTHER account with this consent row's id. The block must not withdraw or erase this account.
	victim := account{id: uuid.New()}
	if _, err := st.EnsureUser(ctx, Identity{ID: victim.id}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, victim.id, "2026-12-17", nil); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM consents WHERE user_id=$1`, victim.id).Scan(&victim.consent); err != nil {
		t.Fatal(err)
	}
	for _, a := range []account{reapplied, again, already} { // the CSV of every past withdrawal
		if _, err := tx.Exec(ctx, `INSERT INTO withdrawn_before VALUES ($1,$2,$3,$4)`, a.consent, a.id, a.revokedAt, a.dueAt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO withdrawn_before VALUES ($1,$2,now(),now())`, victim.consent, uuid.New()); err != nil {
		t.Fatal(err)
	}
	run(after)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// Both old consent rows are withdrawn again (the CSV said so); only the account with no current consent after it has
	// its revision moved and loses what a withdrawal deletes.
	for _, a := range []account{reapplied, again} {
		if n := count(t, pool, `SELECT count(*) FROM consents WHERE id=$1 AND revoked_at IS NOT NULL`, a.consent); n != 1 {
			t.Errorf("the consent row %d was not withdrawn again", a.consent)
		}
	}
	if got, want := state(reapplied), fmt.Sprintf("%d 0 0 0 0 0 0", rev+1); got != want {
		t.Errorf("the reapplied account: %q, want %q (revision moved, everything a withdrawal deletes gone)", got, want)
	}
	if n := count(t, pool, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND details->>'keep' = '1'`, reapplied.id); n != 1 {
		t.Error("the day row lost more than the heart-zone keys")
	}
	if got := state(again); got != beforeAgain {
		t.Errorf("an account that consented again was touched: %q, was %q", got, beforeAgain)
	}

	// D442: the reapplied account's erasure is pending again, with the CSV's due time, so the api's tick runs it once the
	// services open. The account that consented again has no job (a current consent and a job together would be refused
	// for good), and the withdrawal the backup already had keeps its own marks and is pending.
	if n := count(t, pool, `SELECT count(*) FROM consents WHERE id=$1 AND erase_due_at = $2 AND erased_at IS NULL AND erase_attempted_at IS NULL`,
		reapplied.consent, reapplied.dueAt); n != 1 {
		t.Errorf("the reapplied account's job is not pending again with the CSV's due time (%d)", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM consents WHERE id=$1 AND erase_due_at IS NULL`, again.consent); n != 1 {
		t.Error("the account that consented again was given a job")
	}
	if n := count(t, pool, `SELECT count(*) FROM consents WHERE id=$1 AND erase_due_at = $2 AND erased_at IS NULL AND revoked_at = $3`,
		already.consent, already.dueAt, already.revokedAt); n != 1 {
		t.Error("the withdrawal the backup already had lost its pending job")
	}
	for _, a := range []account{reapplied, already} {
		if pending, err := hasPendingErasure(ctx, pool, a.id); err != nil || !pending {
			t.Errorf("account %s: pending %v (%v), want a pending erasure", a.id.String()[:8], pending, err)
		}
	}
	if pending, err := hasPendingErasure(ctx, pool, again.id); err != nil || pending {
		t.Errorf("the account that consented again: pending %v (%v)", pending, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM consents WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL AND erase_due_at IS NULL`, victim.consent, victim.id); n != 1 {
		t.Error("a CSV row of another account with the same consent id withdrew or marked this account's consent")
	}
	if pending, err := hasPendingErasure(ctx, pool, victim.id); err != nil || pending {
		t.Errorf("the account with a reused consent id: pending %v (%v)", pending, err)
	}
}
