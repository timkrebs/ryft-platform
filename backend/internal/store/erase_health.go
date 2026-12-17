package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
)

// The operator's erasure of one account's health data after a withdrawal of the health-data consent (privacy policy
// §8, last bullet: the data from Apple Health, what was computed from it, sex and weight, within one month, without
// deleting the account). It runs on request (DELETE /v1/admin/users/{id}/health-data), never by itself: a withdrawal
// alone deletes imported training too late to undo, and the policy says stored data stays until the user asks.

// ErrConsentActive is EraseHealthData's refusal while the account holds a current health-data consent: the user
// withdraws it in the app first.
var ErrConsentActive = errors.New("store: the account holds a current health-data consent")

// ErrRecordsRule is EraseHealthData's wiring error: the caller passed no records computation.
var ErrRecordsRule = errors.New("store: records computation not set")

// ErasureClass is what the erasure does to a table's rows of the account.
type ErasureClass string

const (
	// ErasureErased means the account's rows are deleted.
	ErasureErased ErasureClass = "erased"
	// ErasureCleared means the rows stay and the health columns are set to NULL, are emptied into the tombstone form of
	// the app's own delete (hydration), or are rebuilt from what stays (personal records).
	ErasureCleared ErasureClass = "cleared"
	// ErasureKept means the table is not touched.
	ErasureKept ErasureClass = "kept"
)

// ErasureRule is the decision for one table with a user column.
type ErasureRule struct {
	Class  ErasureClass
	Reason string
}

// HealthErasureClasses classifies every table of the public and nutrition schemas that holds a user column, by
// "schema.table". A test reads the live schema and fails when a table with a user column is missing here
// (TestHealthErasureClassifiesEveryUserTable): a migration that adds one decides, in erasureTable, what the erasure does
// with it, and EraseHealthData does it.
var HealthErasureClasses = parseErasureTable(erasureTable)

