package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MergeTable is what a merge does to one table: rows moved to the kept account,
// and rows of the merged account dropped because the kept one has the same (its
// row wins).
type MergeTable struct {
	Table   string `json:"table"`
	Moved   int64  `json:"moved"`
	Dropped int64  `json:"dropped"`
	Rule    string `json:"rule"`
}

// MergeResult is the plan (a dry run) or the outcome of a merge.
type MergeResult struct {
	Tables      []MergeTable
	Consent     string     // "copied" (to never decided), "kept" (to has one), "withdrawn" (to withdrew, from's grant not copied, D320) or "none"
	BetaAccess  string     // "copied", "kept" or "none"
	FirstRecord *time.Time // the earliest moved record: where the rescore starts
	ExerciseIDs []uuid.UUID
}

// ErrFromNotFound and ErrToNotFound: one of the two accounts is not there (a
// second merge finds from gone).
var (
	ErrFromNotFound            = errors.New("from not found")
	ErrToNotFound              = errors.New("to not found")
	ErrMergeSourceHasHydration = errors.New("source account has hydration records")
)

// ScoredDays counts an account's scored days (merging the smaller into the larger).
func (s *Store) ScoredDays(ctx context.Context, id uuid.UUID) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM daily_scores WHERE user_id = $1`, id).Scan(&n)
	return n, err
}

// MergeUsers moves everything of from to to, in one transaction (D90): raw data,
// devices and push tokens, Train, the journal, sources, feedback, the codes it redeemed; a consent only
// when to never decided (a withdrawn to stays withdrawn, D319) and beta access only when to has none. from's App Attest keys and challenges are deleted, not moved
// (device credentials of the old account). Where both have the same row (a sample, a
// device id, a session id, a journal day), to's is kept and from's dropped.
// Scores are not moved: the caller rescores to. The real run then erases from in the
// same transaction (eraseUser, as DeleteUser does: tombstone, Apple token and connection
// tokens kept for their revocation, every row), so no write can land on from between the move
// and the erasure (RFT-88, D302); what runs after the commit (Supabase, Apple, the provider
// grants) is the caller's. With dryRun nothing is kept, nothing is erased, and the counts are exact.
//
// Locks, in this order: lockUser then lockApply for both accounts, each pair in uuid-string
// order (two merges may cross); then, for the real run, from's users row and from's rows in
// the tables copied (sessions and their children, journal days and entries) FOR UPDATE. The
// first waits for a sync, a HealthKit write or a fold in flight; the second for an insert
// that references from; the third for a save of an existing session or journal day, which
// locks no users row. A writer that comes later waits for the commit and fails: its row, or
// the row it references, is gone.
//
// Scoring's session pass updates a sessions row and then inserts a workout (a key-share lock on users), the
// reverse of the merge's order, so Postgres can abort one of the two as a deadlock (40P01), usually the
// merge. The transaction is then rolled back whole and run once more: the pass has finished or is waiting
// behind the merge's locks by then. RYFT Plus crosses it the same way: the merge moves from's purchases and
// then its token mappings, a purchase write locks its token's mapping and then the purchase (lockPlusToken), so
// one of the two can be aborted as a deadlock and the retry covers it (RFT-144 Codex r2 CR24).
func (s *Store) MergeUsers(ctx context.Context, from, to uuid.UUID, dryRun bool) (MergeResult, error) {
	namesStatus := namedUse(s.PrivacyPolicyVersion, namesAthleteStatus)
	res, err := s.mergeUsers(ctx, from, to, dryRun, namesStatus)
	if isDeadlock(err) {
		res, err = s.mergeUsers(ctx, from, to, dryRun, namesStatus)
	}
	return res, err
}

// isDeadlock reports whether err is Postgres's deadlock_detected (40P01), at any depth of the wrapping.
func isDeadlock(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "40P01"
}

func (s *Store) mergeUsers(ctx context.Context, from, to uuid.UUID, dryRun bool, namesStatus func(string) bool) (MergeResult, error) {
	var res MergeResult
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	first, second := from, to // lock in one order, as two merges may cross
	if strings.Compare(from.String(), to.String()) > 0 {
		first, second = to, from
	}
	for _, lock := range []string{lockUser, lockApply} {
		for _, id := range []uuid.UUID{first, second} {
			if _, err := tx.Exec(ctx, lock, id); err != nil {
				return res, fmt.Errorf("lock: %w", err)
			}
		}
	}
	for id, missing := range map[uuid.UUID]error{from: ErrFromNotFound, to: ErrToNotFound} {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id).Scan(&ok); err != nil {
			return res, fmt.Errorf("users: %w", err)
		}
		if !ok {
			return res, missing
		}
	}
	// Wait for in-flight hydration writes, including those with consent enforcement off.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, from); err != nil {
		return res, fmt.Errorf("lock users: %w", err)
	}
	if !dryRun {
		if err := lockFromRows(ctx, tx, from); err != nil {
			return res, err
		}
	}
	var hasHydration bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hydration_tags WHERE user_id=$1)
		OR EXISTS (SELECT 1 FROM hydration_logs WHERE user_id=$1)
		OR EXISTS (SELECT 1 FROM hydration_sync_state WHERE user_id=$1)`, from).Scan(&hasHydration); err != nil {
		return res, fmt.Errorf("check source hydration: %w", err)
	}
	if hasHydration {
		return res, ErrMergeSourceHasHydration
	}
	// D442: while either account's erasure after a withdrawal is pending, the merge would move un-erased health data
	// into an account that may consent again. Read under both apply locks, so a runner is not half way. Also with
	// force and in the dry run.
	for _, account := range []uuid.UUID{from, to} {
		pending, err := hasPendingErasure(ctx, tx, account)
		if err != nil {
			return res, fmt.Errorf("check pending erasure: %w", err)
		}
		if pending {
			return res, ErrMergeErasurePending
		}
	}
	// D442: and not into an account that withdrew and had its health data erased and holds no consent now: the merge
	// would fill it again with data that no consent covers. An account that consented again may receive it. Accounts
	// without an automatic erasure keep the merge's rule of D319.
	var targetErased bool
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM consents WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL)
		AND EXISTS (SELECT 1 FROM consents WHERE user_id=$1 AND kind='health_processing' AND erase_due_at IS NOT NULL)`, to).Scan(&targetErased); err != nil {
		return res, fmt.Errorf("check target erasure: %w", err)
	}
	if targetErased {
		return res, ErrMergeTargetErased
	}
	m := merger{ctx: ctx, tx: tx, from: from, to: to}
	if err := m.run(&res, namesStatus, s.CoachDecisionNames); err != nil {
		return res, err
	}
	if dryRun {
		return res, nil
	}
	if err := eraseUser(ctx, tx, from); err != nil {
		return res, fmt.Errorf("erase merged account: %w", err)
	}
	return res, tx.Commit(ctx)
}

// lockFromRows waits for saves of existing sessions or journal days, which can update rows
// without checking a foreign key to users. The caller already holds the users row FOR UPDATE,
// which blocks inserts referencing from. Read Committed lets the merge see both kinds of writes.
func lockFromRows(ctx context.Context, tx pgx.Tx, from uuid.UUID) error {
	// Parents before children, as the saves take them.
	for _, table := range []string{"sessions", "session_exercises", "session_sets", "journal_days", "journal_entries"} {
		quoted, err := quoteTable(table)
		if err != nil {
			return fmt.Errorf("lock %s: %w", table, err)
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM `+quoted+` WHERE user_id = $1 FOR UPDATE`, from); err != nil {
			return fmt.Errorf("lock %s: %w", table, err)
		}
	}
	return nil
}

