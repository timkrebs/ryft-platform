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

// The erasure of one account's health data after a withdrawal of the health-data consent (privacy policy §8, last
// bullet: the data from Apple Health, what was computed from it, sex and weight, without deleting the account). It
// runs two ways. On request, by the operator (DELETE /v1/admin/users/{id}/health-data): the manual path for a user who
// withdrew under a policy that keeps stored data until they ask, or who writes anyway. By itself, as a job on the
// withdrawn consent row (erase_job.go, D442) under a policy that says so (model.ErasesHealthDataOnWithdrawal): the same
// erasure, the same transaction, started by the withdrawal and retried by the api's tick.

// ErrConsentActive is EraseHealthData's refusal while the account holds a current health-data consent: the user
// withdraws it in the app first.
var ErrConsentActive = errors.New("store: the account holds a current health-data consent")

// ErrNoWithdrawal is EraseHealthData's refusal for an account that never withdrew a health-data consent (no revoked
// health_processing row, whether it never consented or consents still): the erasure is the second step after a
// withdrawal, so a wrong account id cannot erase an account that did not ask.
var ErrNoWithdrawal = errors.New("store: the account has not withdrawn a health-data consent")

// ErrRecordsRule is EraseHealthData's wiring error: the caller passed no records computation or maximum-heart-rate estimate.
var ErrRecordsRule = errors.New("store: erasure rules not set")

// errDryRun ends a dry run's transaction: everything was done and counted, nothing is kept.
var errDryRun = errors.New("store: dry run")

// ErasureRules are the two pure computations of the scoring package that the store cannot import: the personal
// records of an exercise from its remaining sets (scoring.PersonalRecords) and the maximum heart rate estimated from
// a birth year in a year (scoring.EstimatedMaxHR), which replaces a manually entered one.
type ErasureRules struct {
	Records func([]LoggedSet, model.Exercise) []model.PR
	MaxHR   func(birthYear, year int) int
}

// ErasureClass is what the erasure does to a table's rows of the account.
type ErasureClass string