// erasureTable is one table per line: schema.table | erased, cleared or kept | the reason. A raw string, so that the
// reasons read as prose.
const erasureTable = `
public.users | cleared | Sex, manual weight with its time, the learned sleep need and its reconciliation, and the RYFT Age rebuild marker are cleared. The account, name, email, sign-in, time zone, birth year, goal, maximum heart rate, notification and import settings stay.
public.devices | kept | Devices stay (decided): the install, its name and last sync time; no health values.
public.push_tokens | kept | Push tokens stay (decided).
public.apple_tokens | kept | Sign-in: the encrypted Sign in with Apple token.
public.app_attest_keys | kept | Sign-in and device check: the account's keys.
public.app_attest_challenges | kept | Device check: short-lived challenges.
public.consents | kept | Consent history is the proof of consent (decided).
public.ai_consents | kept | Per-purpose consent record: proof of consent.
public.ai_consent_history | kept | Per-purpose consent history: proof of consent.
public.feedback | kept | Feedback the user wrote stays (decided).
public.beta_invite_uses | kept | Which invite code the account redeemed: beta access, no health data.
public.smoke_account | kept | The operator's production smoke binding: no health data.
public.admin_accounts | kept | The operator allow-list.
public.admin_audit | kept | Append-only audit of operator actions (D88); it records this erasure with counts only.
public.feature_flags | kept | Operator configuration: allow-lists of account ids.
public.plus_tokens | kept | RYFT Plus stays (decided).
public.plus_purchases | kept | RYFT Plus stays (decided).
public.plus_grants | kept | RYFT Plus stays (decided).
public.plus_links | kept | RYFT Plus stays (decided).
public.plus_sandbox_testers | kept | RYFT Plus stays (decided).
public.samples | erased | Raw heart rate, HRV, sleep vitals, steps and weight from Apple Health or a direct connection.
public.sleep_segments | erased | Sleep stages.
public.workouts | erased | Workouts from Apple Health or a direct connection, and the 'ryft-session' workouts scoring made for logged training (they carry load computed from health data).
public.workout_folds | erased | Folded duplicates of those workouts (HealthKit ids). Needs migration 0116, the api's DELETE.
public.workout_deletions | erased | HealthKit workout ids the user deleted: derived from the erased workouts. A device that syncs again after a new consent may upload them again.
public.workout_ratings | erased | Session ratings (RPE) of those workouts.
public.daily_scores | erased | Recovery, strain, sleep, vitals, heart-zone and RYFT Age day keys.
public.user_sources | erased | Names of the apps and devices the data came from.
public.score_queue | erased | Days queued for scoring.
public.outbox | erased | Events of the account (ingested, scored, session, refresh, inbox), published or not. The Plus events stay.
public.provider_inbox | erased | Provider records (payloads) of direct connections.
public.recovery_checkins | erased | Morning check-ins.
public.athlete_status_periods | erased | Sick, injured or travel periods.
public.ryft_age_weeks | erased | RYFT Age weeks.
public.behaviors | erased | Custom journal behaviors (their names can say anything about health). The built-ins are shared rows and stay.
public.user_behaviors | erased | Which journal behaviors the user tracks: the choice can reveal health. Doubtful: it is also a setting.
public.journal_days | erased | Journal days.
public.journal_entries | erased | Journal answers.
public.coach_decisions | erased | Coach state.
public.coach_decision_pending | erased | Coach state.
public.coach_decision_due | erased | Coach state.
public.coach_guardrail_periods | erased | Coach state.
public.notifications_sent | erased | Claims of the health-derived pushes (morning score, session scored, activity scored, coach guardrail). The claims of PR and sync-stale pushes stay: they say nothing about health.
public.hydration_logs | cleared | Drinks: the contents are cleared into the tombstone form of the app's delete (revision and change_seq advance, so other devices delete them); the tombstones leave with the 90-day prune.
public.hydration_tags | cleared | Hydration stickers: the same tombstone form.
public.hydration_sync_state | kept | The account's change sequence: a counter, advanced by the erasure so that devices see the tombstones.
public.nutrition_recognition_admissions | erased | Photo-log admissions and, by cascade, the drafts left from earlier versions.
public.nutrition_recognition_drafts | erased | Meal-photo drafts (cascade of the admissions).
public.nutrition_recognition_memory | erased | Meal-photo correction memory.
public.nutrition_recognition_correction_contributors | erased | Contributions to the weekly correction counts of open weeks.
public.nutrition_recognition_quota | kept | Daily photo counters: a limit, no content.
public.nutrition_recognition_usage | kept | Monthly model-usage counters for cost: no content.
nutrition.meals | erased | Meals left from earlier versions (the items cascade).
nutrition.meal_items | erased | Meal items (cascade of the meals).
nutrition.glucose_samples | erased | Glucose.
nutrition.user_goal_profiles | erased | The coaching enrolment with its calibration (sweat rate, tissue density). Its feedback, energy states, evaluation logs, wearable nights, weights and activity and the partner link with its queued deliveries cascade, as in the opt-out.
nutrition.coaching_feedback | erased | Cascade of the coaching enrolment.
nutrition.daily_energy_states | erased | Cascade of the coaching enrolment.
nutrition.model_evaluation_logs | erased | Cascade of the coaching enrolment.
nutrition.wearable_links | erased | Cascade of the coaching enrolment. The operator provisions a partner link again after a new consent.
nutrition.wearable_nights | erased | Cascade of the coaching enrolment (the api has no DELETE on the partner tables; the cascade runs as the owner).
nutrition.wearable_weights | erased | Cascade of the coaching enrolment: body mass from a partner wearable.
nutrition.wearable_activity | erased | Cascade of the coaching enrolment.
nutrition.canonical_workouts | erased | Workouts of the coaching enrolment.
nutrition.wearable_sync_cursors | erased | Cursors of the coaching enrolment's HealthKit stream.
nutrition.n2r_profiles | erased | The nutrition-to-recovery profile (body mass, sweat rate, sex).
nutrition.daily_biometric_baselines | erased | Cascade of the nutrition-to-recovery profile.
nutrition.meal_requests | kept | Opaque retry keys of meal saves: no content, and the api cannot delete them (the app's own meal delete keeps them too).
nutrition.goal_revisions | kept | Nutrition targets the user set: a setting, not a measurement; the api has no DELETE grant. Doubtful: they can follow from body data the user typed.
nutrition.foods | kept | The account's own food definitions: user content, no health data.
nutrition.submissions | kept | Moderation of the account's own foods.
nutrition.food_favorites | kept | Favorite foods: preferences.
public.sessions | cleared | Sessions with origin 'import' are deleted (exercises and sets cascade). Sessions logged in the app stay (contract basis); their body weight, muscular load, strain and workout link are cleared. The session volume stays: it is computed from the sets that stay.
public.session_exercises | erased | Of imported sessions only (cascade). Logged sessions keep theirs.
public.session_sets | erased | Of imported sessions only (cascade). Logged sessions keep theirs.
public.plans | erased | Plans with imported_at. The user's own plans and the built-ins stay.
public.plan_days | erased | Of imported plans (cascade).
public.plan_exercises | erased | Of imported plans (cascade).
public.plan_enrollments | erased | Enrolments in an imported plan (cascade). Others stay.
public.exercises | erased | Custom exercises that only the erased imports used. An exercise a remaining session or plan uses stays.
public.personal_records | cleared | Recomputed from the remaining sets with the live recompute (scoring.PersonalRecords) for every exercise an imported session used. The records of an erased exercise are deleted.
public.connections | kept | The link to the provider (status, permissions, policy version, times): not health data, and the user ends it in the app. Doubtful: last_data_at says when a record last arrived.
public.connection_pending | kept | A grant waiting for its confirm: sign-in material.
public.connection_tokens | kept | Sealed provider tokens: sign-in material.
public.connection_states | kept | Open OAuth states: sign-in material.
public.connection_deregistrations | kept | Tokens waiting to end a grant at the provider.
`