type merger struct {
	ctx      context.Context
	tx       pgx.Tx
	from, to uuid.UUID
}

// stmt names a statement in an error: its first words.
func stmt(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if len(q) > 70 {
		q = q[:70] + "…"
	}
	return q
}

func (m merger) count(q string, args ...any) (int64, error) {
	var n int64
	if err := m.tx.QueryRow(m.ctx, q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("%s: %w", stmt(q), err)
	}
	return n, nil
}

func (m merger) exec(q string, args ...any) (int64, error) {
	tag, err := m.tx.Exec(m.ctx, q, args...)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", stmt(q), err)
	}
	return tag.RowsAffected(), nil
}

// move updates from's rows to to where keep (a condition on the row s) holds,
// and counts the rest as dropped. table must be in dynamicTables. keep is a
// trusted SQL fragment from code, with $n placeholders; never pass request data.
func (m merger) move(table, keep, rule string) (MergeTable, error) {
	t := MergeTable{Table: table, Rule: rule}
	quoted, err := quoteTable(table)
	if err != nil {
		return t, err
	}
	total, err := m.count(`SELECT count(*) FROM `+quoted+` WHERE user_id = $1`, m.from)
	if err != nil {
		return t, fmt.Errorf("%s: %w", table, err)
	}
	if t.Moved, err = m.exec(`UPDATE `+quoted+` s SET user_id = $2 WHERE s.user_id = $1 AND `+keep, m.from, m.to); err != nil {
		return t, fmt.Errorf("%s: %w", table, err)
	}
	t.Dropped = total - t.Moved
	return t, nil
}

