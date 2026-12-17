package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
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

func TestHealthErasureTableIsWellFormed(t *testing.T) {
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
		if c := ErasureClass(parts[1]); c != ErasureErased && c != ErasureCleared && c != ErasureKept {
			t.Errorf("%s: class %q is none of erased, cleared, kept", parts[0], parts[1])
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

// erasable is what seedErasable adds to seedUser: the pieces the erasure must tell apart.
type erasable struct {
	shared     uuid.UUID // a custom exercise an import and a session logged in the app both use: it stays
	importOnly uuid.UUID // a custom exercise only an import used: it goes
	logged     uuid.UUID // the session logged in the app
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

	// Drinks and stickers: one sticker, three drinks, one of them already a tombstone.
	tag := uuid.New()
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
		// A push for a PR and one for a stale sync say nothing about health: their claims stay.
		`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'PR')`,
		`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'SYNC_STALE')`,
		`INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'ACTIVITY_SCORED:` + uuid.NewString() + `')`,
		// The profile: what is cleared and what stays.
		`UPDATE users SET sex='female', weight_manual_kg=70, weight_manual_at=now(), sleep_base_learned_min=420, sleep_base_learned_at=now(),
			sleep_base_min=420, sleep_base_source='learned', sleep_base_reconciled_model='m', sleep_base_reconciled_outcome='applied',
			age_rebuild_from=current_date, birth_year=1990, goal='health', tz='Europe/Berlin' WHERE id=$1`,
		`INSERT INTO athlete_status_periods (user_id, status, from_date, until_date) VALUES ($1, 'sick', '2026-11-29', '2026-12-03')`,
	} {
		if _, err := pool.Exec(ctx, q, id); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	return out
}

// kept is what the erasure leaves alone, as one comparable text: the account's settings and the kept tables' counts.
func kept(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) string {
	t.Helper()
	var profile string
	if err := pool.QueryRow(context.Background(), `SELECT concat_ws('|', name, email, provider, tz, birth_year, goal, max_hr, max_hr_source,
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
		`SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`,
		`SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1`,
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
	seedErasable(t, root, pool, b)
	if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id,id,kept_id) VALUES ($1,$2,$3)`, a, uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workout_deletions (user_id,id) VALUES ($1,$2)`, a, uuid.New()); err != nil {
		t.Fatal(err)
	}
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
	if _, err := api.EraseHealthData(ctx, a, erasureRecords); !errors.Is(err, ErrConsentActive) {
		t.Fatalf("with a current consent: %v, want ErrConsentActive", err)
	}
	if got := healthRows(t, pool, a); got != beforeRows {
		t.Fatalf("a refused erasure changed rows:\n%s\nwas\n%s", got, beforeRows)
	}
	// An unknown account.
	if _, err := api.EraseHealthData(ctx, uuid.New(), erasureRecords); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown account: %v, want ErrNotFound", err)
	}
	if _, err := api.EraseHealthData(ctx, a, nil); !errors.Is(err, ErrRecordsRule) {
		t.Fatalf("without a records computation: %v", err)
	}

	if err := root.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	// The withdrawal already erased the RYFT Age weeks and the coach's decisions. What an earlier version left, or a
	// writer that raced the withdrawal, is what the erasure still has to remove.
	seedAgeWeek(t, pool, a, "2026-11-22")
	for _, q := range []string{
		`INSERT INTO coach_decisions(user_id,day,brief,model_version,coaching_version,grant_id)
			SELECT $1,current_date,'{}','test','test',id FROM consents WHERE user_id=$1 ORDER BY id DESC LIMIT 1`,
		`INSERT INTO coach_decision_pending(user_id,day,kind,grant_id)
			SELECT $1,current_date,'row',id FROM consents WHERE user_id=$1 ORDER BY id DESC LIMIT 1`,
		`INSERT INTO coach_guardrail_periods(user_id,claimed_on,seen_on) VALUES ($1,current_date,current_date)`,
	} {
		if _, err := pool.Exec(ctx, q, a); err != nil {
			t.Fatal(err)
		}
	}
	beforeKept := kept(t, pool, a) // the withdrawal's own effects are not the erasure's
	otherRows, otherKept := healthRows(t, pool, b), kept(t, pool, b)
	ageRev := count(t, pool, `SELECT age_rev FROM users WHERE id=$1`, a)

	got, err := api.EraseHealthData(ctx, a, erasureRecords)
	if err != nil {
		t.Fatal(err)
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
		"sessions_cleared": 1, "meals": 1, "glucose_samples": 1, "hydration_tags": 1, "hydration_logs": 2, "profile": 1,
		"coaching": 1, "checkins": 1, "status_periods": 1, "ryft_age_weeks": 1, "coach": 4,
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
	var volume *float64
	if err := pool.QueryRow(ctx, `SELECT volume_kg::float8 FROM sessions WHERE user_id=$1 AND id=$2`, a, ids.logged).Scan(&volume); err != nil || volume == nil || *volume != 480 {
		t.Errorf("the logged session's volume: %v (%v)", volume, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM session_sets WHERE user_id=$1`, a); n != 1 {
		t.Errorf("sets left: %d, want the logged session's one", n)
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
	again, err := api.EraseHealthData(ctx, a, erasureRecords)
	if err != nil {
		t.Fatalf("a second erasure: %v", err)
	}
	if again.Total() != 0 {
		t.Errorf("a second erasure counted rows: %v", again)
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
		got, err := st.EraseHealthData(ctx, id, erasureRecords) // no consent was ever granted: nothing holds the erasure back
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

	if err := root.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := api.EraseHealthData(ctx, u, erasureRecords); err != nil {
		t.Fatal(err)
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
	go func() { _, err := st.EraseHealthData(ctx, a, erasureRecords); done <- err }()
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
	go func() { _, err := st.EraseHealthData(ctx, a, erasureRecords); done <- err }()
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