// parseErasureTable reads erasureTable. A line it cannot read is left out; TestHealthErasureTableIsWellFormed fails then.
func parseErasureTable(table string) map[string]ErasureRule {
	out := map[string]ErasureRule{}
	for _, line := range strings.Split(table, "\n") {
		parts := strings.SplitN(line, " | ", 3)
		if len(parts) != 3 {
			continue
		}
		out[parts[0]] = ErasureRule{Class: ErasureClass(parts[1]), Reason: parts[2]}
	}
	return out
}

// HealthErasureGroups are the keys of an erasure's counts, in the order the contract documents them.
var HealthErasureGroups = []string{
	"samples", "sleep_segments", "workouts", "workout_folds", "workout_deletions", "workout_ratings", "daily_scores",
	"sources", "scoring_queue", "events", "provider_inbox", "checkins", "status_periods", "ryft_age_weeks",
	"journal_entries", "journal_days", "behaviors", "coach", "notification_claims",
	"hydration_logs", "hydration_tags",
	"meal_photos", "meals", "glucose_samples", "coaching",
	"imported_sessions", "imported_plans", "imported_exercises", "records",
	"profile", "sessions_cleared",
}

// HealthErasure is what one erasure did: rows deleted, emptied or cleared per group of HealthErasureGroups, every
// group present, zero when there was nothing. "records" counts the exercises whose personal records were recomputed
// or removed, "profile" the account row (0 or 1), "sessions_cleared" the logged sessions whose body weight or load
// was cleared.
type HealthErasure map[string]int64

func newHealthErasure() HealthErasure {
	out := make(HealthErasure, len(HealthErasureGroups))
	for _, g := range HealthErasureGroups {
		out[g] = 0
	}
	return out
}

// Total is the sum of every group.
func (e HealthErasure) Total() int64 {
	var n int64
	for _, v := range e {
		n += v
	}
	return n
}