// moveStatusPeriods checks the destination's existing grant before any consent
// is copied. An overlapping destination period wins the entire source period.
func (m merger) moveStatusPeriods(namesStatus func(string) bool) (MergeTable, error) {
	consent, err := currentConsent(m.ctx, m.tx, m.to)
	if err != nil {
		return MergeTable{}, err
	}
	const table = "athlete_status_periods"
	if namesStatus == nil || consent == nil || !namesStatus(consent.PolicyVersion) {
		n, err := m.count(`SELECT count(*) FROM athlete_status_periods WHERE user_id=$1`, m.from)
		return MergeTable{Table: table, Dropped: n, Rule: "destination consent required"}, err
	}
	return m.move(table, `NOT EXISTS (SELECT 1 FROM athlete_status_periods t WHERE t.user_id=$2
		AND (t.until_date IS NULL OR t.until_date >= s.from_date)
		AND (s.until_date IS NULL OR s.until_date >= t.from_date))`, "overlap: destination period kept")
}

// columns lists a table's columns in order, for copies that change user_id.
func (m merger) columns(table string) ([]string, error) {
	if _, err := quoteTable(table); err != nil {
		return nil, err
	}
	// The name stays a bound parameter; regclass parses the quoted public.table form.
	rows, err := m.tx.Query(m.ctx, `SELECT attname::text FROM pg_attribute WHERE attrelid = $1::regclass AND attnum > 0
		AND NOT attisdropped ORDER BY attnum`, pgx.Identifier{"public", table}.Sanitize())
	if err != nil {
		return nil, fmt.Errorf("columns of %s: %w", table, err)
	}
	cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("columns of %s: %w", table, err)
	}
	return cols, nil
}

// copyRows inserts copies of from's rows (where where holds on s) as to's.
// Used where children reference a parent by (user_id, id): a parent's user_id
// cannot change under its children, so both are copied and from's originals go
// with the account. table must be in dynamicTables. where is a trusted SQL
// fragment from code, with $n placeholders; never pass request data.
func (m merger) copyRows(table, where string, args ...any) (int64, error) {
	quoted, err := quoteTable(table)
	if err != nil {
		return 0, err
	}
	cols, err := m.columns(table)
	if err != nil {
		return 0, err
	}
	insert := make([]string, len(cols))
	sel := make([]string, len(cols))
	for k, c := range cols {
		insert[k] = quoteIdent(c)
		sel[k] = "s." + quoteIdent(c)
		if c == "user_id" {
			sel[k] = "$2::uuid"
		}
	}
	return m.exec(`INSERT INTO `+quoted+` (`+strings.Join(insert, ", ")+`) SELECT `+strings.Join(sel, ", ")+
		` FROM `+quoted+` s WHERE s.user_id = $1 AND `+where, append([]any{m.from, m.to}, args...)...)
}

// ids collects one uuid column of from's rows, before a copy changes the picture.
func (m merger) ids(q string) ([]uuid.UUID, error) {
	rows, err := m.tx.Query(m.ctx, q, m.from, m.to)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", stmt(q), err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", stmt(q), err)
	}
	return ids, nil
}