const (
	// ErasureErased means the account's rows are deleted.
	ErasureErased ErasureClass = "erased"
	// ErasureCleared means the rows stay and the health columns are set to NULL, are emptied into the tombstone form of
	// the app's own delete (hydration), or are rebuilt from what stays (personal records).
	ErasureCleared ErasureClass = "cleared"
	// ErasurePartial means some of the account's rows are deleted and the others stay as they are, every column
	// (an imported plan goes, the user's own plan stays). The columns are pinned like a cleared table's.
	ErasurePartial ErasureClass = "partial"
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
public.users | cleared | Sex, manual weight with its time, the learned sleep need and its reconciliation, a manually entered maximum heart rate (back to the estimate for the birth year, or the default) and the RYFT Age rebuild marker are cleared. The account, name, email, sign-in, time zone, birth year, goal, a sleep need the user set, notification and import settings and an operator's block (blocked_at, D469) stay.
public.devices | cleared | Devices stay (decided): the install, its name, versions and last sync time. What the last sync carried (last_sync_summary: counts per kind) is cleared.
public.push_tokens | kept | Push tokens stay (decided).
public.apple_tokens | kept | Sign-in: the encrypted Sign in with Apple token.
public.app_attest_keys | kept | Sign-in and device check: the account's keys.
public.app_attest_challenges | kept | Device check: short-lived challenges.
public.consents | kept | Consent history is the proof of consent (decided). The rows also carry the automatic erasure's job marks (erase_due_at, erase_attempted_at, erased_at; D442): the erasure sets erased_at and nothing else.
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
public.outbox | partial | Events of the account (ingested, scored, session, refresh, inbox), published or not. The Plus events stay.
public.scoring_deferred | erased | Scoring events of the account that a maintenance pause or a block held back (D469): the outbox's events, counted with them.
public.maintenance_pauses | kept | Operator configuration (D469): a pause per scope; paused_by_user is the operator who set it, not this account's data.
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
public.notifications_sent | partial | Claims of the health-derived pushes (morning score, session scored, activity scored, coach guardrail). The claims of PR and sync-stale pushes stay: they say nothing about health.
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
nutrition.goal_revisions | erased | Nutrition targets: accepted only under the health consent, like the meals (the owner's rule). Needs migration 0116, the api's DELETE and its row policy.
nutrition.foods | erased | The account's own foods and recipes (written under the same consent); their sources, names, nutrients, portions and classifications cascade. Needs migration 0116, the api's DELETE and its row policy.
nutrition.submissions | erased | Moderation of the account's own foods (cascade of the foods).
nutrition.food_favorites | erased | Favorite foods (written under the same consent).
public.sessions | cleared | Sessions with origin 'import' are deleted (exercises and sets cascade). Sessions logged in the app stay (contract basis); their body weight, muscular load, strain and workout link are cleared. The volume of a logged session with a bodyweight exercise or with a body weight entered is cleared too: it was computed with the body weight, which it would give back. The volume of the others stays: it is computed from the sets that stay. A session whose exercise changed its load type after the session, with no body weight on the session, is not recognised: its volume used the last body weight logged before it.
public.session_exercises | cleared | Of imported sessions the rows are deleted (cascade). Logged sessions keep theirs, with shown_target_kg cleared for a bodyweight exercise or a session with a body weight: the plan target shown there (a share of the e1RM) was computed with the body weight.
public.session_sets | partial | Of imported sessions only (cascade). Logged sessions keep their sets as they are: weight, reps, assistance and time are what the user entered.
public.plans | partial | Plans with imported_at are deleted. The user's own plans and the built-ins stay.
public.plan_days | partial | Of imported plans (cascade). Others stay.
public.plan_exercises | partial | Of imported plans (cascade). Others stay.
public.plan_enrollments | partial | Enrolments in an imported plan (cascade). Others stay.
public.exercises | partial | Custom exercises that only the erased imports used, also one the user made by hand: nothing marks an exercise as imported. An exercise a remaining session or plan uses stays.
public.personal_records | cleared | Recomputed from the remaining sets with the live recompute (scoring.PersonalRecords) for every exercise an imported session used. The records of an erased exercise are deleted. No record holds the body weight: a bodyweight exercise has max_reps and the added load as max_weight, and e1RM and volume records exist for weight exercises only (a test pins that).
public.connections | cleared | The link to the provider stays (status, provider account, permissions, policy version, its own times): not health data, and the user ends it in the app. last_data_at says when health data last arrived through it and is cleared: the contract reads null as nothing stored, which after the erasure is true. Not counted in a group (the answer's groups are the contract's).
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
	"meal_photos", "meals", "glucose_samples", "nutrition_goals", "foods", "food_favorites", "coaching",
	"imported_sessions", "imported_plans", "imported_exercises", "records",
	"profile", "sessions_cleared", "shown_targets_cleared", "device_summaries",
}

// erasureColumns pins, for each table the erasure clears, every column and what happens to it: "cleared" is set to NULL
// (or, for a computed value, recomputed from what stays), "kept" is left as it is. A test compares it with the live
// schema, so a column that a migration adds to one of these tables fails until someone decides here. One table per
// line: schema.table | cleared columns | kept columns.
const erasureColumns = `
public.users | sex, weight_manual_kg, weight_manual_at, sleep_base_learned_min, sleep_base_learned_at, sleep_base_min, sleep_base_source, sleep_base_reconciled_model, sleep_base_reconciled_outcome, age_rebuild_from, max_hr, max_hr_source | id, name, email, provider, tz, created_at, last_seen_at, recompute_requested_at, resync_requested_at, sleep_base_manual, beta_access_at, beta_invite_code, notify_categories, quiet_from, quiet_to, birth_year, import_lease_until, consent_rev, age_rev, recognition_memory_enabled, recognition_memory_revision, goal, goal_detail, blocked_at
public.sessions | bodyweight_kg, muscular_trimp, strain, workout_id, volume_kg | user_id, id, title, started_at, ended_at, status, plan_day_id, notes, device_id, created_at, updated_at, origin, import_source, imported_at
public.session_exercises | shown_target_kg | user_id, id, session_id, exercise_id, plan_exercise_id, position, notes, created_at, updated_at
public.session_sets | | user_id, id, session_exercise_id, set_index, reps, weight_kg, rpe, duration_sec, distance_m, is_warmup, completed_at, updated_at, created_at, assist_kg
public.plans | | id, user_id, slug, name, goal, weeks, days_per_week, description, progression, archived, created_at, updated_at, imported_at, progression_as_shown_from
public.plan_days | | id, plan_id, user_id, week, day_index, name, created_at, updated_at
public.plan_exercises | | id, plan_day_id, user_id, exercise_id, position, sets, reps_min, reps_max, target_kind, target_value, rest_sec, superset_group, notes, created_at, updated_at
public.plan_enrollments | | id, user_id, plan_id, started_at, current_week, current_day_index, status, created_at, updated_at
public.exercises | | id, user_id, slug, name_en, name_de, kind, primary_muscles, secondary_muscles, equipment, load_type, bodyweight_factor, load_factor, is_unilateral, archived, created_at, updated_at
public.outbox | | id, publisher, user_id, routing_key, message_id, reason, payload, created_at, published_at, attempts, last_error, available_at
public.notifications_sent | | user_id, day, category, sent_at, devices
public.devices | last_sync_summary | id, user_id, name, last_sync_at, created_at, app_version, os_version
public.connections | last_data_at | user_id, provider, provider_user_id, status, status_reason, permissions, policy_version, connected_at, status_at, permissions_at
public.personal_records | value, set_id, session_id, achieved_at, created_at, updated_at | user_id, exercise_id, kind
public.hydration_tags | name, volume_ml, drink_type, default_mode, caffeine_mg, created_at, updated_at, deleted_at, revision, change_seq, erased_at, erased_revision | user_id, tag_id
public.hydration_logs | tag_id, volume_ml, drink_type, caffeine_mg, effective_hydration_ml, factor_version, logged_at, logged_at_offset_minutes, timezone, local_date, source, healthkit_sample_uuid, create_fingerprint, created_at, updated_at, deleted_at, revision, change_seq | user_id, client_log_id, unknown_delete
`

// ErasureColumn is what the erasure does with the columns of one cleared table.
type ErasureColumn struct{ Cleared, Kept []string }

// ErasureColumns is erasureColumns, by "schema.table".
var ErasureColumns = parseErasureColumns(erasureColumns)

func parseErasureColumns(table string) map[string]ErasureColumn {
	list := func(s string) []string {
		var out []string
		for _, c := range strings.Split(s, ",") {
			if c = strings.TrimSpace(c); c != "" {
				out = append(out, c)
			}
		}
		return out
	}
	out := map[string]ErasureColumn{}
	for _, line := range strings.Split(table, "\n") {
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			continue
		}
		out[strings.TrimSpace(parts[0])] = ErasureColumn{Cleared: list(parts[1]), Kept: list(parts[2])}
	}
	return out
}