// EraseHealthData erases the health data of one account that has withdrawn its health-data consent, in one
// transaction, and leaves the account. Which table is erased, cleared or kept is HealthErasureClasses.
//
// Locks, in the merge's and DeleteUser's order (D302): lockUser, then lockApply, then the account row, then the rows.
// The consent is read under lockApply: a grant waits for it, so a grant either committed before (ErrConsentActive,
// nothing erased) or waits for the erasure. Every writer of health data holds lockApply and rechecks its grant in the
// transaction that writes (sync, import, a provider record, scoring's day upsert, check-ins, the hydration and
// nutrition writers), so what was in flight either committed before the erasure took the lock (and is erased) or fails
// its recheck afterwards: the withdrawal that this erasure requires is committed.
//
// ErrNotFound for an unknown account, ErrConsentActive while a consent is current. Repeating it erases nothing and
// answers zeros. records recomputes an exercise's personal records from its remaining sets (scoring.PersonalRecords;
// the store cannot import scoring).
func (s *Store) EraseHealthData(ctx context.Context, user uuid.UUID, records func([]LoggedSet, model.Exercise) []model.PR) (HealthErasure, error) {
	if records == nil {
		return nil, ErrRecordsRule
	}
	out, err := s.eraseHealthData(ctx, user, records)
	if isDeadlock(err) {
		out, err = s.eraseHealthData(ctx, user, records)
	}
	return out, err
}