func (m merger) run(res *MergeResult, namesStatus, namesLog func(string) bool) error {
	if err := m.tx.QueryRow(m.ctx, `SELECT min(t) FROM (
		  SELECT min(start_at) AS t FROM samples WHERE user_id = $1
		  UNION ALL SELECT min(start_at) FROM sleep_segments WHERE user_id = $1
		  UNION ALL SELECT min(start_at) FROM workouts WHERE user_id = $1
		  UNION ALL SELECT min(started_at) FROM sessions WHERE user_id = $1) x`, m.from).Scan(&res.FirstRecord); err != nil {
		return fmt.Errorf("first record: %w", err)
	}
	add := func(t MergeTable, err error) error {
		if err == nil {
			res.Tables = append(res.Tables, t)
		}
		return err
	}
	// D336: history is derived. The destination recomputes from its own days.
	ageWeeks, err := m.exec(deleteRyftAgeWeeks, m.from)
	if err != nil {
		return ageStoreError{err}
	}
	res.Tables = append(res.Tables, MergeTable{Table: "ryft_age_weeks", Dropped: ageWeeks, Rule: "derived"})
	if err := m.mergePlus(res); err != nil {
		return err
	}
	// The source's AI choices, recognition work and counters go with its
	// account after the merge has counted them. Account-free spend attempts
	// survive; eraseUser releases only the source's unclaimed reservations.
	for _, table := range []string{
		"ai_consents", "ai_consent_history", "nutrition_recognition_admissions",
		"nutrition_recognition_drafts", "nutrition_recognition_quota", "nutrition_recognition_usage", "nutrition_recognition_memory",
		"nutrition_recognition_correction_contributors",
	} {
		n, err := m.count(`SELECT count(*) FROM `+quoteIdent(table)+` WHERE user_id=$1`, m.from)
		if err != nil {
			return err
		}
		res.Tables = append(res.Tables, MergeTable{Table: table, Dropped: n, Rule: "removed with source account"})
	}
	// Raw data: the same record from both accounts is one record.
	if err := add(m.move("samples", `NOT EXISTS (SELECT 1 FROM samples t WHERE t.user_id = $2 AND t.type = s.type
		AND t.start_at = s.start_at AND t.end_at = s.end_at AND t.source = s.source)
		AND (s.hk_id IS NULL OR NOT EXISTS (SELECT 1 FROM samples t WHERE t.user_id = $2 AND t.hk_id = s.hk_id))`,
		"same type, start, end and source, or the same HealthKit id: to's kept")); err != nil {
		return err
	}
	if err := add(m.move("sleep_segments", `NOT EXISTS (SELECT 1 FROM sleep_segments t WHERE t.user_id = $2 AND t.start_at = s.start_at
		AND t.end_at = s.end_at AND t.stage = s.stage AND t.source = s.source)
		AND (s.hk_id IS NULL OR NOT EXISTS (SELECT 1 FROM sleep_segments t WHERE t.user_id = $2 AND t.hk_id = s.hk_id))`,
		"same start, end, stage and source, or the same HealthKit id: to's kept")); err != nil {
		return err
	}
	// Merge the workout identities before moving live rows. An existing
	// destination row or marker of the same kind wins. An id can be folded
	// first and explicitly deleted later, so preserve both marker kinds.
	for _, table := range []string{"workout_folds", "workout_deletions"} {
		if err := add(m.move(table, `NOT EXISTS (SELECT 1 FROM `+quoteIdent(table)+` t WHERE t.user_id = $2 AND t.id = s.id)
			AND NOT EXISTS (SELECT 1 FROM workouts t WHERE t.user_id = $2 AND t.id = s.id)`,
			"same workout id: destination workout or matching marker kept")); err != nil {
			return err
		}
	}
	ratings, err := m.count(`SELECT count(*) FROM workout_ratings WHERE user_id = $1`, m.from)
	if err != nil {
		return fmt.Errorf("workout_ratings: %w", err)
	}
	if err := add(m.move("workouts", `NOT EXISTS (SELECT 1 FROM workouts t WHERE t.user_id = $2 AND t.id = s.id)
		AND NOT EXISTS (SELECT 1 FROM workout_folds t WHERE t.user_id = $2 AND t.id = s.id)
		AND NOT EXISTS (SELECT 1 FROM workout_deletions t WHERE t.user_id = $2 AND t.id = s.id AND s.source <> 'ryft-session')`,
		"same workout id: destination identity kept")); err != nil {
		return err
	}
	// A rating follows its workout: the foreign key (user_id, workout_id) cascades the move above (ON UPDATE CASCADE,
	// 0065). Ratings of dropped workouts go with the source account.
	left, err := m.count(`SELECT count(*) FROM workout_ratings WHERE user_id = $1`, m.from)
	if err != nil {
		return fmt.Errorf("workout_ratings: %w", err)
	}
	res.Tables = append(res.Tables, MergeTable{Table: "workout_ratings", Moved: ratings - left, Dropped: left,
		Rule: "follow their workout: a workout both have keeps to's rating"})
	// Check-ins: the days to does not have; a day both have keeps to's.
	if err := add(m.move("recovery_checkins", `NOT EXISTS (SELECT 1 FROM recovery_checkins t WHERE t.user_id = $2 AND t.wake_date = s.wake_date)`,
		"same wake day: to's kept")); err != nil {
		return err
	}
	periods, err := m.moveStatusPeriods(namesStatus)
	if err != nil {
		return statusStoreError{err}
	}
	res.Tables = append(res.Tables, periods)
	if err := m.moveCoachLog(res, namesLog); err != nil {
		return statusStoreError{err}
	}

	if err := add(m.move("devices", `NOT EXISTS (SELECT 1 FROM devices t WHERE t.user_id = $2 AND t.id = s.id)`,
		"same device id: to's kept")); err != nil {
		return err
	}
	if err := add(m.move("push_tokens", `NOT EXISTS (SELECT 1 FROM push_tokens t WHERE t.user_id = $2 AND t.device_id = s.device_id)`,
		"same device: to's token kept")); err != nil {
		return err
	}
	if err := m.train(res); err != nil {
		return err
	}
	if err := m.journal(res); err != nil {
		return err
	}
	// Sources: one row per name and kind, the later last_seen.
	n, err := m.exec(`INSERT INTO user_sources (user_id, name, kind, bundle_id, last_seen)
		SELECT $2::uuid, name, kind, bundle_id, last_seen FROM user_sources WHERE user_id = $1
		ON CONFLICT (user_id, name, kind) DO UPDATE SET last_seen = GREATEST(user_sources.last_seen, EXCLUDED.last_seen),
		  bundle_id = COALESCE(user_sources.bundle_id, EXCLUDED.bundle_id)`, m.from, m.to)
	if err != nil {
		return err
	}
	res.Tables = append(res.Tables, MergeTable{Table: "user_sources", Moved: n, Rule: "merged per name and kind, the later last_seen"})
	if err := add(m.move("feedback", "true", "all moved")); err != nil {
		return err
	}
	// Which codes the accounts redeemed: the same code on both is one use of it, to's row kept.
	if err := add(m.move("beta_invite_uses", `NOT EXISTS (SELECT 1 FROM beta_invite_uses t WHERE t.user_id = $2 AND t.code = s.code)`,
		"same code: to's kept")); err != nil {
		return err
	}
	// App Attest (0037, D245): from's keys and open challenges are device credentials of the old
	// account, deleted, never moved. A token minted for from names from and is refused for to; the app
	// attests again under to.
	for _, table := range []string{"app_attest_keys", "app_attest_challenges"} {
		n, err := m.exec(`DELETE FROM `+quoteIdent(table)+` WHERE user_id = $1`, m.from)
		if err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
		res.Tables = append(res.Tables, MergeTable{Table: table, Dropped: n, Rule: "from's device credentials: deleted, never moved"})
	}
	// from's consent is copied only into an account that never decided: no health_processing row and consent_rev 0.
	// An account with an active grant keeps it; one that withdrew (its rows revoked, or a withdrawal with no grant,
	// which moved only consent_rev) stays withdrawn and needs a fresh grant (D319). Beta access follows below: only
	// when to has none.
	var toActive, toAny, fromConsent bool
	var toRev int64
	if err := m.tx.QueryRow(m.ctx, `SELECT
		  EXISTS (SELECT 1 FROM consents WHERE user_id = $2 AND kind = 'health_processing' AND revoked_at IS NULL),
		  EXISTS (SELECT 1 FROM consents WHERE user_id = $2 AND kind = 'health_processing'),
		  EXISTS (SELECT 1 FROM consents WHERE user_id = $1 AND kind = 'health_processing' AND revoked_at IS NULL),
		  (SELECT consent_rev FROM users WHERE id = $2)`,
		m.from, m.to).Scan(&toActive, &toAny, &fromConsent, &toRev); err != nil {
		return fmt.Errorf("consents: %w", err)
	}
	switch {
	case toActive:
		res.Consent = "kept"
	case (toAny || toRev != 0) && fromConsent: // from's grant is held back; without one there is nothing to hold: "none"
		res.Consent = "withdrawn"
	case fromConsent:
		var grantID int64
		var version string
		if err := m.tx.QueryRow(m.ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at, app_version)
			SELECT $2::uuid, kind, policy_version, granted_at, app_version FROM consents
			WHERE user_id = $1 AND kind = 'health_processing' AND revoked_at IS NULL
			ORDER BY granted_at DESC, id DESC LIMIT 1 RETURNING id,policy_version`, m.from, m.to).Scan(&grantID, &version); err != nil {
			return err
		}
		if err := rebindCoachPending(m.ctx, m.tx, m.to, grantID, namesLog(version)); err != nil {
			return err
		}

		// A consent event of to (D319): a grant request that read to before the merge is refused, not recorded.
		if _, err := m.exec(bumpConsentRev, m.to); err != nil {
			return err
		}
		res.Consent = "copied"
	default:
		res.Consent = "none"
	}
	n, err = m.exec(`UPDATE users t SET beta_access_at = f.beta_access_at FROM users f
		WHERE t.id = $2 AND f.id = $1 AND t.beta_access_at IS NULL AND f.beta_access_at IS NOT NULL`, m.from, m.to)
	if err != nil {
		return err
	}
	var toAccess bool
	if err := m.tx.QueryRow(m.ctx, `SELECT beta_access_at IS NOT NULL FROM users WHERE id = $1`, m.to).Scan(&toAccess); err != nil {
		return fmt.Errorf("beta access: %w", err)
	}
	switch {
	case n > 0:
		res.BetaAccess = "copied"
	case toAccess:
		res.BetaAccess = "kept"
	default:
		res.BetaAccess = "none"
	}
	return nil
}

// train moves custom exercises (one of the same slug on to: from's references
// point to to's), custom plans, enrolments (to's active one wins) and sessions.
func (m merger) train(res *MergeResult) error {
	remap, err := m.count(`WITH pair AS (SELECT f.id AS old, t.id AS new FROM exercises f JOIN exercises t
		  ON t.user_id = $2 AND t.slug = f.slug WHERE f.user_id = $1),
		a AS (UPDATE session_exercises s SET exercise_id = pair.new FROM pair WHERE s.user_id = $1 AND s.exercise_id = pair.old RETURNING 1),
		b AS (UPDATE plan_exercises s SET exercise_id = pair.new FROM pair WHERE s.user_id = $1 AND s.exercise_id = pair.old RETURNING 1)
		SELECT count(*) FROM pair`, m.from, m.to)
	if err != nil {
		return fmt.Errorf("exercises: %w", err)
	}
	if _, err := m.exec(`DELETE FROM personal_records WHERE user_id = $1`, m.from); err != nil { // recomputed for to
		return err
	}
	t, err := m.move("exercises", `NOT EXISTS (SELECT 1 FROM exercises t WHERE t.user_id = $2 AND t.slug = s.slug)`,
		"same slug: to's kept, from's sessions and plans point to it")
	if err != nil {
		return err
	}
	t.Dropped = remap
	res.Tables = append(res.Tables, t)
	for _, table := range []string{"plans", "plan_days", "plan_exercises"} {
		t, err := m.move(table, "true", "all moved (custom plans)")
		if err != nil {
			return err
		}
		res.Tables = append(res.Tables, t)
	}
	t, err = m.move("plan_enrollments", `(s.status <> 'active' OR NOT EXISTS (SELECT 1 FROM plan_enrollments t
		WHERE t.user_id = $2 AND t.status = 'active'))`, "to's active enrolment kept")
	if err != nil {
		return err
	}
	res.Tables = append(res.Tables, t)

	// Sessions with their exercises and sets, copied (they reference each other by
	// user): only the sessions to does not have, and exactly their children.
	sessions, err := m.ids(`SELECT s.id FROM sessions s WHERE s.user_id = $1
		AND NOT EXISTS (SELECT 1 FROM sessions t WHERE t.user_id = $2 AND t.id = s.id)`)
	if err != nil {
		return err
	}
	exRows, err := m.ids(`SELECT se.id FROM session_exercises se JOIN sessions s ON s.user_id = se.user_id AND s.id = se.session_id
		WHERE se.user_id = $1 AND NOT EXISTS (SELECT 1 FROM sessions t WHERE t.user_id = $2 AND t.id = s.id)`)
	if err != nil {
		return err
	}
	if res.ExerciseIDs, err = m.ids(`SELECT DISTINCT se.exercise_id FROM session_exercises se JOIN sessions s
		ON s.user_id = se.user_id AND s.id = se.session_id WHERE se.user_id = $1
		AND NOT EXISTS (SELECT 1 FROM sessions t WHERE t.user_id = $2 AND t.id = s.id)`); err != nil {
		return err
	}
	total, err := m.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, m.from)
	if err != nil {
		return err
	}
	moved, err := m.copyRows("sessions", `s.id = ANY($3)`, sessions)
	if err != nil {
		return fmt.Errorf("sessions: %w", err)
	}
	if _, err := m.copyRows("session_exercises", `s.id = ANY($3)`, exRows); err != nil {
		return fmt.Errorf("session_exercises: %w", err)
	}
	if _, err := m.copyRows("session_sets", `s.session_exercise_id = ANY($3)`, exRows); err != nil {
		return fmt.Errorf("session_sets: %w", err)
	}
	res.Tables = append(res.Tables, MergeTable{Table: "sessions", Moved: moved, Dropped: total - moved,
		Rule: "same session id: to's kept (with its exercises and sets)"})
	return nil
}

// journal moves custom behaviors (one of the same slug on to: from's entries
// point to it), choices and days (to's day kept, with its entries).
func (m merger) journal(res *MergeResult) error {
	remap, err := m.count(`WITH pair AS (SELECT f.id AS old, t.id AS new FROM behaviors f JOIN behaviors t
		  ON t.user_id = $2 AND t.slug = f.slug WHERE f.user_id = $1),
		a AS (UPDATE journal_entries s SET behavior_id = pair.new FROM pair WHERE s.user_id = $1 AND s.behavior_id = pair.old RETURNING 1),
		b AS (DELETE FROM user_behaviors s USING pair WHERE s.user_id = $1 AND s.behavior_id = pair.old RETURNING 1)
		SELECT count(*) FROM pair`, m.from, m.to)
	if err != nil {
		return fmt.Errorf("behaviors: %w", err)
	}
	t, err := m.move("behaviors", `NOT EXISTS (SELECT 1 FROM behaviors t WHERE t.user_id = $2 AND t.slug = s.slug)`,
		"same slug: to's kept, from's entries point to it")
	if err != nil {
		return err
	}
	t.Dropped = remap
	res.Tables = append(res.Tables, t)
	if t, err = m.move("user_behaviors", `NOT EXISTS (SELECT 1 FROM user_behaviors t WHERE t.user_id = $2 AND t.behavior_id = s.behavior_id)`,
		"to's choice kept"); err != nil {
		return err
	}
	res.Tables = append(res.Tables, t)
	total, err := m.count(`SELECT count(*) FROM journal_days WHERE user_id = $1`, m.from)
	if err != nil {
		return err
	}
	// The days to does not have, fixed before the copy: a day to already had keeps
	// exactly its own entries.
	var days []time.Time
	rows, err := m.tx.Query(m.ctx, `SELECT s.day FROM journal_days s WHERE s.user_id = $1
		AND NOT EXISTS (SELECT 1 FROM journal_days t WHERE t.user_id = $2 AND t.day = s.day)`, m.from, m.to)
	if err != nil {
		return fmt.Errorf("journal days: %w", err)
	}
	if days, err = pgx.CollectRows(rows, pgx.RowTo[time.Time]); err != nil {
		return fmt.Errorf("journal days: %w", err)
	}
	moved, err := m.copyRows("journal_days", `s.day = ANY($3)`, days)
	if err != nil {
		return fmt.Errorf("journal_days: %w", err)
	}
	if _, err := m.copyRows("journal_entries", `s.day = ANY($3)`, days); err != nil {
		return fmt.Errorf("journal_entries: %w", err)
	}
	res.Tables = append(res.Tables, MergeTable{Table: "journal_days", Moved: moved, Dropped: total - moved,
		Rule: "same day: to's kept, with its entries"})
	return nil
}

func (m merger) mergePlus(res *MergeResult) error {
	if _, err := m.exec(`UPDATE plus_tokens SET own=false WHERE user_id=$1 AND own AND EXISTS
 (SELECT 1 FROM plus_tokens WHERE user_id=$2 AND own)`, m.from, m.to); err != nil {
		return err
	}
	if _, err := m.exec(`WITH live AS (
 SELECT id, row_number() OVER (ORDER BY until_at DESC,(user_id=$2) DESC) AS priority
 FROM plus_grants WHERE user_id IN ($1,$2) AND ended_at IS NULL
 ) UPDATE plus_grants SET ended_at=LEAST(now(),until_at),ended_reason=CASE WHEN until_at<=now() THEN 'expired' ELSE 'merged' END
 WHERE id IN (SELECT id FROM live WHERE priority>1)`, m.from, m.to); err != nil {
		return err
	}
	for _, item := range []struct{ table, sql string }{
		{"plus_purchases", `UPDATE plus_purchases SET user_id=$2 WHERE user_id=$1`},
		{"plus_tokens", `UPDATE plus_tokens SET user_id=$2 WHERE user_id=$1`},
		{"plus_grants", `UPDATE plus_grants SET user_id=$2 WHERE user_id=$1`},
		{"plus_links", `UPDATE plus_links SET user_id=$2 WHERE user_id=$1`},
	} {
		n, err := m.exec(item.sql, m.from, m.to)
		if err != nil {
			return err
		}
		res.Tables = append(res.Tables, MergeTable{Table: item.table, Moved: n, Rule: "purchase records and grant history follow the account"})
	}
	var moved, dropped int64
	if err := m.tx.QueryRow(m.ctx, `WITH source AS (
		DELETE FROM plus_sandbox_testers WHERE user_id=$1 RETURNING reason, added_by, added_at
	), copied AS (
		INSERT INTO plus_sandbox_testers (user_id, reason, added_by, added_at)
		SELECT $2, reason, added_by, added_at FROM source ON CONFLICT (user_id) DO NOTHING RETURNING user_id
	)
	SELECT (SELECT count(*) FROM copied), (SELECT count(*) FROM source) - (SELECT count(*) FROM copied)`,
		m.from, m.to).Scan(&moved, &dropped); err != nil {
		return err
	}
	res.Tables = append(res.Tables, MergeTable{Table: "plus_sandbox_testers", Moved: moved, Dropped: dropped,
		Rule: "tester status follows the account, with the destination entry kept when both are listed"})
	return nil
}

func (m merger) moveCoachLog(result *MergeResult, namesLog func(string) bool) error {
	grant, err := currentConsent(m.ctx, m.tx, m.to)
	if err != nil {
		return err
	}
	total, err := m.count(`SELECT count(*) FROM coach_decisions WHERE user_id=$1`, m.from)
	if err != nil {
		return err
	}
	var moved int64
	if grant != nil && namesLog(grant.PolicyVersion) {
		moved, err = m.exec(`UPDATE coach_decisions d SET user_id=$2,grant_id=$3 WHERE d.user_id=$1
			AND NOT EXISTS (SELECT FROM coach_decisions t WHERE t.user_id=$2 AND t.day=d.day)`, m.from, m.to, grant.ID)
		if err != nil {
			return err
		}
	}
	result.Tables = append(result.Tables, MergeTable{Table: "coach_decisions", Moved: moved, Dropped: total - moved,
		Rule: "destination consent required; same day: destination kept"})
	for _, table := range []string{"coach_decision_pending", "coach_decision_due"} {
		n, err := m.exec("DELETE FROM "+quoteIdent(table)+" WHERE user_id=$1", m.from)
		if err != nil {
			return err
		}
		result.Tables = append(result.Tables, MergeTable{Table: table, Dropped: n, Rule: "source work dropped"})
	}
	// The source's guardrail period is health data of an account that is going away; the destination keeps
	// its own period (D380).
	n, err := m.exec(`DELETE FROM coach_guardrail_periods WHERE user_id=$1`, m.from)
	if err != nil {
		return err
	}
	result.Tables = append(result.Tables, MergeTable{Table: "coach_guardrail_periods", Dropped: n, Rule: "source state dropped"})
	return nil
}