// HealthErasure is what one erasure did: rows deleted, emptied or cleared per group of HealthErasureGroups, every
// group present, zero when there was nothing. "records" counts the exercises whose personal records were recomputed
// or removed, "profile" the account row (0 or 1), "sessions_cleared" the logged sessions whose body weight, load or
// volume was cleared, "shown_targets_cleared" the session exercises whose shown target was cleared,
// "device_summaries" the devices whose last sync summary was cleared.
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
// nothing erased) or waits for the erasure. The writers of health data that the services run hold lockApply and
// recheck their grant in the transaction that writes (sync, import, a provider record, scoring's day upsert and its
// weekly sleep-need estimate, check-ins, the hydration and nutrition writers), so what was in flight either committed
// before the erasure took the lock (and is erased) or fails its recheck afterwards: the withdrawal that this erasure
// requires is committed. A session save and a session completion of the app (SaveSessionUnder, CompleteSessionUnder)
// recheck the grant that admitted them under the apply lock too: they are always stored, but without that grant they
// store no body weight, no load, no workout link and no volume computed with a body weight (D442); with consent not
// enforced they carry no grant and are not stopped. What the user themselves writes without a consent gate (a profile
// PATCH of the maximum heart rate or the sleep need, a journal save, a delete) is theirs and not stopped.
//
// ErrNotFound for an unknown account, ErrConsentActive while a consent is current, ErrNoWithdrawal for an account with
// no revoked health-data consent. Repeating it erases nothing and answers zeros. With dryRun the same checks run and
// the same counts are returned, in a transaction that is rolled back: nothing is written. A real run also marks the
// account's pending erasure jobs done (erased_at, D442), in the same transaction, so the tick does not erase again.
func (s *Store) EraseHealthData(ctx context.Context, user uuid.UUID, rules ErasureRules, dryRun bool) (HealthErasure, error) {
	if rules.Records == nil || rules.MaxHR == nil {
		return nil, ErrRecordsRule
	}
	out, _, err := s.eraseHealthData(ctx, user, rules, dryRun, false)
	if isDeadlock(err) {
		out, _, err = s.eraseHealthData(ctx, user, rules, dryRun, false)
	}
	return out, err
}