func (s *Store) eraseHealthData(ctx context.Context, user uuid.UUID, records func([]LoggedSet, model.Exercise) []model.PR) (HealthErasure, error) {
	out := newHealthErasure()
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		for _, lock := range []string{lockUser, lockApply} {
			if _, err := tx.Exec(ctx, lock, user); err != nil {
				return err
			}
		}
		var exists bool
		err := tx.QueryRow(ctx, `SELECT true FROM users WHERE id=$1 FOR NO KEY UPDATE`, user).Scan(&exists)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		current, err := currentConsent(ctx, tx, user)
		if err != nil {
			return err
		}
		if current != nil {
			return ErrConsentActive
		}
		if err := setNutritionScope(ctx, tx, user); err != nil {
			return err
		}
		e := eraser{ctx: ctx, tx: tx, user: user, out: out}
		return e.all(records)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// eraser is one erasure's transaction. Every statement takes the account as $1.
type eraser struct {
	ctx  context.Context
	tx   pgx.Tx
	user uuid.UUID
	out  HealthErasure
}

// run executes one statement and adds the rows it touched to group. The error names the group, never the statement's
// values.
func (e eraser) run(group, sql string, args ...any) error {
	tag, err := e.tx.Exec(e.ctx, sql, append([]any{e.user}, args...)...)
	if err != nil {
		return fmt.Errorf("erase %s: %w", group, err)
	}
	e.out[group] += tag.RowsAffected()
	return nil
}

// ids reads one column of uuids.
func (e eraser) ids(group, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := e.tx.Query(e.ctx, sql, append([]any{e.user}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("erase %s: %w", group, err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("erase %s: %w", group, err)
	}
	return ids, nil
}

// step is a plain statement of one group.
type step struct{ group, sql string }

func (e eraser) steps(list []step) error {
	for _, s := range list {
		if err := e.run(s.group, s.sql); err != nil {
			return err
		}
	}
	return nil
}

// all runs the erasure in DeleteUser's relative order of the tables the services share (D302): queues and events,
// journal and check-ins, ratings, the nutrition schema, training, the raw tables, workouts, scores; then the
// hydration tombstones and the account row.
func (e eraser) all(records func([]LoggedSet, model.Exercise) []model.PR) error {
	if err := e.steps([]step{
		{"provider_inbox", `DELETE FROM provider_inbox WHERE user_id=$1`},
		{"sources", `DELETE FROM user_sources WHERE user_id=$1`},
		{"scoring_queue", `DELETE FROM score_queue WHERE user_id=$1`},
		// Everything but Plus's own events: whatever event a later version adds for the account carries days or sessions.
		{"events", `DELETE FROM outbox WHERE user_id=$1 AND routing_key <> '` + events.KeyPlusChanged + `'`},
		// The claims of pushes that said something about the account's health. The PR and sync-stale claims stay.
		{"notification_claims", `DELETE FROM notifications_sent WHERE user_id=$1 AND (category IN ('` + model.NotifyMorningScore + `', '` +
			model.NotifySessionScored + `', '` + model.NotifyActivityScored + `', '` + model.NotifyCoachGuardrail + `')
			OR starts_with(category, '` + model.NotifyActivityScored + `:'))`},
		// Journal: entries before the days and the custom behaviors they name.
		{"journal_entries", `DELETE FROM journal_entries WHERE user_id=$1`},
		{"journal_days", `DELETE FROM journal_days WHERE user_id=$1`},
		{"behaviors", `DELETE FROM user_behaviors WHERE user_id=$1`},
		{"behaviors", `DELETE FROM behaviors WHERE user_id=$1`},
		{"checkins", `DELETE FROM recovery_checkins WHERE user_id=$1`},
		{"status_periods", deleteStatusPeriods},
		{"ryft_age_weeks", deleteRyftAgeWeeks},
		{"workout_ratings", `DELETE FROM workout_ratings WHERE user_id=$1`},
		{"coach", `DELETE FROM coach_decisions WHERE user_id=$1`},
		{"coach", `DELETE FROM coach_decision_pending WHERE user_id=$1`},
		{"coach", `DELETE FROM coach_decision_due WHERE user_id=$1`},
		{"coach", `DELETE FROM coach_guardrail_periods WHERE user_id=$1`},
	}); err != nil {
		return err
	}
	if err := e.nutrition(); err != nil {
		return err
	}
	if err := e.training(records); err != nil {
		return err
	}
	if err := e.steps([]step{
		{"samples", `DELETE FROM samples WHERE user_id=$1`},
		{"sleep_segments", `DELETE FROM sleep_segments WHERE user_id=$1`},
		{"workout_deletions", `DELETE FROM workout_deletions WHERE user_id=$1`},
		{"workout_folds", `DELETE FROM workout_folds WHERE user_id=$1`},
		{"workouts", `DELETE FROM workouts WHERE user_id=$1`},
		{"daily_scores", `DELETE FROM daily_scores WHERE user_id=$1`},
	}); err != nil {
		return err
	}
	if err := e.hydration(); err != nil {
		return err
	}
	return e.profile()
}

// nutrition erases the nutrition schema's health data and the meal-photo drafts of earlier versions. The meal-photo
// eraser (the one a withdrawal runs) comes first: a draft may name the meal it became.
func (e eraser) nutrition() error {
	var photos int64
	if err := e.tx.QueryRow(e.ctx, `SELECT (SELECT count(*) FROM nutrition_recognition_admissions WHERE user_id=$1)
		+ (SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1)`, e.user).Scan(&photos); err != nil {
		return fmt.Errorf("erase meal_photos: %w", err)
	}
	if err := eraseRecognition(e.ctx, e.tx, e.user); err != nil {
		return fmt.Errorf("erase meal_photos: %w", err)
	}
	e.out["meal_photos"] += photos
	return e.steps([]step{
		{"meals", `DELETE FROM nutrition.meals WHERE user_id=$1`},
		{"glucose_samples", `DELETE FROM nutrition.glucose_samples WHERE user_id=$1`},
		// The coaching enrolment, as DeleteCoachingGoal removes it (the opt-out): the canonical workouts first, then the
		// profile, whose cascade takes the feedback, energy states, evaluation logs, wearable rows and the partner link.
		{"coaching", `DELETE FROM nutrition.canonical_workouts WHERE user_id=$1`},
		{"coaching", `DELETE FROM nutrition.wearable_sync_cursors WHERE user_id=$1`},
		{"coaching", `DELETE FROM nutrition.user_goal_profiles WHERE user_id=$1`},
		{"coaching", `DELETE FROM nutrition.n2r_profiles WHERE user_id=$1`},
	})
}

// training erases the imported sessions, the imported plans and the custom exercises only they used, recomputes the
// personal records of every exercise the imports touched from the sets that remain, and clears the body weight and the
// load computed for the sessions logged in the app.
func (e eraser) training(records func([]LoggedSet, model.Exercise) []model.PR) error {
	// What the imports used, read before they go.
	used, err := e.ids("imported_sessions", `SELECT DISTINCT x.exercise_id FROM session_exercises x
		JOIN sessions s ON s.user_id = x.user_id AND s.id = x.session_id WHERE s.user_id=$1 AND s.origin='import'`)
	if err != nil {
		return err
	}
	planned, err := e.ids("imported_plans", `SELECT DISTINCT pe.exercise_id FROM plan_exercises pe
		JOIN plan_days d ON d.id = pe.plan_day_id JOIN plans p ON p.id = d.plan_id WHERE p.user_id=$1 AND p.imported_at IS NOT NULL`)
	if err != nil {
		return err
	}
	if err := e.steps([]step{
		{"imported_sessions", `DELETE FROM sessions WHERE user_id=$1 AND origin='import'`},
		{"imported_plans", `DELETE FROM plans WHERE user_id=$1 AND imported_at IS NOT NULL`},
	}); err != nil {
		return err
	}
	// A custom exercise goes when nothing that stays uses it.
	gone, err := e.ids("imported_exercises", `SELECT x.id FROM exercises x WHERE x.user_id=$1 AND x.id = ANY($2)
		AND NOT EXISTS (SELECT 1 FROM session_exercises s WHERE s.exercise_id = x.id)
		AND NOT EXISTS (SELECT 1 FROM plan_exercises p WHERE p.exercise_id = x.id)`, slices.Concat(used, planned))
	if err != nil {
		return err
	}
	if len(gone) > 0 {
		// The records of an erased exercise go first (their foreign key has no cascade); they count as removed records.
		if _, err := e.tx.Exec(e.ctx, `DELETE FROM personal_records WHERE user_id=$1 AND exercise_id = ANY($2)`, e.user, gone); err != nil {
			return fmt.Errorf("erase records: %w", err)
		}
		if err := e.run("imported_exercises", `DELETE FROM exercises WHERE user_id=$1 AND id = ANY($2)`, gone); err != nil {
			return err
		}
	}
	// The records of the others: the existing recompute (replacePRs over loggedSets), in a stable order.
	remaining := slices.DeleteFunc(slices.Clone(used), func(id uuid.UUID) bool { return slices.Contains(gone, id) })
	slices.SortFunc(remaining, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	visible, err := visibleExercises(e.ctx, e.tx, e.user, remaining)
	if err != nil {
		return fmt.Errorf("erase records: %w", err)
	}
	until := time.Now().Add(24 * time.Hour)
	for _, id := range remaining {
		ex, ok := visible[id]
		if !ok {
			continue
		}
		sets, err := loggedSets(e.ctx, e.tx, e.user, []uuid.UUID{id}, nil, until, uuid.Nil)
		if err != nil {
			return fmt.Errorf("erase records: %w", err)
		}
		if err := replacePRs(e.ctx, e.tx, e.user, id, records(sets, ex)); err != nil {
			return fmt.Errorf("erase records: %w", err)
		}
		e.out["records"]++
	}
	e.out["records"] += int64(len(gone))
	return e.run("sessions_cleared", `UPDATE sessions SET bodyweight_kg=NULL, muscular_trimp=NULL, strain=NULL, workout_id=NULL
		WHERE user_id=$1 AND (bodyweight_kg IS NOT NULL OR muscular_trimp IS NOT NULL OR strain IS NOT NULL OR workout_id IS NOT NULL)`)
}

// hydration empties the account's live drinks and stickers into the tombstone form of the app's own delete
// (DeleteHydrationLog, DeleteHydrationTag): contents NULL, deleted_at set, revision one higher, a new change_seq so the
// change feed hands the tombstone to every device. ryft_api has no physical DELETE there (0104). Every row takes its own
// sequence number (the cursor is the sequence, so they must differ), reserved in one step on the account's state row,
// the row hydrationWrite locks.
func (e eraser) hydration() error {
	var tags, logs int64
	if err := e.tx.QueryRow(e.ctx, `SELECT
		(SELECT count(*) FROM hydration_tags WHERE user_id=$1 AND deleted_at IS NULL),
		(SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND deleted_at IS NULL)`, e.user).Scan(&tags, &logs); err != nil {
		return fmt.Errorf("erase hydration: %w", err)
	}
	if tags+logs == 0 {
		return nil
	}
	var last int64
	if err := e.tx.QueryRow(e.ctx, `UPDATE hydration_sync_state SET last_seq = last_seq + $2 WHERE user_id=$1 RETURNING last_seq`,
		e.user, tags+logs).Scan(&last); err != nil {
		return fmt.Errorf("erase hydration: %w", err)
	}
	base := last - tags - logs
	if err := e.run("hydration_tags", `UPDATE hydration_tags t SET name=NULL, volume_ml=NULL, drink_type=NULL, default_mode=NULL,
		caffeine_mg=NULL, created_at=NULL, updated_at=NULL, deleted_at=statement_timestamp(),
		erased_at=statement_timestamp(), erased_revision=t.revision+1, revision=t.revision+1, change_seq=$2::bigint + s.n
		FROM (SELECT tag_id, row_number() OVER (ORDER BY tag_id) AS n FROM hydration_tags WHERE user_id=$1 AND deleted_at IS NULL) s
		WHERE t.user_id=$1 AND t.tag_id = s.tag_id`, base); err != nil {
		return err
	}
	return e.run("hydration_logs", `UPDATE hydration_logs l SET tag_id=NULL, volume_ml=NULL, drink_type=NULL, caffeine_mg=NULL,
		effective_hydration_ml=NULL, factor_version=NULL, logged_at=NULL, logged_at_offset_minutes=NULL, timezone=NULL,
		local_date=NULL, source=NULL, healthkit_sample_uuid=NULL, create_fingerprint=NULL, created_at=NULL, updated_at=NULL,
		deleted_at=statement_timestamp(), revision=l.revision+1, change_seq=$2::bigint + s.n
		FROM (SELECT client_log_id, row_number() OVER (ORDER BY client_log_id) AS n FROM hydration_logs WHERE user_id=$1 AND deleted_at IS NULL) s
		WHERE l.user_id=$1 AND l.client_log_id = s.client_log_id`, base+tags)
}

// profile clears the health columns of the account row and advances the RYFT Age revision when the weeks or the
// profile changed, so a read from before the erasure cannot save (D348). A learned sleep need goes back to the default
// unless the user set one (ResetLearnedBase's rule).
func (e eraser) profile() error {
	if err := e.run("profile", `UPDATE users SET sex=NULL, weight_manual_kg=NULL, weight_manual_at=NULL,
		sleep_base_learned_min=NULL, sleep_base_learned_at=NULL,
		sleep_base_min = CASE WHEN sleep_base_manual THEN sleep_base_min ELSE $2 END,
		sleep_base_source = CASE WHEN sleep_base_manual THEN 'manual' ELSE 'default' END,
		sleep_base_reconciled_model=NULL, sleep_base_reconciled_outcome=NULL, age_rebuild_from=NULL
		WHERE id=$1 AND (sex IS NOT NULL OR weight_manual_kg IS NOT NULL OR weight_manual_at IS NOT NULL
		  OR sleep_base_learned_min IS NOT NULL OR sleep_base_learned_at IS NOT NULL
		  OR sleep_base_reconciled_model IS NOT NULL OR sleep_base_reconciled_outcome IS NOT NULL OR age_rebuild_from IS NOT NULL)`,
		defaultSleepBase); err != nil {
		return err
	}
	if e.out["profile"] > 0 || e.out["ryft_age_weeks"] > 0 {
		return advanceAgeRevision(e.ctx, e.tx, e.user)
	}
	return nil
}