// eraseHealthData is the one transaction behind both paths. With job (RunDueHealthErasure) it first looks, under the
// locks, for a pending job of the account and does nothing when there is none (ran false): two runners erase once,
// because the second finds the first one's erased_at. The operator's path (job false) checks the withdrawal instead.
// Both refuse a current consent, and a real run marks the pending jobs done before it commits, so a failure anywhere
// rolls back the erasure and the mark together.
func (s *Store) eraseHealthData(ctx context.Context, user uuid.UUID, rules ErasureRules, dryRun, job bool) (out HealthErasure, ran bool, err error) {
	out = newHealthErasure()
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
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
		if job {
			due, err := hasPendingErasure(ctx, tx, user)
			if err != nil {
				return err
			}
			if !due {
				return nil
			}
		}
		current, err := currentConsent(ctx, tx, user)
		if err != nil {
			return err
		}
		if current != nil {
			return ErrConsentActive
		}
		var withdrawn bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM consents WHERE user_id=$1 AND kind='health_processing'
			AND revoked_at IS NOT NULL)`, user).Scan(&withdrawn); err != nil {
			return err
		}
		if !withdrawn {
			return ErrNoWithdrawal
		}
		if err := setNutritionScope(ctx, tx, user); err != nil {
			return err
		}
		e := eraser{ctx: ctx, tx: tx, user: user, out: out}
		if err := e.all(rules); err != nil {
			return err
		}
		if afterHealthErasureRows != nil {
			if err := afterHealthErasureRows(); err != nil {
				return err
			}
		}
		if dryRun {
			return errDryRun
		}
		if _, err := tx.Exec(ctx, `UPDATE consents SET erased_at = statement_timestamp() WHERE user_id=$1 AND `+pendingErasureWhere, user); err != nil {
			return fmt.Errorf("erase mark done: %w", err)
		}
		ran = true
		return nil
	})
	if dryRun && errors.Is(err, errDryRun) {
		err = nil
	}
	if err != nil {
		return nil, false, err
	}
	return out, ran, nil
}

// afterHealthErasureRows runs in tests inside the erasure's transaction once every row is erased and before the jobs
// are marked done: an error from it must roll back all of it.
var afterHealthErasureRows func() error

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
func (e eraser) all(rules ErasureRules) error {
	if err := e.steps([]step{
		{"provider_inbox", `DELETE FROM provider_inbox WHERE user_id=$1`},
		{"sources", `DELETE FROM user_sources WHERE user_id=$1`},
		{"scoring_queue", `DELETE FROM score_queue WHERE user_id=$1`},
		// Everything but Plus's own events: whatever event a later version adds for the account carries days or sessions.
		{"events", `DELETE FROM outbox WHERE user_id=$1 AND routing_key <> '` + events.KeyPlusChanged + `'`},
		// The scoring events a pause or a block deferred (D469): the same events, held by scoring.
		{"events", `DELETE FROM scoring_deferred WHERE user_id=$1`},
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
	// The links stay; when health data last arrived through them goes with that data (not a group of the answer).
	if _, err := e.tx.Exec(e.ctx, `UPDATE connections SET last_data_at=NULL WHERE user_id=$1 AND last_data_at IS NOT NULL`, e.user); err != nil {
		return fmt.Errorf("erase connections: %w", err)
	}
	if err := e.nutrition(); err != nil {
		return err
	}
	if err := e.training(rules.Records); err != nil {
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
	if err := e.devices(); err != nil {
		return err
	}
	return e.profile(rules)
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
		// Targets, favorites and own foods are accepted only under the same consent as the meals. The foods go after the
		// meals that name them; their sources, names, nutrients, portions and submissions cascade.
		{"nutrition_goals", `DELETE FROM nutrition.goal_revisions WHERE user_id=$1`},
		{"food_favorites", `DELETE FROM nutrition.food_favorites WHERE user_id=$1`},
		{"foods", `DELETE FROM nutrition.foods WHERE owner_user_id=$1`},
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
	// The sessions logged in the app: the body weight and what was computed with it. Stored numbers that use it:
	//   - the volume: a bodyweight exercise counts as body weight × factor (scoring.EffectiveWeight);
	//   - the target the app showed (shown_target_kg): a share of the e1RM, which a bodyweight exercise computes with
	//     the body weight (scoring.BestE1RMs, the plan's pct_1rm target);
	//   - the muscular load and the strain (per-set load against the e1RM), and the workout they were attached to.
	// A session is "tainted" when it has a bodyweight exercise or carries a body weight of its own (an exercise whose load
	// type was changed since the session is thus covered when the session had a weight). Its volume and its shown targets
	// are cleared; the volume of the others is the kept sets' alone and stays. The personal records hold no body weight:
	// a bodyweight exercise keeps max_reps and the added load as max_weight, e1RM and volume records are weight
	// exercises' only (scoring.PersonalRecords), so they need no recompute here. LastBodyweight reads the column cleared
	// below. The shown targets come first: they read the body weight before it goes.
	const tainted = `(s.bodyweight_kg IS NOT NULL OR EXISTS (SELECT 1 FROM session_exercises x JOIN exercises e ON e.id = x.exercise_id
		WHERE x.user_id = s.user_id AND x.session_id = s.id AND e.load_type = 'bodyweight'))`
	if err := e.run("shown_targets_cleared", `UPDATE session_exercises se SET shown_target_kg=NULL
		FROM sessions s, exercises e WHERE se.user_id=$1 AND s.user_id=se.user_id AND s.id=se.session_id AND e.id=se.exercise_id
		AND se.shown_target_kg IS NOT NULL AND (e.load_type='bodyweight' OR s.bodyweight_kg IS NOT NULL)`); err != nil {
		return err
	}
	return e.run("sessions_cleared", `UPDATE sessions s SET bodyweight_kg=NULL, muscular_trimp=NULL, strain=NULL, workout_id=NULL,
		volume_kg = CASE WHEN `+tainted+` THEN NULL ELSE volume_kg END
		WHERE s.user_id=$1 AND (bodyweight_kg IS NOT NULL OR muscular_trimp IS NOT NULL OR strain IS NOT NULL OR workout_id IS NOT NULL
		  OR (volume_kg IS NOT NULL AND `+tainted+`))`)
}

// devices clears what each device's last sync carried (counts per kind).
func (e eraser) devices() error {
	return e.run("device_summaries", `UPDATE devices SET last_sync_summary=NULL WHERE user_id=$1 AND last_sync_summary IS NOT NULL`)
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
func (e eraser) profile(rules ErasureRules) error {
	// A maximum heart rate the user entered goes back to what the birth year gives (the estimate, as a PATCH of
	// max_hr_manual false does), or to the default without one. Its source decides; an estimated or default one stays.
	var birth *int
	if err := e.tx.QueryRow(e.ctx, `SELECT birth_year FROM users WHERE id=$1`, e.user).Scan(&birth); err != nil {
		return fmt.Errorf("erase profile: %w", err)
	}
	maxHR, source := defaultMaxHR, "default"
	if birth != nil {
		maxHR, source = rules.MaxHR(*birth, time.Now().UTC().Year()), "estimated"
	}
	if err := e.run("profile", `UPDATE users SET sex=NULL, weight_manual_kg=NULL, weight_manual_at=NULL,
		sleep_base_learned_min=NULL, sleep_base_learned_at=NULL,
		sleep_base_min = CASE WHEN sleep_base_manual THEN sleep_base_min ELSE $2 END,
		sleep_base_source = CASE WHEN sleep_base_manual THEN 'manual' ELSE 'default' END,
		sleep_base_reconciled_model=NULL, sleep_base_reconciled_outcome=NULL, age_rebuild_from=NULL,
		max_hr = CASE WHEN max_hr_source = 'manual' THEN $3::smallint ELSE max_hr END,
		max_hr_source = CASE WHEN max_hr_source = 'manual' THEN $4::text ELSE max_hr_source END
		WHERE id=$1 AND (sex IS NOT NULL OR weight_manual_kg IS NOT NULL OR weight_manual_at IS NOT NULL
		  OR sleep_base_learned_min IS NOT NULL OR sleep_base_learned_at IS NOT NULL
		  OR sleep_base_reconciled_model IS NOT NULL OR sleep_base_reconciled_outcome IS NOT NULL OR age_rebuild_from IS NOT NULL
		  OR max_hr_source = 'manual')`,
		defaultSleepBase, maxHR, source); err != nil {
		return err
	}
	if e.out["profile"] > 0 || e.out["ryft_age_weeks"] > 0 {
		return advanceAgeRevision(e.ctx, e.tx, e.user)
	}
	return nil
}
