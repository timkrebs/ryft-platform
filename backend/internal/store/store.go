package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/goals"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
)

// Store is a service's handle on the domain tables, bound to that service's
// database role: the role's grants, not this type, decide which methods work in
// which service.
type Store struct {
	pool                 *pgxpool.Pool
	ScoringNow           func() time.Time // local-date clock shared by score computation and its locked write
	rules                ImportRules      // the import's comparisons (WithImportRules)
	PilotPolicy          PilotPolicy
	CoachLogNames        func(string) bool // nil uses model.NamesCoachDecisions
	PrivacyPolicyVersion string            // policy in force for optional health-data uses

	// agePause is the RYFT Age save's pause before its second try; nil draws it (tests pin it).
	agePause func() time.Duration
}

// ErrNotFound is returned by single-row reads when the row does not exist.
var ErrNotFound = errors.New("not found")

// ErrAccountBlocked is returned by the workers' reads of one account (Recipient) when it is blocked (D469).
var ErrAccountBlocked = errors.New("account blocked")

// ErrDeleted is returned by EnsureUser for an account deleted with
// DeleteUser: its tokens stay valid until they expire but must not bring the
// account back.
var ErrDeleted = errors.New("account deleted")

// New is a Store on pool, which the caller opened with db.Open and still owns
// (closing it).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool, ScoringNow: time.Now} }

// Ready pings the database; the services' /readyz calls it.
func (s *Store) Ready(ctx context.Context) error { return s.pool.Ping(ctx) }

// ---- users / devices -------------------------------------------------------

// userColumns' three consent subqueries are currentConsentSQL's selection (newest unrevoked by granted_at, then
// id): the confirmation read (GET /v1/me) and the request's grant, which the rechecks compare by id, see the same
// row as the locked readers, and all three pick the same row. consent_rev is the revision the request read
// (D319): POST /v1/me/consent records only while it is still the account's.
const userColumns = `id, name, email, provider, tz, max_hr, sleep_base_min, sleep_base_source,
	sleep_base_learned_min, sleep_base_learned_at, notify_categories,
	to_char(quiet_from, 'HH24:MI'), to_char(quiet_to, 'HH24:MI'), beta_access_at IS NOT NULL,
	(SELECT c.policy_version FROM consents c WHERE c.user_id = users.id AND c.kind = 'health_processing'
	   AND c.revoked_at IS NULL ORDER BY c.granted_at DESC, c.id DESC LIMIT 1),
	(SELECT c.granted_at FROM consents c WHERE c.user_id = users.id AND c.kind = 'health_processing'
	   AND c.revoked_at IS NULL ORDER BY c.granted_at DESC, c.id DESC LIMIT 1),
	birth_year, max_hr_source, goal, goal_detail, sex, weight_manual_kg::double precision, weight_manual_at,
	(SELECT c.id FROM consents c WHERE c.user_id = users.id AND c.kind = 'health_processing'
	   AND c.revoked_at IS NULL ORDER BY c.granted_at DESC, c.id DESC LIMIT 1),
	consent_rev, blocked_at`

func scanUser(row pgx.Row, extra ...any) (model.User, error) {
	var u model.User
	var cats map[string]bool
	var from, to, consent *string
	var consentAt *time.Time
	var consentID *int64
	err := row.Scan(append([]any{&u.ID, &u.Name, &u.Email, &u.Provider, &u.TZ, &u.MaxHR, &u.SleepBaseMin,
		&u.SleepBaseSource, &u.SleepBaseLearnedMin, &u.SleepBaseLearnedAt, &cats, &from, &to,
		&u.BetaAccess, &consent, &consentAt, &u.BirthYear, &u.MaxHRSource,
		&u.Goal, &u.GoalDetail, &u.Sex, &u.WeightManualKG, &u.WeightManualAt, &consentID, &u.ConsentRev, &u.BlockedAt}, extra...)...)
	u.GoalDetail = goals.Served(u.Goal, u.GoalDetail)
	u.FocusMetrics = goals.Focus(u.GoalDetail)
	u.Notifications = prefsOf(cats, from, to)
	if consent != nil && consentAt != nil && consentID != nil {
		u.Consent = &model.Consent{PolicyVersion: *consent, GrantedAt: consentAt.UTC(), ID: *consentID}
	}
	return u, err
}

// GetUser loads a user and their timezone. ErrNotFound when there is no such user.
func (s *Store) GetUser(ctx context.Context, id uuid.UUID) (model.User, *time.Location, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return u, nil, ErrNotFound
	}
	if err != nil {
		return u, nil, err
	}
	loc, err := time.LoadLocation(u.TZ)
	if err != nil {
		return u, nil, fmt.Errorf("user tz %q: %w", u.TZ, err)
	}
	return u, loc, nil
}

// Identity is what a verified token says about its user.
type Identity struct {
	ID       uuid.UUID
	Email    string // "" = unknown, keeps the stored value
	Provider string
	Name     string
	// MustExist makes EnsureUser a lookup that never inserts. The smoke account's token sets it
	// (D286), so a wrong SMOKE_USER_ID is an error and not a new orphan row.
	MustExist bool
}

// seenEvery bounds how often an active user's row is written (last_seen_at).
const seenEvery = 5 * time.Minute

// EnsureUser returns the caller's user row, creating it on the first request
// (users come from Supabase Auth; there is no sign-up endpoint). The common
// case is a single read; the row is only written when it is missing, its
// last_seen_at is older than seenEvery, or the token carries a new email,
// provider or name. A deleted account is ErrDeleted. With id.MustExist a missing row is
// ErrNotFound and nothing is inserted.
func (s *Store) EnsureUser(ctx context.Context, id Identity) (model.User, error) {
	var lastSeen *time.Time
	u, err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+`, last_seen_at FROM users WHERE id=$1`, id.ID), &lastSeen)
	found := err == nil
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return u, err
	case lastSeen != nil && time.Since(*lastSeen) < seenEvery && !identityChanged(u, id):
		return u, nil
	}
	var out model.User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockUser, id.ID); err != nil {
			return err
		}
		var deleted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_users WHERE id=$1)`, id.ID).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			return ErrDeleted
		}
		// The write returns no row. A RETURNING of userColumns would pair the new row version (what the
		// statement waited for: a withdrawal's consent_rev) with consent subqueries read at the statement's
		// older snapshot (the grant still active): a state that never existed (D319). The read below is a new
		// statement, one snapshot for both, and the write holds the row lock, so nothing commits in between. For an
		// existing row its consent and revision are replaced by the first read's after the commit (D320).
		if id.MustExist {
			tag, err := tx.Exec(ctx, `UPDATE users SET last_seen_at = now() WHERE id=$1`, id.ID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return ErrNotFound
			}
		} else if _, err := tx.Exec(ctx, `INSERT INTO users (id, name, email, provider, last_seen_at)
			VALUES ($1, $2, NULLIF($3,''), NULLIF($4,''), now())
			ON CONFLICT (id) DO UPDATE SET last_seen_at = now(),
			  name     = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE users.name END,
			  email    = COALESCE(EXCLUDED.email, users.email),
			  provider = COALESCE(EXCLUDED.provider, users.provider)`, id.ID, id.Name, id.Email, id.Provider); err != nil {
			return err
		}
		var err error
		out, err = scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1`, id.ID))
		return err
	})
	// The consent and its revision stay the first read's, one snapshot (D320): the refresh may have waited for a
	// withdrawal, and a grant whose precondition is the revision after it would undo a withdrawal the request
	// never saw. A new row has no earlier read; the read above is its first.
	if err == nil && found {
		out.Consent, out.ConsentRev = u.Consent, u.ConsentRev
	}
	return out, err
}

// DeleteUser erases a user: every row they own and the user row, in one
// transaction, leaving only a tombstone (deleted_users) so their still-valid
// tokens cannot recreate the account. Idempotent. The users row is locked
// before any of the account's own rows (after the advisory locks and the Plus
// token mappings and purchases, below): syncs in flight (which hold a key-share
// lock through their foreign keys) finish before the delete, later ones fail
// their foreign-key check.
//
// Locks, in the merge's order (D302): lockUser, then lockApply, then rows. A withdrawal holds lockApply and then
// its consent rows and the users row (the revision), so a delete that locked the users row first and then waited
// for the consent rows would cross it and be aborted as a deadlock (40P01), either side (D319).
//
// RYFT Plus: the delete locks the account's token mappings, then its purchase rows, then the users row. A purchase
// write locks its own token's mapping first (lockPlusToken: recordPlus, StorePlusNotification). Three paths cross
// that order: a bind locks the purchase row and then the latest period's token mapping FOR SHARE (BindPlus,
// BindPlusFor, FinishPlusLink); a purchase write reads the token of a later period, possibly the account's, after
// it locked the purchase (plusOwnership); and a merge moves purchases before tokens. When the token is the deleted
// account's, Postgres aborts one of the two as a deadlock; the delete and the merge then run once more, a purchase
// write or a bind fails and is retried by its caller (Apple's notification, the app, support) (B2 review CR5, CR15,
// Codex r2 CR19, CR24). A token minted for the account after the delete locked its mappings is not searched for;
// the delete removes the mapping, so a purchase stored with it is unbound and its token names nobody.
func (s *Store) DeleteUser(ctx context.Context, id uuid.UUID) error {
	err := s.deleteUser(ctx, id)
	if isDeadlock(err) {
		err = s.deleteUser(ctx, id)
	}
	return err
}

func (s *Store) deleteUser(ctx context.Context, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, lock := range []string{lockUser, lockApply} {
			if _, err := tx.Exec(ctx, lock, id); err != nil {
				return err
			}
		}
		return eraseUser(ctx, tx, id)
	})
}

// eraseUser is DeleteUser's body, in the caller's transaction, which holds lockUser(id) and lockApply(id): the tombstone, the
// lock on the users row, the Apple token and the connection tokens kept for their revocation, and every delete.
// MergeUsers runs it on the account it merged away, so the move and the erasure commit together.
func eraseUser(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `INSERT INTO deleted_users (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, id); err != nil {
		return err
	}
	// Everything Plus holds for the account, and nothing in its place (D362): its token mappings locked first, then
	// its purchases, the unbound ones that carry its tokens, and its tokens on other accounts' periods. Before the
	// users row, so a purchase write binding the account (token, purchase, then the users row through the foreign
	// key) finishes first instead of crossing it. A merge moved the purchases and tokens already.
	if err := erasePlus(ctx, tx, id); err != nil {
		return fmt.Errorf("erase Plus purchases: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, id); err != nil {
		return err
	}
	// An Apple refresh token moves, still encrypted, to the tombstone until
	// Apple confirms its revocation (MarkAppleRevoked).
	if _, err := tx.Exec(ctx, `UPDATE deleted_users d SET apple_token_enc = t.token_enc, apple_revoked_at = NULL
		FROM apple_tokens t WHERE t.user_id = $1 AND d.id = $1`, id); err != nil {
		return fmt.Errorf("keep apple token: %w", err)
	}
	// A connection's tokens move, still sealed, to the deregistration queue until the provider confirms the end of
	// the grant (design 5.5, D257): every live connection, and a grant waiting for its confirm. The queue has no
	// foreign key, so its rows outlive the account; the live-grant rule decides at the attempt whether the provider
	// is called.
	if _, err := tx.Exec(ctx, `INSERT INTO connection_deregistrations (user_id, provider, provider_user_id, reason, access_enc, refresh_enc)
		SELECT c.user_id, c.provider, c.provider_user_id, 'account_deleted', t.access_enc, t.refresh_enc FROM connections c
		JOIN connection_tokens t ON t.user_id = c.user_id AND t.provider = c.provider
		WHERE c.user_id=$1 AND c.status <> 'revoked' AND c.provider_user_id IS NOT NULL
		UNION ALL
		SELECT user_id, provider, provider_user_id, 'account_deleted', access_enc, refresh_enc FROM connection_pending
		WHERE user_id=$1 AND confirmed_at IS NULL AND access_enc IS NOT NULL`, id); err != nil {
		return fmt.Errorf("queue connection tokens: %w", err)
	}
	for _, q := range []string{
		`DELETE FROM apple_tokens WHERE user_id=$1`,
		`DELETE FROM push_tokens WHERE user_id=$1`,
		// App Attest's keys and open challenges (0037, D245); the foreign keys cascade too, for an
		// image from before 0037.
		`DELETE FROM app_attest_challenges WHERE user_id=$1`,
		`DELETE FROM app_attest_keys WHERE user_id=$1`,
		`DELETE FROM consents WHERE user_id=$1`,
		// A code bound to this account's email and the note that may name them go with the account (D159).
		`UPDATE beta_invite_codes SET email = NULL, note = '' WHERE email IS NOT NULL AND code IN (SELECT code FROM beta_invite_uses WHERE user_id=$1)`,
		`DELETE FROM beta_invite_uses WHERE user_id=$1`,
		// Direct connections (0042, D257); the foreign keys cascade too, for an image from before it.
		`DELETE FROM provider_inbox WHERE user_id=$1`,
		`DELETE FROM connection_states WHERE user_id=$1`,
		`DELETE FROM connection_pending WHERE user_id=$1`,
		`DELETE FROM connection_tokens WHERE user_id=$1`,
		`DELETE FROM connections WHERE user_id=$1`,
		`DELETE FROM user_sources WHERE user_id=$1`,
		`DELETE FROM feedback WHERE user_id=$1`,
		`DELETE FROM score_queue WHERE user_id=$1`,
		`DELETE FROM outbox WHERE user_id=$1`,
		`DELETE FROM notifications_sent WHERE user_id=$1`,
		// Journal: entries before the custom behaviors they name.
		`DELETE FROM journal_entries WHERE user_id=$1`,
		`DELETE FROM journal_days WHERE user_id=$1`,
		`DELETE FROM user_behaviors WHERE user_id=$1`,
		`DELETE FROM behaviors WHERE user_id=$1`,
		// Recovery without a watch (0064, 0065, D295): the morning check-ins and the session ratings, the
		// ratings before the workouts they name (the foreign key cascades too).
		`DELETE FROM recovery_checkins WHERE user_id=$1`,
		deleteStatusPeriods,
		deleteRyftAgeWeeks,
		`DELETE FROM workout_ratings WHERE user_id=$1`,
		// Train: sessions cascade to their exercises and sets; plans to
		// their days, exercises and enrolments.
		`DELETE FROM personal_records WHERE user_id=$1`,
		`DELETE FROM sessions WHERE user_id=$1`,
		`DELETE FROM plan_enrollments WHERE user_id=$1`,
		`DELETE FROM plans WHERE user_id=$1`,
		`DELETE FROM exercises WHERE user_id=$1`,
		`DELETE FROM samples WHERE user_id=$1`,
		`DELETE FROM sleep_segments WHERE user_id=$1`,
		`DELETE FROM workout_deletions WHERE user_id=$1`,
		`DELETE FROM workouts WHERE user_id=$1`,
		`DELETE FROM daily_scores WHERE user_id=$1`,
		`DELETE FROM devices WHERE user_id=$1`,
		// The id leaves every flag's allow-list (operator configuration that names the account); the
		// WHERE leaves a repeated deletion with nothing to update. 0038 cleans the lists of earlier deletions.
		// Last but one: the rows are shared by every account, so their locks are held only briefly.
		// Lock by key, in the same order as the recognition dispatch read.
		`WITH allowed AS MATERIALIZED (
			SELECT key FROM feature_flags WHERE $1 = ANY(allow_user_ids) ORDER BY key FOR NO KEY UPDATE
		)
		UPDATE feature_flags f SET allow_user_ids = array_remove(f.allow_user_ids, $1),
		  updated_at = greatest(clock_timestamp(), f.updated_at + interval '1 microsecond')
		FROM allowed a WHERE f.key = a.key`,
		`DELETE FROM outbox WHERE routing_key='plus.changed' AND payload->>'notification_id' IN (
          SELECT n.id::text FROM plus_notifications n JOIN plus_purchases p USING(original_id) WHERE p.user_id=$1)`,
		`DELETE FROM plus_purchases WHERE user_id=$1`,
		`DELETE FROM plus_tokens WHERE user_id=$1`,
		`DELETE FROM plus_grants WHERE user_id=$1`,
		`DELETE FROM plus_links WHERE user_id=$1`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			if q == deleteRyftAgeWeeks {
				return ageStoreError{err}
			}
			if q == deleteStatusPeriods {
				return statusStoreError{err}
			}
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	if err := eraseRecognition(ctx, tx, id); err != nil {
		return fmt.Errorf("erase meal recognition: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id=$1`, id); err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	return nil
}

// SaveAppleToken stores (or replaces) the user's encrypted Sign in with Apple
// refresh token.
func (s *Store) SaveAppleToken(ctx context.Context, userID uuid.UUID, enc []byte) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO apple_tokens (user_id, token_enc) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET token_enc = EXCLUDED.token_enc, created_at = now()`, userID, enc)
	return err
}

// DeletedAppleToken is the encrypted Apple token of a deleted account that
// still has to be revoked; ErrNotFound when there is none (never stored, or
// already revoked).
func (s *Store) DeletedAppleToken(ctx context.Context, id uuid.UUID) ([]byte, error) {
	var enc []byte
	err := s.pool.QueryRow(ctx, `SELECT apple_token_enc FROM deleted_users
		WHERE id=$1 AND apple_token_enc IS NOT NULL AND apple_revoked_at IS NULL`, id).Scan(&enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return enc, err
}

// MarkAppleRevoked drops the token from the tombstone once Apple revoked it.
func (s *Store) MarkAppleRevoked(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE deleted_users SET apple_token_enc = NULL, apple_revoked_at = now() WHERE id=$1`, id)
	return err
}

// PendingAppleRevocations lists deleted accounts whose Apple token is not
// revoked yet, oldest first.
func (s *Store) PendingAppleRevocations(ctx context.Context, limit int) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM deleted_users
		WHERE apple_token_enc IS NOT NULL AND apple_revoked_at IS NULL ORDER BY deleted_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// MarkAuthDeleted records that the Supabase auth user is gone too.
func (s *Store) MarkAuthDeleted(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE deleted_users SET auth_deleted_at = now() WHERE id=$1 AND auth_deleted_at IS NULL`, id)
	return err
}

// PendingAuthDeletions lists deleted accounts whose Supabase auth user has not
// been deleted yet, oldest first.
func (s *Store) PendingAuthDeletions(ctx context.Context, limit int) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM deleted_users WHERE auth_deleted_at IS NULL ORDER BY deleted_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ResurrectedUsers lists deleted accounts that have a user row again, e.g.
// after a database restore from a backup taken before the deletion (with the
// tombstones re-inserted afterwards; see docs/OPERATIONS.md).
func (s *Store) ResurrectedUsers(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id FROM deleted_users d JOIN users u ON u.id = d.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func identityChanged(u model.User, id Identity) bool {
	return (id.Name != "" && id.Name != u.Name) ||
		(id.Email != "" && (u.Email == nil || *u.Email != id.Email)) ||
		(id.Provider != "" && (u.Provider == nil || *u.Provider != id.Provider))
}

// defaultSleepBase and defaultMaxHR are the columns' defaults (migration 0001;
// scoring.DefaultMaxHR).
const (
	defaultSleepBase = 460
	defaultMaxHR     = 190
)

// UpdateUser applies a settings patch and returns the updated row. A
// sleep_base_min makes the baseline manual; sleep_base_manual false goes back
// to the learned estimate, or to the default without one (D67). max_hr works
// the same way with the estimate for the birth year in effect after the patch
// (scoring.EstimatedMaxHR; nil without a birth year): a birth year replaces
// max_hr unless it is manual (D81).
func (s *Store) UpdateUser(ctx context.Context, id uuid.UUID, p model.UserPatch, maxHREstimate *int) (model.User, error) {
	return s.UpdateUserAt(ctx, id, p, maxHREstimate, time.Now(), model.NamesProfileBody)
}

// UpdateUserAt puts a manual weigh-in at the request time and checks the policy for body changes.
func (s *Store) UpdateUserAt(ctx context.Context, id uuid.UUID, p model.UserPatch, maxHREstimate *int, requestTime time.Time, namesProfileBody func(string) bool) (model.User, error) {
	if p.TZ != nil {
		if !model.ValidTZ(*p.TZ) {
			return model.User{}, errors.New("invalid tz: not an IANA time zone name")
		}
	}
	goal, setGoal := p.Goal.Value, p.Goal.Set
	var compatibleDetails []string
	if p.GoalDetail.Set {
		mapped, err := goals.GoalForDetail(p.GoalDetail.Value, goal, setGoal)
		if err != nil {
			return model.User{}, err
		}
		goal, setGoal = mapped, true
	} else if setGoal {
		compatibleDetails = goals.CompatibleDetails(goal)
	}
	manual := p.SleepBaseManual
	if p.SleepBaseMin != nil {
		t := true
		manual = &t
	}
	var measuredAt *time.Time
	if p.WeightKG.Value != nil {
		at := requestTime.UTC().Truncate(time.Second)
		measuredAt = &at
	}
	// D436: evaluate compatibility against the row this UPDATE locks, after any concurrent write.
	update := func(q querier) (model.User, error) {
		u, err := scanUser(q.QueryRow(ctx, `UPDATE users SET
		tz = COALESCE($2, tz),
		birth_year = COALESCE($8::int, birth_year),
		max_hr = CASE
		  WHEN $3::int IS NOT NULL THEN $3::int
		  WHEN $7::boolean THEN max_hr
		  WHEN $7::boolean = false THEN COALESCE($9::int, $10::int)
		  WHEN max_hr_source = 'manual' THEN max_hr
		  WHEN $8::int IS NOT NULL THEN $9::int
		  ELSE max_hr END,
		max_hr_source = CASE
		  WHEN $3::int IS NOT NULL OR $7::boolean THEN 'manual'
		  WHEN $7::boolean = false AND $9::int IS NOT NULL THEN 'estimated'
		  WHEN $7::boolean = false THEN 'default'
		  WHEN max_hr_source = 'manual' THEN 'manual'
		  WHEN $8::int IS NOT NULL THEN 'estimated'
		  ELSE max_hr_source END,
		sleep_base_manual = COALESCE($5, sleep_base_manual),
		sleep_base_min = CASE
		  WHEN $4::int IS NOT NULL THEN $4
		  WHEN $5 = false THEN COALESCE(sleep_base_learned_min, $6)
		  ELSE sleep_base_min END,
		sleep_base_source = CASE
		  WHEN COALESCE($5, sleep_base_manual) THEN 'manual'
		  WHEN $5 = false AND sleep_base_learned_min IS NOT NULL THEN 'learned'
		  WHEN $5 = false THEN 'default'
		  ELSE sleep_base_source END,
		goal = CASE WHEN $11::boolean THEN $12::text ELSE goal END,
		goal_detail = CASE
		  WHEN $19::boolean THEN $20::text
		  WHEN $11::boolean THEN CASE WHEN goal_detail = ANY($21::text[]) THEN goal_detail END
		  ELSE goal_detail END,
		sex = CASE WHEN $13::boolean THEN $14::text ELSE sex END,
		weight_manual_kg = CASE WHEN $15::boolean THEN $16::double precision::numeric ELSE weight_manual_kg END,
		weight_manual_at = CASE WHEN $15::boolean THEN $17::timestamptz ELSE weight_manual_at END,
		recognition_memory_enabled = COALESCE($18, recognition_memory_enabled)
		WHERE id=$1 RETURNING `+userColumns, id, p.TZ, p.MaxHR, p.SleepBaseMin, manual, defaultSleepBase,
			p.MaxHRManual, p.BirthYear, maxHREstimate, defaultMaxHR,
			setGoal, goal, p.Sex.Set, p.Sex.Value, p.WeightKG.Set, p.WeightKG.Value, measuredAt, p.RecognitionMemory.Enabled,
			p.GoalDetail.Set, p.GoalDetail.Value, compatibleDetails))
		if errors.Is(err, pgx.ErrNoRows) {
			return u, ErrNotFound
		}
		return u, err
	}
	// D336: a change of sex, weight or birth year (a clear included) erases the account's RYFT Age weeks in this
	// transaction, so the lock that serializes the patch with the weekly writer and the scoring upsert is taken
	// for every patch that names one of the three.
	touchesAge := p.Sex.Set || p.WeightKG.Set || p.BirthYear != nil
	// The local heart-zone window also depends on the timezone at the write.
	if !touchesAge && p.TZ == nil && p.RecognitionMemory.Enabled == nil {
		return update(s.pool)
	}
	var u model.User
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if p.SetsProfileBody() {
			if err := requireProfileConsent(ctx, tx, id, namesProfileBody); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, lockApply, id); err != nil {
			return err
		}
		var before ageProfile
		if touchesAge {
			profile, err := ageProfileOf(ctx, tx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			before = profile
		}
		var err error
		if u, err = update(tx); err != nil {
			return err
		}
		if p.RecognitionMemory.Enabled != nil && !*p.RecognitionMemory.Enabled {
			if err := eraseRecognitionMemory(ctx, tx, id); err != nil {
				return err
			}
		}
		if !touchesAge {
			return nil
		}
		after, err := ageProfileOf(ctx, tx, id)
		if err != nil {
			return err
		}
		return eraseAgeAfterProfileChange(ctx, tx, id, before, after)
	})
	return u, err
}

// SetLearnedBase stores a new learned estimate and, unless the user set the
// baseline by hand, makes it the baseline in use. changed says whether the
// baseline in use moved (its days then need rescoring).
func (s *Store) SetLearnedBase(ctx context.Context, id uuid.UUID, minutes int) (changed bool, err error) {
	return s.SetLearnedBaseUnder(ctx, id, minutes, nil)
}

// SetLearnedBaseUnder is SetLearnedBase under the account's apply lock, the lock a withdrawal, a grant and the erasure
// of health data take, so a pass that computed the estimate before the erasure cannot write it back after. With a grant
// (the consent that admitted the pass) it also reads the current consent under the lock and, unless that grant is
// still current, writes nothing: ErrConsentChanged. A nil grant (the consent check off) rechecks nothing.
func (s *Store) SetLearnedBaseUnder(ctx context.Context, id uuid.UUID, minutes int, grant *model.Consent) (changed bool, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		changed = false
		if grant != nil {
			current, err := consentUnderLock(ctx, tx, id)
			if err != nil {
				return err
			}
			if !sameGrant(current, grant) {
				return ErrConsentChanged
			}
		} else if _, err := tx.Exec(ctx, lockApply, id); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `WITH old AS (SELECT sleep_base_min FROM users WHERE id=$1 FOR UPDATE)
			UPDATE users u SET sleep_base_learned_min=$2, sleep_base_learned_at=now(),
			  sleep_base_min = CASE WHEN u.sleep_base_manual THEN u.sleep_base_min ELSE $2 END,
			  sleep_base_source = CASE WHEN u.sleep_base_manual THEN 'manual' ELSE 'learned' END
			FROM old WHERE u.id=$1
			RETURNING NOT u.sleep_base_manual AND old.sleep_base_min IS DISTINCT FROM $2`, id, minutes).Scan(&changed)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return changed, err
}

// ResetLearnedBase drops a learned estimate the measured nights cannot confirm
// (scoring.ReconcileLearnedBase, D340): no estimate, and a baseline not set by
// hand goes back to the default. A baseline set by hand stays as it is. changed
// says whether the baseline in use moved. Absolute values, so a repeat changes
// nothing.
func (s *Store) ResetLearnedBase(ctx context.Context, id uuid.UUID) (changed bool, err error) {
	err = s.pool.QueryRow(ctx, `WITH old AS (SELECT sleep_base_min FROM users WHERE id=$1 FOR UPDATE)
		UPDATE users u SET sleep_base_learned_min=NULL, sleep_base_learned_at=NULL,
		  sleep_base_min = CASE WHEN u.sleep_base_manual THEN u.sleep_base_min ELSE $2 END,
		  sleep_base_source = CASE WHEN u.sleep_base_manual THEN 'manual' ELSE 'default' END
		FROM old WHERE u.id=$1
		RETURNING NOT u.sleep_base_manual AND old.sleep_base_min IS DISTINCT FROM $2`, id, defaultSleepBase).Scan(&changed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return changed, err
}

// The outcomes of a sleep-base reconciliation, as users.sleep_base_reconciled_outcome stores them (0095's CHECK).
const (
	BaseApplied      = "applied"      // an estimate, and the base in use moved to it
	BaseKept         = "kept"         // an estimate, and the base in use stayed (the same value, or set by hand)
	BaseInsufficient = "insufficient" // no estimate, and the base in use stayed
	BaseReset        = "reset"        // no estimate, and the base in use went back to the default
)

// SleepBaseReconciled is the account's stored sleep-base reconciliation: the scoring model version it ran for and its
// outcome, both "" before the first (0095).
func (s *Store) SleepBaseReconciled(ctx context.Context, id uuid.UUID) (modelVersion, outcome string, err error) {
	var m, o *string
	err = s.pool.QueryRow(ctx, `SELECT sleep_base_reconciled_model, sleep_base_reconciled_outcome FROM users WHERE id=$1`,
		id).Scan(&m, &o)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil || m == nil || o == nil {
		return "", "", err
	}
	return *m, *o, nil
}

// BaseReconcile is what ReconcileSleepBase decides with.
type BaseReconcile struct {
	// Model is the scoring model version the decision is for (scoring.ModelVersion).
	Model string
	// Grant is the consent that admitted the account, rechecked under lockApply; nil when admission required none
	// (the consent check not on), and then nothing is rechecked.
	Grant *model.Consent
	// Before and Days select the rows the estimate reads: ScoreHistory(Before, Days)'s.
	Before string
	Days   int
	// Estimate is the learner on those rows: a base in minutes, or false when they cannot confirm one.
	Estimate func([]History) (minutes int, ok bool)
}

// ReconcileSleepBase is the rescore's sleep-base decision for r.Model (scoring.ReconcileLearnedBase, D340), in one
// transaction. It takes lockApply (the lock a withdrawal and a grant take) and reads the current consent: unless
// r.Grant, when set, is still the current consent (the comparison UpsertDailyScore makes for its grants), nothing is
// read or written, ErrConsentChanged. Then it locks the users row: a decision already stored for r.Model is returned
// as it is, decided false, and nothing is written. Otherwise it reads the score rows, runs r.Estimate on them, and
// stores, in one statement with the decision: an estimate as SetLearnedBase stores it (BaseApplied when the base in
// use moved, else BaseKept), or no estimate as ResetLearnedBase drops one (BaseReset when the base in use moved, else
// BaseInsufficient). Locks in DeleteUser's order: lockApply, then rows; a withdrawal takes the same two.
func (s *Store) ReconcileSleepBase(ctx context.Context, id uuid.UUID, r BaseReconcile) (outcome string, decided bool, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		outcome, decided = "", false
		current, err := consentUnderLock(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Grant != nil && !sameGrant(current, r.Grant) {
			return ErrConsentChanged
		}
		// The row lock also orders this with the weekly estimate (SetLearnedBaseUnder), which takes lockApply too.
		var m, o *string
		err = tx.QueryRow(ctx, `SELECT sleep_base_reconciled_model, sleep_base_reconciled_outcome FROM users
			WHERE id=$1 FOR NO KEY UPDATE`, id).Scan(&m, &o)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if m != nil && o != nil && *m == r.Model {
			outcome = *o
			return nil
		}
		hist, err := scoreHistory(ctx, tx, id, r.Before, r.Days)
		if err != nil {
			return err
		}
		// SET reads the row before the update, so sleep_base_min in a CASE is the base in use until now.
		if minutes, ok := r.Estimate(hist); ok {
			err = tx.QueryRow(ctx, `UPDATE users SET sleep_base_learned_min=$2, sleep_base_learned_at=now(),
				  sleep_base_min = CASE WHEN sleep_base_manual THEN sleep_base_min ELSE $2 END,
				  sleep_base_source = CASE WHEN sleep_base_manual THEN 'manual' ELSE 'learned' END,
				  sleep_base_reconciled_model = $3,
				  sleep_base_reconciled_outcome = CASE WHEN NOT sleep_base_manual AND sleep_base_min IS DISTINCT FROM $2
				    THEN 'applied' ELSE 'kept' END
				WHERE id=$1 RETURNING sleep_base_reconciled_outcome`, id, minutes, r.Model).Scan(&outcome)
		} else {
			err = tx.QueryRow(ctx, `UPDATE users SET sleep_base_learned_min=NULL, sleep_base_learned_at=NULL,
				  sleep_base_min = CASE WHEN sleep_base_manual THEN sleep_base_min ELSE $2 END,
				  sleep_base_source = CASE WHEN sleep_base_manual THEN 'manual' ELSE 'default' END,
				  sleep_base_reconciled_model = $3,
				  sleep_base_reconciled_outcome = CASE WHEN NOT sleep_base_manual AND sleep_base_min IS DISTINCT FROM $2
				    THEN 'reset' ELSE 'insufficient' END
				WHERE id=$1 RETURNING sleep_base_reconciled_outcome`, id, defaultSleepBase, r.Model).Scan(&outcome)
		}
		decided = err == nil
		return err
	})
	if err != nil {
		return "", false, err
	}
	return outcome, decided, nil
}

// TouchDevice records a sync from a device, with the app and OS version it
// sent (nil keeps the stored one). Device IDs are per install, so one phone
// used by two accounts has a row per account.
func (s *Store) TouchDevice(ctx context.Context, userID, deviceID uuid.UUID, name string, appVersion, osVersion *string) error {
	return touchDevice(ctx, s.pool, userID, deviceID, name, appVersion, osVersion)
}

type sqlExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func touchDevice(ctx context.Context, db sqlExecutor, userID, deviceID uuid.UUID, name string, appVersion, osVersion *string) error {
	_, err := db.Exec(ctx, `INSERT INTO devices (id, user_id, name, last_sync_at, app_version, os_version)
		VALUES ($1,$2,$3,now(),$4,$5)
		ON CONFLICT (user_id, id) DO UPDATE SET last_sync_at = now(),
		  name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE devices.name END,
		  app_version = COALESCE(EXCLUDED.app_version, devices.app_version),
		  os_version = COALESCE(EXCLUDED.os_version, devices.os_version)`,
		deviceID, userID, name, appVersion, osVersion)
	return err
}

// UserIDs lists every user, for a full rescore.
func (s *Store) UserIDs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// SyncAges counts accounts by the age of their newest device sync, for the
// "testers by last sync" panel (ryft_users_by_last_sync): no user ids leave
// the database.
func (s *Store) SyncAges(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT CASE
		    WHEN d.last IS NULL THEN 'never'
		    WHEN d.last > now() - interval '6 hours' THEN 'under_6h'
		    WHEN d.last > now() - interval '24 hours' THEN '6h_to_24h'
		    WHEN d.last > now() - interval '3 days' THEN '1d_to_3d'
		    ELSE 'over_3d' END, count(*)
		FROM users u LEFT JOIN (SELECT user_id, max(last_sync_at) AS last FROM devices GROUP BY user_id) d ON d.user_id = u.id
		GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	out := map[string]int{"under_6h": 0, "6h_to_24h": 0, "1d_to_3d": 0, "over_3d": 0, "never": 0}
	var age string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&age, &n}, func() error {
		out[age] = n
		return nil
	})
	return out, err
}

// ActiveUsers lists users with a device that synced since the given time, blocked accounts left out (D469: the
// timer pass does not score them; their events wait in scoring_deferred).
func (s *Store) ActiveUsers(ctx context.Context, since time.Time) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT d.user_id FROM devices d JOIN users u ON u.id = d.user_id
		WHERE d.last_sync_at >= $1 AND u.blocked_at IS NULL`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// TryRequestRecompute rate-limits recompute requests per user across all api
// replicas: true (and the timestamp recorded) only if the previous request is
// at least minInterval ago.
func (s *Store) TryRequestRecompute(ctx context.Context, userID uuid.UUID, minInterval time.Duration) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET recompute_requested_at = now()
		WHERE id=$1 AND (recompute_requested_at IS NULL OR recompute_requested_at < now() - make_interval(secs => $2))`,
		userID, minInterval.Seconds())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ---- ingest ----------------------------------------------------------------

// vendorOf is the vendor a HealthKit record's bundle id names (connect.VendorOfBundle), or nil: the column that lets
// scoring prefer a direct night over the same vendor's copy through Apple Health (D257). Rows stored before 0042 keep
// NULL; a re-send does not rewrite them.
func vendorOf(bundle *string) *string {
	if bundle == nil {
		return nil
	}
	if v := connect.VendorOfBundle(*bundle); v != "" {
		return &v
	}
	return nil
}

// UpsertSamples stores a sync's samples in one transaction and returns how many
// rows changed. A record that carries its HealthKit id adopts it on the row with the
// same natural key (D144); an identical re-send changes nothing and is not counted.
func (s *Store) UpsertSamples(ctx context.Context, userID uuid.UUID, in []model.Sample) (int, error) {
	return upsertSamples(ctx, userID, in, s.runBatch)
}

type batchRunner func(context.Context, *pgx.Batch) (int, error)

func upsertSamples(ctx context.Context, userID uuid.UUID, in []model.Sample, run batchRunner) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	b := &pgx.Batch{}
	for _, x := range in {
		if x.ID != nil {
			// The record's id is the latest upload's (D-a): the stored row with this natural
			// key adopts it, and the new value (a source re-writing a value under a new UUID
			// and deleting the old one). Not when another row already holds the id.
			b.Queue(`UPDATE samples SET hk_id=$1, value=$7
				WHERE user_id=$2 AND type=$3 AND start_at=$4 AND end_at=$5 AND source=$6
				  AND (hk_id, value) IS DISTINCT FROM ($1::uuid, $7::double precision)
				  AND NOT EXISTS (SELECT 1 FROM samples x WHERE x.user_id=$2 AND x.hk_id=$1 AND x.id <> samples.id)`,
				*x.ID, userID, x.Type, x.Start, x.End, x.Source, x.Value)
			// No conflict target: a clash on either unique index (natural key, or the id of a
			// renamed source) is a duplicate, never an error.
			b.Queue(`INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source, hk_id, vendor)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`,
				userID, x.Type, x.Start, x.End, x.Value, x.Unit, x.Source, *x.ID, vendorOf(x.SourceBundleID))
			continue
		}
		// An identical re-send is neither rewritten nor counted (SyncResponse → ignored.duplicate).
		b.Queue(`INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source, vendor)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (user_id, type, start_at, end_at, source) DO UPDATE SET value = EXCLUDED.value
			WHERE samples.value IS DISTINCT FROM EXCLUDED.value`,
			userID, x.Type, x.Start, x.End, x.Value, x.Unit, x.Source, vendorOf(x.SourceBundleID))
	}
	return run(ctx, b)
}

// UpsertSleep stores a sync's sleep segments in one transaction and returns how many
// rows changed. A duplicate is skipped, never an error; a segment with a HealthKit
// id adopts it on the row with the same natural key (D144).
func (s *Store) UpsertSleep(ctx context.Context, userID uuid.UUID, in []model.SleepSegment) (int, error) {
	return upsertSleep(ctx, userID, in, s.runBatch)
}

func upsertSleep(ctx context.Context, userID uuid.UUID, in []model.SleepSegment, run batchRunner) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	b := &pgx.Batch{}
	for _, x := range in {
		if x.ID != nil {
			b.Queue(`UPDATE sleep_segments SET hk_id=$1
				WHERE user_id=$2 AND start_at=$3 AND end_at=$4 AND stage=$5 AND source=$6
				  AND hk_id IS DISTINCT FROM $1::uuid
				  AND NOT EXISTS (SELECT 1 FROM sleep_segments x WHERE x.user_id=$2 AND x.hk_id=$1 AND x.id <> sleep_segments.id)`,
				*x.ID, userID, x.Start, x.End, x.Stage, x.Source)
			b.Queue(`INSERT INTO sleep_segments (user_id, start_at, end_at, stage, source, hk_id, vendor)
				VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`,
				userID, x.Start, x.End, x.Stage, x.Source, *x.ID, vendorOf(x.SourceBundleID))
			continue
		}
		b.Queue(`INSERT INTO sleep_segments (user_id, start_at, end_at, stage, source, vendor)
			VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			userID, x.Start, x.End, x.Stage, x.Source, vendorOf(x.SourceBundleID))
	}
	return run(ctx, b)
}

// UpsertWorkouts stores workouts under the account apply lock and returns how
// many rows changed. The sync applies the same upsert inside its own transaction.
// A Train workout is never overwritten, and an identical re-send is not counted.
func (s *Store) UpsertWorkouts(ctx context.Context, userID uuid.UUID, in []model.Workout) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	var n int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, userID); err != nil {
			return err
		}
		var err error
		n, err = upsertWorkouts(ctx, userID, in, func(ctx context.Context, batch *pgx.Batch) (int, error) {
			return runBatch(ctx, tx, batch)
		})
		return err
	})
	return n, err
}

func upsertWorkouts(ctx context.Context, userID uuid.UUID, in []model.Workout, run batchRunner) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	// In (start_at, id) order, the order the fold and SetWorkoutDuplicates lock in.
	in = slices.Clone(in)
	slices.SortFunc(in, func(x, y model.Workout) int {
		if c := x.Start.Compare(y.Start); c != 0 {
			return c
		}
		return bytes.Compare(x.ID[:], y.ID[:])
	})
	b := &pgx.Batch{}
	for _, w := range in {
		b.Queue(`INSERT INTO workouts (id, user_id, activity, start_at, end_at, avg_hr, max_hr, energy_kcal, distance_m, source,
			coaching_source_bundle_id,coaching_user_entered,coaching_tz_offset_sec)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (user_id, id) DO UPDATE SET activity=EXCLUDED.activity, start_at=EXCLUDED.start_at, end_at=EXCLUDED.end_at,
			  avg_hr=EXCLUDED.avg_hr, max_hr=EXCLUDED.max_hr, energy_kcal=EXCLUDED.energy_kcal,
			  distance_m=EXCLUDED.distance_m, source=EXCLUDED.source,
			  coaching_source_bundle_id=coalesce(EXCLUDED.coaching_source_bundle_id,workouts.coaching_source_bundle_id),
			  coaching_user_entered=coalesce(EXCLUDED.coaching_user_entered,workouts.coaching_user_entered),
			  coaching_tz_offset_sec=coalesce(EXCLUDED.coaching_tz_offset_sec,workouts.coaching_tz_offset_sec)
			WHERE (workouts.activity, workouts.start_at, workouts.end_at, workouts.avg_hr, workouts.max_hr, workouts.energy_kcal,
			  workouts.distance_m, workouts.source,workouts.coaching_source_bundle_id,workouts.coaching_user_entered,workouts.coaching_tz_offset_sec)
			  IS DISTINCT FROM (EXCLUDED.activity, EXCLUDED.start_at, EXCLUDED.end_at, EXCLUDED.avg_hr, EXCLUDED.max_hr, EXCLUDED.energy_kcal,
			  EXCLUDED.distance_m, EXCLUDED.source,coalesce(EXCLUDED.coaching_source_bundle_id,workouts.coaching_source_bundle_id),
			  coalesce(EXCLUDED.coaching_user_entered,workouts.coaching_user_entered),coalesce(EXCLUDED.coaching_tz_offset_sec,workouts.coaching_tz_offset_sec))
			  AND workouts.source <> $14`,
			w.ID, userID, w.Activity, w.Start, w.End, w.AvgHR, w.MaxHR, w.EnergyKcal, w.DistanceM, w.Source, w.SourceBundleID, w.WasUserEntered, w.TZOffsetSec, model.SessionSource)
	}
	return run(ctx, b)
}

func (s *Store) runBatch(ctx context.Context, b *pgx.Batch) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	n, err := runBatch(ctx, tx, b)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}

func runBatch(ctx context.Context, tx pgx.Tx, b *pgx.Batch) (int, error) {
	res := tx.SendBatch(ctx, b)
	n := 0
	for i := 0; i < b.Len(); i++ {
		tag, err := res.Exec()
		if err != nil {
			_ = res.Close()
			return 0, fmt.Errorf("batch item %d: %w", i, err)
		}
		n += int(tag.RowsAffected())
	}
	if err := res.Close(); err != nil {
		return 0, err
	}
	return n, nil
}

// ---- reads for scoring -----------------------------------------------------

// SamplesBetween returns the user's samples of one type whose start falls in
// [from,to), oldest first: the raw input scoring reads, before any de-duplication
// across sources.
func (s *Store) SamplesBetween(ctx context.Context, userID uuid.UUID, typ string, from, to time.Time) ([]model.Sample, error) {
	rows, err := s.pool.Query(ctx, `SELECT type, start_at, end_at, value, unit, source FROM samples
		WHERE user_id=$1 AND type=$2 AND start_at >= $3 AND start_at < $4 ORDER BY start_at`,
		userID, typ, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Sample, error) {
		var x model.Sample
		err := r.Scan(&x.Type, &x.Start, &x.End, &x.Value, &x.Unit, &x.Source)
		return x, err
	})
}

// SleepEndingBetween returns segments whose end falls in [from,to).
func (s *Store) SleepEndingBetween(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.SleepSegment, error) {
	rows, err := s.pool.Query(ctx, `SELECT start_at, end_at, stage, source FROM sleep_segments
		WHERE user_id=$1 AND end_at >= $2 AND end_at < $3 ORDER BY start_at`, userID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.SleepSegment, error) {
		var x model.SleepSegment
		err := r.Scan(&x.Start, &x.End, &x.Stage, &x.Source)
		return x, err
	})
}

// WorkoutPeakHR is the highest heart-rate sample inside a workout, per local
// day of the workout's start, for workouts starting at or after since (the
// max-hr-observed card). The samples, not the app's max_hr: every source the
// same way, as scoring sees them.
func (s *Store) WorkoutPeakHR(ctx context.Context, userID uuid.UUID, since time.Time, tz string) (map[string]float64, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(w.start_at AT TIME ZONE $3, 'YYYY-MM-DD'), max(s.value)
		FROM workouts w JOIN samples s ON s.user_id = w.user_id AND s.type = 'heart_rate'
		  AND s.start_at >= w.start_at AND s.start_at <= w.end_at
		WHERE w.user_id = $1 AND w.start_at >= $2
		GROUP BY 1`, userID, since, tz)
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	var day string
	var bpm float64
	_, err = pgx.ForEachRow(rows, []any{&day, &bpm}, func() error {
		out[day] = bpm
		return nil
	})
	return out, err
}

// WorkoutsBetween returns every workout starting in [from,to), the hidden duplicates
// included: scoring decides on all of them (compute). What a user is shown, and what a
// session attaches to, is VisibleWorkoutsBetween.
func (s *Store) WorkoutsBetween(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.Workout, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, activity, start_at, end_at, avg_hr, max_hr, energy_kcal, distance_m, source, strain,
		muscular_load, session_id, model_version
		FROM workouts WHERE user_id=$1 AND start_at >= $2 AND start_at < $3 ORDER BY start_at`, userID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Workout, error) {
		var w model.Workout
		err := r.Scan(&w.ID, &w.Activity, &w.Start, &w.End, &w.AvgHR, &w.MaxHR, &w.EnergyKcal, &w.DistanceM, &w.Source, &w.Strain,
			&w.MuscularLoad, &w.SessionID, &w.ModelVersion)
		return w, err
	})
}

// VisibleWorkoutsBetween returns the workouts starting in [from,to) a user sees; see
// ListWorkoutsBetween. Without ratings: scoring and the Train attach read it.
func (s *Store) VisibleWorkoutsBetween(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.Workout, error) {
	return listWorkoutsBetween(ctx, s.pool, userID, from, to, false, false)
}

// ListWorkoutsBetween returns the workouts starting in [from,to). A workout is hidden
// while it names a primary (duplicate_of) that exists and is itself not hidden: a deleted
// primary shows its duplicate at once (until scoring picks a new one), and a ryft-session
// workout is never hidden. Hidden ones are left out, or with includeHidden returned with
// DuplicateOf set. Each visible primary carries AlsoRecordedBy, the distinct sorted sources
// of the duplicates pointing at it. The primary lookup is the primary key; the duplicates
// are read once through workouts_user_start, the range padded by two days. The workouts carry the user's session
// RPE (api only: scoring's role cannot read the value, so it reads VisibleWorkoutsBetween, which has none).
func (s *Store) ListWorkoutsBetween(ctx context.Context, userID uuid.UUID, from, to time.Time, includeHidden bool) ([]model.Workout, error) {
	return listWorkoutsBetween(ctx, s.pool, userID, from, to, includeHidden, true)
}

// RatedWorkoutsBetween is VisibleWorkoutsBetween with each workout's session RPE (api only, D293).
func (s *Store) RatedWorkoutsBetween(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.Workout, error) {
	return listWorkoutsBetween(ctx, s.pool, userID, from, to, false, true)
}

// listWorkoutsBetween reads the range; with ratings, also each workout's rating and its session load. The scoring
// service reads without: its role has no grant on the value.
func listWorkoutsBetween(ctx context.Context, q querier, userID uuid.UUID, from, to time.Time, includeHidden, ratings bool) ([]model.Workout, error) {
	ws, _, err := queryWorkouts(ctx, q, userID, from, to, includeHidden, ratings, false)
	return ws, err
}

// TrainingLoadWorkout is a visible workout with its stored heart-rate load: workouts.trimp as scoring computed it
// (from the samples, or from the average heart rate when it has fewer than two); nil until scored.
type TrainingLoadWorkout struct {
	model.Workout
	TRIMP *float64
}

// TrainingLoadWorkouts is RatedWorkoutsBetween plus each workout's stored trimp, in the same query (api only).
func (s *Store) TrainingLoadWorkouts(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]TrainingLoadWorkout, error) {
	ws, trimps, err := queryWorkouts(ctx, s.pool, userID, from, to, false, true, true)
	if err != nil {
		return nil, err
	}
	out := make([]TrainingLoadWorkout, len(ws))
	for i := range ws {
		out[i] = TrainingLoadWorkout{Workout: ws[i], TRIMP: trimps[i]}
	}
	return out, nil
}

// queryWorkouts is the shared read; trimp adds workouts.trimp as the second result (nil entries otherwise).
// StrainKnown follows scoring's provenance as the coaching read does (strain_measured; a row scored before 0096
// falls back to a positive average heart rate): N2R without a coaching profile reads workouts here, and a measured
// zero is a light session, not an unknown one (D375).
func queryWorkouts(ctx context.Context, q querier, userID uuid.UUID, from, to time.Time, includeHidden, ratings, trimp bool) ([]model.Workout, []*float64, error) {
	stored := `NULL::float8`
	if trimp {
		stored = `w.trimp`
	}
	rating := `NULL::float8`
	if ratings {
		rating = `(SELECT r.session_rpe::float8 FROM workout_ratings r WHERE r.user_id = w.user_id AND r.workout_id = w.id)`
	}
	rows, err := q.Query(ctx, `WITH dups AS (
		  SELECT d.duplicate_of AS id, array_agg(DISTINCT d.source ORDER BY d.source) AS sources
		  FROM workouts d WHERE d.user_id=$1 AND d.duplicate_of IS NOT NULL AND d.source <> '' AND d.source <> $4
		    AND d.start_at >= $2::timestamptz - interval '2 days' AND d.start_at < $3::timestamptz + interval '2 days'
		    AND EXISTS (SELECT 1 FROM workouts p WHERE p.user_id = d.user_id AND p.id = d.duplicate_of AND p.duplicate_of IS NULL)
		  GROUP BY d.duplicate_of),
		  ws AS (
		  SELECT w.user_id,w.id,w.activity,w.start_at,w.end_at,w.avg_hr,w.max_hr,w.energy_kcal,w.distance_m,
		    w.source,w.strain,w.strain_measured,w.muscular_load,w.session_id,w.model_version,w.duplicate_of,w.trimp,
		    (w.duplicate_of IS NOT NULL AND w.source <> $4 AND EXISTS (SELECT 1 FROM workouts p
		      WHERE p.user_id = w.user_id AND p.id = w.duplicate_of AND p.duplicate_of IS NULL)) AS hidden
		  FROM workouts w WHERE w.user_id=$1 AND w.start_at >= $2 AND w.start_at < $3)
		SELECT w.id, w.activity, w.start_at, w.end_at, w.avg_hr, w.max_hr, w.energy_kcal, w.distance_m, w.source, w.strain,
		  w.strain IS NOT NULL AND coalesce(w.strain_measured, coalesce(w.avg_hr,0)>0),
		  w.muscular_load, w.session_id, w.model_version, dups.sources, CASE WHEN w.hidden THEN w.duplicate_of END,
		  `+rating+`, `+stored+`
		FROM ws w LEFT JOIN dups ON dups.id = w.id AND NOT w.hidden
		WHERE $5::bool OR NOT w.hidden
		ORDER BY w.start_at, w.id`, userID, from, to, model.SessionSource, includeHidden)
	if err != nil {
		return nil, nil, err
	}
	var trimps []*float64
	ws, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Workout, error) {
		var w model.Workout
		var rpe, t *float64
		err := r.Scan(&w.ID, &w.Activity, &w.Start, &w.End, &w.AvgHR, &w.MaxHR, &w.EnergyKcal, &w.DistanceM, &w.Source, &w.Strain,
			&w.StrainKnown, &w.MuscularLoad, &w.SessionID, &w.ModelVersion, &w.AlsoRecordedBy, &w.DuplicateOf, &rpe, &t)
		withRating(&w, rpe)
		trimps = append(trimps, t)
		return w, err
	})
	return ws, trimps, err
}

// SetWorkoutDuplicates stores which workouts of a local day are another source's
// duplicate: dups maps a duplicate to its primary. Every other workout of the day gets
// duplicate_of cleared, so a deletion or late heart rate heals on the next scoring. It
// takes the account apply lock before locking workouts in (start_at, id) order. It runs
// as ryft_scoring, which may write duplicate_of (0031) and repoint rating keys (0065).
// A visible primary without a rating can take one from a duplicate. The day is the user's
// local day of the workout's start, as scoring's day window. Newly marked workouts are
// counted in ryft_workouts_folded_total{reason="cross_source"}. A ryft-session workout and
// a self-reference are never marked.
func (s *Store) SetWorkoutDuplicates(ctx context.Context, userID uuid.UUID, day string, dups map[uuid.UUID]uuid.UUID) error {
	ids, primaries := make([]uuid.UUID, 0, len(dups)), make([]uuid.UUID, 0, len(dups))
	for id, p := range dups {
		if id != p {
			ids, primaries = append(ids, id), append(primaries, p)
		}
	}
	marked := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, userID); err != nil {
			return fmt.Errorf("lock account for duplicates: %w", err)
		}
		// Lock changed rows and possible rating destinations before touching any ratings.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM (SELECT id FROM workouts WHERE user_id=$1
			  AND (id = ANY($3) OR id = ANY($4) OR (duplicate_of IS NOT NULL
			    AND start_at >= $2::text::date - 2 AND start_at < $2::text::date + 3
			    AND (start_at AT TIME ZONE (SELECT tz FROM users WHERE id=$1))::date = $2::text::date))
			ORDER BY start_at, id FOR UPDATE) l`, userID, day, ids, primaries); err != nil {
			return fmt.Errorf("lock duplicates: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE workouts SET duplicate_of = NULL
			WHERE user_id=$1 AND duplicate_of IS NOT NULL AND NOT (id = ANY($3))
			  AND start_at >= $2::text::date - 2 AND start_at < $2::text::date + 3
			  AND (start_at AT TIME ZONE (SELECT tz FROM users WHERE id=$1))::date = $2::text::date`, userID, day, ids); err != nil {
			return fmt.Errorf("clear duplicates: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE workouts w SET duplicate_of = t.p
			FROM unnest($2::uuid[], $3::uuid[]) AS t(id, p)
			WHERE w.user_id=$1 AND w.id = t.id AND w.source <> $4 AND w.duplicate_of IS DISTINCT FROM t.p`,
			userID, ids, primaries, model.SessionSource)
		if err != nil {
			return fmt.Errorf("set duplicates: %w", err)
		}
		marked = int(tag.RowsAffected())
		if _, err := tx.Exec(ctx, moveDuplicateRatingsSQL, userID, ids, model.SessionSource); err != nil {
			return fmt.Errorf("move duplicate ratings: %w", err)
		}
		return nil
	})
	if err == nil && marked > 0 {
		metrics.WorkoutsFolded.WithLabelValues("cross_source").Add(float64(marked))
	}
	return err
}

// WorkoutLoad is a workout's part of a daily score write, including a previous day's crossing workout.
type WorkoutLoad struct {
	ID            uuid.UUID
	Strain, TRIMP float64
	Zones         [5]float64
	Measured      bool
}

// setWorkoutLoad shares the daily row's transaction and grant check (D432).
func setWorkoutLoad(ctx context.Context, tx pgx.Tx, user uuid.UUID, load WorkoutLoad, version *string) error {
	z, err := json.Marshal(roundZones(load.Zones[:]))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE workouts SET strain=$3, trimp=$4, zone_minutes=$5, model_version=$6, strain_measured=$7 WHERE user_id=$1 AND id=$2`,
		user, load.ID, load.Strain, math.Round(load.TRIMP*10)/10, string(z), version, load.Measured)
	return err
}

// WorkoutRow is a workout with the load scoring attached to it. ZoneMinutes and
// TRIMP are nil until the workout's day has been scored.
type WorkoutRow struct {
	model.Workout
	ZoneMinutes []float64
	TRIMP       *float64
}

// Workout returns one of the user's workouts with the load scoring attached, and
// the sources of its duplicates in AlsoRecordedBy. ErrNotFound when the id is not
// the user's, whoever else holds it.
func (s *Store) Workout(ctx context.Context, userID, id uuid.UUID) (WorkoutRow, error) {
	var w WorkoutRow
	var zones []byte
	var rpe *float64
	err := s.pool.QueryRow(ctx, `SELECT id, activity, start_at, end_at, avg_hr, max_hr, energy_kcal, distance_m,
		source, strain, zone_minutes, trimp, muscular_load, session_id, model_version,
		(SELECT array_agg(DISTINCT d.source ORDER BY d.source) FROM workouts d
		  WHERE d.user_id = workouts.user_id AND d.duplicate_of = workouts.id AND d.source <> ''
		    AND d.source <> $3
		    AND d.start_at >= workouts.start_at - interval '2 days' AND d.start_at < workouts.start_at + interval '2 days'
		    AND EXISTS (SELECT 1 FROM workouts p WHERE p.user_id = d.user_id AND p.id = d.duplicate_of AND p.duplicate_of IS NULL)),
		(SELECT r.session_rpe::float8 FROM workout_ratings r WHERE r.user_id = workouts.user_id AND r.workout_id = workouts.id)
		FROM workouts WHERE user_id=$1 AND id=$2`, userID, id, model.SessionSource).
		Scan(&w.ID, &w.Activity, &w.Start, &w.End, &w.AvgHR, &w.MaxHR, &w.EnergyKcal, &w.DistanceM,
			&w.Source, &w.Strain, &zones, &w.TRIMP, &w.MuscularLoad, &w.SessionID, &w.ModelVersion, &w.AlsoRecordedBy, &rpe)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, ErrNotFound
	}
	if err != nil {
		return w, err
	}
	withRating(&w.Workout, rpe)
	if len(zones) > 0 {
		if err := json.Unmarshal(zones, &w.ZoneMinutes); err != nil {
			return w, fmt.Errorf("workout %s zone_minutes: %w", id, logx.JSONError(err))
		}
	}
	return w, nil
}

func roundZones(z []float64) []float64 {
	out := make([]float64, len(z))
	for k, v := range z {
		out[k] = math.Round(v*10) / 10
	}
	return out
}

// History is the per-day input the scoring baselines need. What the later
// days' rows are computed from (HRV, RHR, RespRate, Strain, SleepNeedMin,
// SleepActualMin, SleepStart, SleepEnd, NapMin: the next day's need subtracts
// this day's naps, which it reads from the raw segments; and HasData: whether
// the day holds any data, calibrating_reason's window) are the row's history
// inputs, historyInputs; the others are left out on purpose.
// TestHistoryInputsCoverHistory fails until a new field is one or the other.
type History struct {
	HRVMetric      string
	Day            string
	HRV            *float64
	RHR            *float64
	RHRCarried     bool // RHR is the day before's again (details.rhr_carried): not a baseline night, not HasData (D434)
	RespRate       *float64
	Strain         *float64
	SleepNeedMin   *int
	SleepActualMin *int
	SleepInBedOnly bool       // estimated sleep is excluded from the learned base and from HasData
	Recovery       *int       // the learned baseline's qualifier
	NapMin         *int       // the next night's nap credit
	SleepStart     *time.Time // consistency
	SleepEnd       *time.Time
	Efficiency     *int // the planner (asleep / in bed)
	// HasData: one of dataColumns is set: an overnight HRV, a resting HR or a
	// respiratory rate, a strain (heart-rate minutes or a logged session), a
	// measured night's sleep, steps, active energy or resting (basal) energy (D310). A range or a rescore also stores
	// days before an account's first data, with none of it; they do not count
	// as history for calibrating_reason. Neither does a day with only an SpO2,
	// a nap, time in bed or a workout without heart rate: rare, and it errs
	// toward short_history.
	HasData bool
}

// dataColumns are the columns that count toward HasData whenever present.
// Sleep is checked separately because an estimate alone does not count. Each is a
// history input (historyInputs, by value or by presence), so a day gaining or
// losing data re-scores the days after it; TestHistoryInputsCoverHistory
// checks that.
var dataColumns = []string{"hrv_ms", "rhr", "resp_rate", "strain", "steps", "active_kcal", "resting_kcal"}

const sleepInBedOnlyInput = "details->>'sleep_in_bed_only'"
const sleepInBedOnlySQL = "COALESCE(" + sleepInBedOnlyInput + " = 'true', false)"

// rhrCarriedInput marks a resting HR carried from the day before (scoring's
// dayDetails): the day shows it, but it is the day before's reading, so it is
// neither a night of the resting-HR baseline nor data for HasData (D434).
const rhrCarriedInput = "details->>'rhr_carried'"
const rhrCarriedSQL = "COALESCE(" + rhrCarriedInput + " = 'true', false)"

// hasData is HasData's SQL: one of dataColumns set, a carried resting HR not
// counting, or a measured night's sleep.
var hasData = func() string {
	cols := make([]string, len(dataColumns))
	for i, c := range dataColumns {
		cols[i] = c
		if c == "rhr" {
			cols[i] = "CASE WHEN NOT " + rhrCarriedSQL + " THEN rhr END"
		}
	}
	return "num_nonnulls(" + strings.Join(cols, ", ") + ", CASE WHEN NOT " +
		sleepInBedOnlySQL + " THEN sleep_actual_min END) > 0"
}()

// ScoreHistory returns stored rows in [day - n, day) by calendar date, newest first (D341).
func (s *Store) ScoreHistory(ctx context.Context, userID uuid.UUID, day string, n int) ([]History, error) {
	return scoreHistory(ctx, s.pool, userID, day, n)
}

// scoreHistory is ScoreHistory on q: the pool, or a transaction (ReconcileSleepBase).
func scoreHistory(ctx context.Context, q querier, userID uuid.UUID, day string, n int) ([]History, error) {
	rows, err := q.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD'), hrv_ms, COALESCE(hrv_metric,'sdnn'), rhr, resp_rate, strain, sleep_need_min, sleep_actual_min,
		recovery, nap_min, sleep_start, sleep_end,
		CASE WHEN in_bed_min > 0 THEN round(100.0 * least(sleep_actual_min, in_bed_min) / in_bed_min)::int END,
		`+hasData+`, `+sleepInBedOnlySQL+`, `+rhrCarriedSQL+`
		FROM daily_scores WHERE user_id=$1 AND day >= $2::date - $3::int AND day < $2::date ORDER BY day DESC`, userID, day, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (History, error) {
		var h History
		err := r.Scan(&h.Day, &h.HRV, &h.HRVMetric, &h.RHR, &h.RespRate, &h.Strain, &h.SleepNeedMin, &h.SleepActualMin,
			&h.Recovery, &h.NapMin, &h.SleepStart, &h.SleepEnd, &h.Efficiency, &h.HasData, &h.SleepInBedOnly, &h.RHRCarried)
		return h, err
	})
}

// ---- daily scores ----------------------------------------------------------

// SleepNight is the stored summary of the night that ended on Day. Pointers
// are nil for rows scored before migration 0003 (D8: typed columns, not the free-form details).
type SleepNight struct {
	Day         string
	Start, End  *time.Time
	TotalMin    *int
	InBedMin    *int
	DeepMin     *int
	LightMin    *int // HealthKit "core"
	REMMin      *int
	AwakeMin    *int
	HasStages   bool
	InBedOnly   bool
	Performance *int
	// Read back only; scoring writes them from DailyScore.
	Quality     *int
	Consistency *int
	NapMin      *int
}

// DayLoad is the heart-rate load behind a day's strain. Nil fields mean no
// heart-rate data that day (or a row scored before migration 0004).
type DayLoad struct {
	TRIMP         *float64
	HRMin         *int
	ZoneMinutes   []float64
	MuscularTRIMP *float64 // the day's strength sessions; nil without
	Steps         *int     // read back for DayStrain; written from DailyScore
	ActiveKcal    *int
}

// ScoreRow is everything scoring writes for one day: the score the API serves
// plus the typed columns other views are assembled from.
type ScoreRow struct {
	model.DailyScore
	Sleep             SleepNight // zero when no sleep was recorded
	Load              DayLoad
	WorkoutLoads      []WorkoutLoad
	ResetWorkoutLoads []MovedWorkout // Train-owned workouts moved by this pass
	AdmissionGrant    *model.Consent // non-nil when health-processing consent admitted the day
	StrainSexGrant    *model.Consent // admits both daily Strain and workout loads; nil for midpoint
	// HRWorkouts are the workouts whose window Load's heart-rate curve covers
	// (scoring.HRCoveredWorkouts, daily_scores.hr_workouts, D321). Stored as
	// given; nil is stored as an empty list, never as NULL (NULL is a row
	// rolled up before 0075).
	HRWorkouts []uuid.UUID
	// ActiveGrant is the consent the day's DailyScore.ActiveMin was computed under, the one whose policy version
	// names active time. UpsertDailyScore stores active_min only while it still is the account's current consent,
	// checked under the consent lock (D311); nil: no value is stored.
	ActiveGrant *model.Consent
	// HeartZoneGrant is the grant the two D334 keys were computed under.
	HeartZoneGrant *model.Consent
	HeartZoneKeep  *model.Consent // grant for retention when the day alone prevented computation
	// RestingGrant is the consent the day's DailyScore.RestingKcal was computed under, the one whose policy
	// version names basal energy. UpsertDailyScore stores the resting total only while it still is the account's
	// current consent, checked under the consent lock (D310, D319); nil: the total was skipped, and the stored one is
	// kept.
	RestingGrant *model.Consent
	// LocalToday is the user's local today (YYYY-MM-DD) as scoring resolved it from the stored zone in Go, the day
	// the morning push is announced for. The coach_decision_due marker is written only when the row's day is this
	// day; "" writes no marker. The database never converts the stored zone here: PostgreSQL refuses names Go
	// accepts ("Local"), and that would roll the score back (Codex r2 on #324).
	LocalToday string
}

// ScoreWrite is what UpsertDailyScore changed.
type ScoreWrite struct {
	// FirstRecovery: the row had no recovery before this write and has one now
	// (the morning push, scored).
	FirstRecovery bool
	// InputsChanged: the row is new, or one of its historyInputs changed, so
	// the stored days whose ScoreHistory window holds it were scored against a
	// history that is gone. Recovery and baseline_days (with its counts and
	// calibrating_reason) are left out on purpose: they follow from the
	// baselines, so a re-score of the days after a change settles instead of
	// chasing itself.
	InputsChanged bool
}

// historyInputs are the daily_scores columns the later days are computed from
// (History): UpsertDailyScore reports a change in any of them. An entry is a
// column, compared by value, or "column IS NULL", compared by presence only
// (HasData needs no more: the steps a day gains with every sync change no
// later day). Constants only; the comparison below is built from them once.
var historyInputs = []string{"hrv_ms", "hrv_metric", "rhr", "resp_rate", "strain", "sleep_need_min", "sleep_actual_min",
	"sleep_start", "sleep_end", "nap_min", "steps IS NULL", "active_kcal IS NULL", "resting_kcal IS NULL", sleepInBedOnlyInput,
	rhrCarriedInput}

var (
	historyColumns   = strings.Join(inputColumns(historyInputs), ", ")
	oldHistoryInputs = "o." + strings.Join(historyInputs, ", o.")
	newHistoryInputs = "daily_scores." + strings.Join(historyInputs, ", daily_scores.")
)

// inputColumns is the column each historyInputs entry reads, once each.
func inputColumns(inputs []string) []string {
	var cols []string
	for _, in := range inputs {
		c, _, _ := strings.Cut(strings.Fields(in)[0], "->")
		if !slices.Contains(cols, c) {
			cols = append(cols, c)
		}
	}
	return cols
}

// UpsertDailyScore writes the day's row, with every score and sleep column, in a
// single statement. ScoreWrite reports whether it was the day's first recovery (the morning push)
// and whether an input of a later day's history changed (a re-score of the days
// after follows, D112). The baselines are stored with the day (D11), so trends and insights read the one
// definition recovery scored against. The same statement writes the day's coach_decision_due marker on the
// first recovery of the local today (ScoreRow.LocalToday, resolved in Go as scoring resolves it) after a night
// with sleep (D379), so the morning due moment is stored with the score and not with the enqueue that follows it.
//
// Workout loads and consent-bound values share the daily row's transaction. It takes lockApply
// (the lock a withdrawal and a grant take), reads the current consent once, and checks each admitting grant.
//
//   - Enforced admission and sex-specific Strain (D432): a stale grant rejects the entire write with ErrConsentChanged,
//     including all workout loads. This also protects TRIMP and the score details.
//
//   - Active minutes (a policy version that names active time): active_min is kept only while ActiveGrant is still
//     the current consent (D311); otherwise the row is stored with active_min NULL.
//
//   - The resting total (a policy version that names basal energy): with RestingGrant, resting_kcal, a total or
//     NULL (no usable samples), is stored only while that grant is still the current consent. A pass that skipped
//     the total (no RestingGrant, or one that is no longer current) keeps the stored resting_kcal: it neither stores
//     its own total nor clears a newer one (D310, Codex round 2; a skipped total is counted,
//     ryft_resting_energy_skipped_total).
//
//   - The heart-zone day keys (D334, D336; details.heart_zone_minutes and hr_minutes_awake): kept only while
//     HeartZoneGrant is still the current consent, its version names RYFT Age, and the account's birth year (read
//     under the same lock) satisfies model.RyftAgeAdult for the day's year and the day is in the local window.
//     Outside the window, only the eligible stored values since the last withdrawal survive.
//
// An unguarded day without workout writes stays a single statement.
func (s *Store) UpsertDailyScore(ctx context.Context, userID uuid.UUID, row ScoreRow) (ScoreWrite, error) {
	var w ScoreWrite
	d, n, l := row.DailyScore, row.Sleep, row.Load
	// A pgx integer encoding error can include the argument's value.
	if d.RestingKcal != nil && (*d.RestingKcal < math.MinInt32 || *d.RestingKcal > math.MaxInt32) {
		return w, errors.New("resting energy total exceeds integer range")
	}
	// The jsonb parameters go as strings: in pgx's exec mode (the transaction pooler, D221) a
	// []byte goes as bytea, which a jsonb column refuses; a nil *string is NULL.
	var zones *string
	if l.ZoneMinutes != nil {
		z, err := json.Marshal(roundZones(l.ZoneMinutes))
		if err != nil {
			return w, err
		}
		zs := string(z)
		zones = &zs
	}
	hrWorkouts := row.HRWorkouts
	if hrWorkouts == nil {
		hrWorkouts = []uuid.UUID{} // a nil slice would go as NULL: "rolled up before 0075"
	}
	// active: the active minutes to store (nil: NULL). keep: the pass skipped the resting total (no grant, or not the
	// current one under the lock), so an existing row keeps its resting_kcal and a new row has none; otherwise resting
	// is stored, NULL included (the pass was authorized and found no usable samples).
	write := func(q querier, active, resting *int, keep bool, heartZone heartZoneWrite) error {
		detailFields := d.Details
		if heartZone != writeHeartZone {
			_, hasZones := detailFields["heart_zone_minutes"]
			_, hasAwake := detailFields["hr_minutes_awake"]
			if hasZones || hasAwake {
				detailFields = maps.Clone(detailFields)
				delete(detailFields, "heart_zone_minutes")
				delete(detailFields, "hr_minutes_awake")
			}
		}
		if heartZone == retainHeartZone && detailFields == nil {
			detailFields = map[string]any{}
		}
		details, err := json.Marshal(detailFields)
		if err != nil {
			return err
		}
		var metric *string
		// D257: NULL already denotes SDNN. Preserve that representation so a
		// rescore of SDNN-only accounts does not invalidate their history.
		if d.Coverage != nil && d.Coverage.HRVMetric != model.HRVSDNN {
			metric = &d.Coverage.HRVMetric
		}
		// up is the upsert; marker fixes the day's morning due moment in the same statement (D361 item 2): the
		// first recovery of the local today (LocalToday, $51) after a night with sleep writes coach_decision_due at this write's
		// clock, whatever the flag and the consent, so a morning enqueue that fails later is retried against it.
		return q.QueryRow(ctx, `WITH old AS (SELECT recovery, `+historyColumns+`
		  FROM daily_scores WHERE user_id=$1 AND day=$2::date),
		up AS (INSERT INTO daily_scores
		(user_id, day, recovery, strain, sleep_performance, sleep_need_min, sleep_actual_min, sleep_debt_min,
		 hrv_ms, rhr, resp_rate, spo2, calibrating, details, readiness, state,
		 sleep_start, sleep_end, in_bed_min, deep_min, light_min, rem_min, awake_min, sleep_has_stages,
		 zone_minutes, trimp, hr_min, hrv_baseline_ms, rhr_baseline, baseline_days, steps, active_kcal,
		 muscular_trimp, strength_min, volume_kg, nap_min, sleep_quality, sleep_consistency,
		 sleep_need_base_min, sleep_need_strain_min, sleep_need_debt_min, sleep_need_nap_min, model_version,
		 baseline_hrv_days, baseline_rhr_days, calibrating_reason, hr_workouts, active_min, resting_kcal, hrv_metric, computed_at)
		VALUES ($1,$2::date,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,
		 $25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36,$37,$38,$39,$40,$41,$42,$43,$44,$45,$46,$47::uuid[],$48,$49,$53,now())
		ON CONFLICT (user_id, day) DO UPDATE SET
		 readiness=EXCLUDED.readiness, state=EXCLUDED.state, recovery=EXCLUDED.recovery,
		 strain=EXCLUDED.strain, sleep_performance=EXCLUDED.sleep_performance,
		 sleep_need_min=EXCLUDED.sleep_need_min, sleep_actual_min=EXCLUDED.sleep_actual_min, sleep_debt_min=EXCLUDED.sleep_debt_min,
		 hrv_metric=EXCLUDED.hrv_metric, hrv_ms=EXCLUDED.hrv_ms, rhr=EXCLUDED.rhr, resp_rate=EXCLUDED.resp_rate, spo2=EXCLUDED.spo2,
		 calibrating=EXCLUDED.calibrating,
		 details=CASE WHEN $52::boolean AND daily_scores.computed_at >= COALESCE(
		     (SELECT `+ageWithdrawnSQL+` FROM public.users u WHERE u.id=$1), '-infinity'::timestamptz)
		   THEN EXCLUDED.details || jsonb_strip_nulls(jsonb_build_object(
		     'heart_zone_minutes', daily_scores.details->'heart_zone_minutes',
		     'hr_minutes_awake', daily_scores.details->'hr_minutes_awake'))
		   ELSE EXCLUDED.details END,
		 sleep_start=EXCLUDED.sleep_start, sleep_end=EXCLUDED.sleep_end, in_bed_min=EXCLUDED.in_bed_min,
		 deep_min=EXCLUDED.deep_min, light_min=EXCLUDED.light_min, rem_min=EXCLUDED.rem_min,
		 awake_min=EXCLUDED.awake_min, sleep_has_stages=EXCLUDED.sleep_has_stages,
		 zone_minutes=EXCLUDED.zone_minutes, trimp=EXCLUDED.trimp, hr_min=EXCLUDED.hr_min,
		 hrv_baseline_ms=EXCLUDED.hrv_baseline_ms, rhr_baseline=EXCLUDED.rhr_baseline,
		 baseline_days=EXCLUDED.baseline_days, steps=EXCLUDED.steps, active_kcal=EXCLUDED.active_kcal,
		 muscular_trimp=EXCLUDED.muscular_trimp, strength_min=EXCLUDED.strength_min, volume_kg=EXCLUDED.volume_kg,
		 nap_min=EXCLUDED.nap_min, sleep_quality=EXCLUDED.sleep_quality, sleep_consistency=EXCLUDED.sleep_consistency,
		 sleep_need_base_min=EXCLUDED.sleep_need_base_min, sleep_need_strain_min=EXCLUDED.sleep_need_strain_min,
		 sleep_need_debt_min=EXCLUDED.sleep_need_debt_min, sleep_need_nap_min=EXCLUDED.sleep_need_nap_min,
		 model_version=EXCLUDED.model_version, baseline_hrv_days=EXCLUDED.baseline_hrv_days,
		 baseline_rhr_days=EXCLUDED.baseline_rhr_days, calibrating_reason=EXCLUDED.calibrating_reason,
		 hr_workouts=EXCLUDED.hr_workouts, active_min=EXCLUDED.active_min,
		 resting_kcal=CASE WHEN $50::boolean THEN daily_scores.resting_kcal ELSE EXCLUDED.resting_kcal END, computed_at=now()
		RETURNING user_id, day, sleep_actual_min,
		 (SELECT recovery FROM old) IS NULL AND recovery IS NOT NULL AS first_recovery,
		 NOT EXISTS (SELECT 1 FROM old o WHERE (`+oldHistoryInputs+`) IS NOT DISTINCT FROM (`+newHistoryInputs+`)) AS inputs_changed),
		marker AS (INSERT INTO coach_decision_due (user_id, day, due_at, trigger)
		 SELECT up.user_id, up.day, clock_timestamp(), 'scored' FROM up
		 WHERE up.first_recovery AND up.sleep_actual_min > 0 AND up.day=NULLIF($51::text, '')::date
		 ON CONFLICT DO NOTHING)
		SELECT first_recovery, inputs_changed FROM up`,
			userID, d.Day, d.Recovery, d.Strain, d.SleepPerformance, d.SleepNeedMin, d.SleepActualMin, d.SleepDebtMin,
			d.HRVms, d.RHR, d.RespRate, d.SpO2, d.Calibrating, string(details), d.Readiness, d.State,
			n.Start, n.End, n.InBedMin, n.DeepMin, n.LightMin, n.REMMin, n.AwakeMin, n.HasStages,
			zones, l.TRIMP, l.HRMin, d.HRVBaselineMS, d.RHRBaseline, d.BaselineDays, d.Steps, d.ActiveKcal,
			l.MuscularTRIMP, d.StrengthMin, d.VolumeKG, d.NapMin, d.SleepQuality, d.SleepConsistency,
			d.SleepNeedBaseMin, d.SleepNeedStrainMin, d.SleepNeedDebtMin, d.SleepNeedNapMin, d.ModelVersion,
			d.BaselineHRVDays, d.BaselineRHRDays, d.CalibratingReason, hrWorkouts, active, resting, keep, row.LocalToday, heartZone == retainHeartZone, metric).Scan(&w.FirstRecovery, &w.InputsChanged)
	}
	// A resting total without a grant is a bug: counted, never stored.
	noGrantTotal := row.RestingGrant == nil && d.RestingKcal != nil
	var err error
	if d.ActiveMin == nil && row.RestingGrant == nil && row.HeartZoneGrant == nil && row.HeartZoneKeep == nil &&
		row.AdmissionGrant == nil && row.StrainSexGrant == nil && len(row.WorkoutLoads) == 0 && len(row.ResetWorkoutLoads) == 0 {
		// No consent-bound value: no active minutes, and the resting total skipped (the pass had no grant to read
		// basal energy under, so it says nothing about the stored total; a pass admitted before a regrant must not
		// erase the newer one).
		err = write(s.pool, nil, nil, true, dropHeartZone)
		if err == nil && noGrantTotal {
			metrics.RestingEnergy.WithLabelValues("no_grant").Inc()
		}
		return w, err
	}
	var skipped bool
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		current, err := consentUnderLock(ctx, tx, userID)
		if err != nil {
			return err
		}
		if row.AdmissionGrant != nil && !sameGrant(current, row.AdmissionGrant) ||
			row.StrainSexGrant != nil && !sameGrant(current, row.StrainSexGrant) {
			return ErrConsentChanged
		}
		if len(row.ResetWorkoutLoads) > 0 {
			if err := resetWorkoutLoads(ctx, tx, userID, row.ResetWorkoutLoads, row.WorkoutLoads); err != nil {
				return err
			}
		}
		for _, load := range row.WorkoutLoads {
			if err := setWorkoutLoad(ctx, tx, userID, load, d.ModelVersion); err != nil {
				return err
			}
		}
		var active *int
		if d.ActiveMin != nil && row.ActiveGrant != nil && sameGrant(current, row.ActiveGrant) {
			active = d.ActiveMin
		}
		heartZone, err := s.heartZoneWrite(ctx, tx, userID, row, current)
		if err != nil {
			return err
		}
		// skipped is set again by a retried attempt, never added up.
		skipped = row.RestingGrant != nil && !sameGrant(current, row.RestingGrant)
		if row.RestingGrant == nil || skipped {
			return write(tx, active, nil, true, heartZone)
		}
		return write(tx, active, d.RestingKcal, false, heartZone)
	})
	// Counted once the row is committed: a failed or rolled-back write is retried by the caller and would count twice.
	if err == nil && noGrantTotal {
		metrics.RestingEnergy.WithLabelValues("no_grant").Inc()
	}
	if err == nil && skipped && d.RestingKcal != nil {
		metrics.RestingEnergy.WithLabelValues("consent_changed").Inc()
	}
	return w, err
}

// namesRyftAge defaults to the published policy list. Store tests inject a naming policy.
var namesRyftAge = model.NamesRyftAge

type heartZoneWrite int

const (
	dropHeartZone heartZoneWrite = iota
	writeHeartZone
	retainHeartZone
)

// heartZoneWrite rechecks the grant, birth year and local window under the same lock as profile changes.
func (s *Store) heartZoneWrite(ctx context.Context, tx pgx.Tx, user uuid.UUID, row ScoreRow, current *model.Consent) (heartZoneWrite, error) {
	grant := row.HeartZoneKeep
	if row.HeartZoneGrant != nil {
		grant = row.HeartZoneGrant
	}
	if grant == nil || !sameGrant(current, grant) || !namesRyftAge(current.PolicyVersion) {
		return dropHeartZone, nil
	}
	var birth *int
	var tz string
	if err := tx.QueryRow(ctx, `SELECT birth_year, tz FROM public.users WHERE id=$1`, user).Scan(&birth, &tz); err != nil {
		return dropHeartZone, ageStoreError{err}
	}
	d, err := time.Parse(time.DateOnly, row.Day)
	if err != nil {
		return dropHeartZone, errors.New("the day of a score row is not a date")
	}
	if birth == nil || !model.RyftAgeAdult(d.Year(), *birth) {
		return dropHeartZone, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return dropHeartZone, errors.New("invalid scoring timezone")
	}
	if !ryftage.WithinHeartZoneWindow(d, s.ScoringNow().In(loc)) || row.HeartZoneGrant == nil {
		// Check the model of the exact row whose keys the conflict update would copy.
		var version *string
		err := tx.QueryRow(ctx, `SELECT model_version FROM daily_scores WHERE user_id=$1 AND day=$2::date FOR UPDATE`, user, row.Day).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return dropHeartZone, nil
		}
		if err != nil {
			return dropHeartZone, err
		}
		if version == nil || !model.ScoringVersionAtLeast(*version, ryftage.FirstZoneModel) {
			return dropHeartZone, nil
		}
		return retainHeartZone, nil
	}
	_, zones := row.Details["heart_zone_minutes"]
	_, awake := row.Details["hr_minutes_awake"]
	if !zones && !awake {
		return dropHeartZone, nil
	}
	return writeHeartZone, nil
}

// consentUnderLock is the user's current consent, read after taking lockApply, the lock a withdrawal and a grant
// take: a withdrawal either committed before the read or waits for the transaction that stores the row.
func consentUnderLock(ctx context.Context, tx pgx.Tx, user uuid.UUID) (*model.Consent, error) {
	if _, err := tx.Exec(ctx, lockApply, user); err != nil {
		return nil, err
	}
	return currentConsent(ctx, tx, user)
}

// ScoredDaysAfter returns up to n stored days in (after, through], oldest
// first: the rows whose history a change on `after` reaches.
func (s *Store) ScoredDaysAfter(ctx context.Context, userID uuid.UUID, after, through string, n int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD') FROM daily_scores
		WHERE user_id=$1 AND day > $2::date AND day <= $3::date ORDER BY day LIMIT $4`, userID, after, through, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// BehindHistoryDays returns up to n stored days from `from` on, oldest first,
// that were scored before their history arrived, judged against the `window`
// calendar days before them as computeDay counts them from ScoreHistory: a
// baseline_days below the smaller of their HRV and resting-HR nights now, an
// HRV or resting-HR baseline missing although the window has such a night (an
// account without HRV has baseline_days 0 either way), or one of the two
// counts behind baseline_days (0027) below its nights now: the larger count
// moves without baseline_days, and its baseline with it. Rows scored before
// 0027 have no counts and are not picked for that. It sees counts and missing
// baselines, not a stale value behind a right count. The scan starts
// one window before `from` so each requested row has its full history.
func (s *Store) BehindHistoryDays(ctx context.Context, userID uuid.UUID, from string, window, n int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD') FROM (
		  SELECT day, baseline_days, hrv_baseline_ms, rhr_baseline, baseline_hrv_days, baseline_rhr_days,
		    count(*) FILTER (WHERE hrv_ms > 0) OVER (PARTITION BY coalesce(hrv_metric,'sdnn')
             ORDER BY day - DATE '0001-01-01' RANGE BETWEEN $3::int PRECEDING AND 1 PRECEDING) AS n_hrv,
		    count(*) FILTER (WHERE rhr > 0 AND NOT `+rhrCarriedSQL+`) OVER w AS n_rhr
		  FROM daily_scores WHERE user_id=$1 AND day >= $2::date - $3::int
		  WINDOW w AS (ORDER BY day - DATE '0001-01-01' RANGE BETWEEN $3::int PRECEDING AND 1 PRECEDING)
		) h
		WHERE day >= $2::date AND (baseline_days < least(n_hrv, n_rhr)
		  OR (hrv_baseline_ms IS NULL AND n_hrv > 0) OR (rhr_baseline IS NULL AND n_rhr > 0)
		  OR baseline_hrv_days < n_hrv OR baseline_rhr_days < n_rhr)
		ORDER BY day LIMIT $4`, userID, from, window, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// DayLoadOf returns the stored heart-rate load of one day (zero DayLoad when
// the day is not scored).
func (s *Store) DayLoadOf(ctx context.Context, userID uuid.UUID, day string) (DayLoad, error) {
	var l DayLoad
	var zones []byte
	err := s.pool.QueryRow(ctx, `SELECT trimp, hr_min, zone_minutes, muscular_trimp, steps, active_kcal FROM daily_scores
		WHERE user_id=$1 AND day=$2::date`,
		userID, day).Scan(&l.TRIMP, &l.HRMin, &zones, &l.MuscularTRIMP, &l.Steps, &l.ActiveKcal)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if len(zones) > 0 {
		if err := json.Unmarshal(zones, &l.ZoneMinutes); err != nil {
			return l, fmt.Errorf("day %s zone_minutes: %w", day, logx.JSONError(err))
		}
	}
	return l, nil
}

// TrainingLoadDay is the stored input for a scored date's Fitness load.
type TrainingLoadDay struct {
	Day           string
	TRIMP         float64
	HRMin         int
	MuscularTRIMP float64
	// HRListed: the row was rolled up with 0075 and HRWorkouts is its list (daily_scores.hr_workouts, D321);
	// false: the column is NULL (rolled up before 0075) and HRWorkouts is empty.
	HRListed   bool
	HRWorkouts []uuid.UUID
}

// TrainingLoadDays returns the load inputs of scored days in [from,to] (local dates).
func (s *Store) TrainingLoadDays(ctx context.Context, userID uuid.UUID, from, to string) ([]TrainingLoadDay, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD'), coalesce(trimp, 0), coalesce(hr_min, 0), coalesce(muscular_trimp, 0),
		hr_workouts IS NOT NULL, coalesce(hr_workouts, '{}')
		FROM daily_scores WHERE user_id=$1 AND day >= $2::date AND day <= $3::date ORDER BY day`, userID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TrainingLoadDay, error) {
		var d TrainingLoadDay
		err := r.Scan(&d.Day, &d.TRIMP, &d.HRMin, &d.MuscularTRIMP, &d.HRListed, &d.HRWorkouts)
		return d, err
	})
}

// SleepNights returns the nights in [from, to] (inclusive local days) that have
// recorded sleep, oldest first.
func (s *Store) SleepNights(ctx context.Context, userID uuid.UUID, from, to string) ([]SleepNight, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD'), sleep_start, sleep_end, sleep_actual_min,
		in_bed_min, deep_min, light_min, rem_min, awake_min, sleep_has_stages, sleep_performance,
		sleep_quality, sleep_consistency, nap_min, `+sleepInBedOnlySQL+`
		FROM daily_scores WHERE user_id=$1 AND day >= $2::date AND day <= $3::date AND sleep_actual_min IS NOT NULL
		ORDER BY day`, userID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SleepNight, error) {
		var n SleepNight
		err := r.Scan(&n.Day, &n.Start, &n.End, &n.TotalMin, &n.InBedMin, &n.DeepMin, &n.LightMin,
			&n.REMMin, &n.AwakeMin, &n.HasStages, &n.Performance, &n.Quality, &n.Consistency, &n.NapMin, &n.InBedOnly)
		return n, err
	})
}

// DailyScores returns the stored days in [from,to] (local days, YYYY-MM-DD), oldest
// first, with the model version each was scored under. It reads what scoring stored;
// the one thing it rewrites is the calibration fields: a row whose counts and
// reason no longer agree (an older image wrote it after a rollback) reads as
// "unknown" until it is scored again (knownCalibration).
func (s *Store) DailyScores(ctx context.Context, userID uuid.UUID, from, to string) ([]model.DailyScore, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD'), readiness, state, recovery, strain, steps, active_kcal, resting_kcal,
		strength_min, volume_kg, sleep_performance, sleep_need_min,
		sleep_need_base_min, sleep_need_strain_min, sleep_need_debt_min, sleep_need_nap_min, nap_min, sleep_quality, sleep_consistency,
		sleep_actual_min, sleep_debt_min, hrv_ms, hrv_metric, rhr, resp_rate, spo2, hrv_baseline_ms, rhr_baseline, baseline_days,
		baseline_hrv_days, baseline_rhr_days, calibrating, calibrating_reason, details, computed_at, model_version, active_min, `+wearableNightSQL+`
		FROM daily_scores d WHERE user_id=$1 AND day >= $2::date AND day <= $3::date ORDER BY day`, userID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.DailyScore, error) {
		var d model.DailyScore
		var metric *string
		var details []byte
		err := r.Scan(&d.Day, &d.Readiness, &d.State, &d.Recovery, &d.Strain, &d.Steps, &d.ActiveKcal, &d.RestingKcal, &d.StrengthMin, &d.VolumeKG,
			&d.SleepPerformance, &d.SleepNeedMin,
			&d.SleepNeedBaseMin, &d.SleepNeedStrainMin, &d.SleepNeedDebtMin, &d.SleepNeedNapMin, &d.NapMin, &d.SleepQuality, &d.SleepConsistency,
			&d.SleepActualMin,
			&d.SleepDebtMin, &d.HRVms, &metric, &d.RHR, &d.RespRate, &d.SpO2, &d.HRVBaselineMS, &d.RHRBaseline,
			&d.BaselineDays, &d.BaselineHRVDays, &d.BaselineRHRDays, &d.Calibrating, &d.CalibratingReason,
			&details, &d.ComputedAt, &d.ModelVersion, &d.ActiveMin, &d.WearableNight)
		if err != nil {
			return d, err
		}
		if metric != nil && d.HRVms != nil {
			d.Coverage = &model.ScoreCoverage{HRVMetric: *metric}
		}
		knownCalibration(&d)
		if len(details) > 0 {
			_ = json.Unmarshal(details, &d.Details)
		}
		d.SleepEstimated, _ = d.Details["sleep_in_bed_only"].(bool)
		d.RecoveryMissing = recoveryMissing(d.Recovery, d.Details)
		if d.Details == nil {
			d.Details = map[string]any{}
		}
		return d, nil
	})
}

// recoveryMissing is DailyScore.recovery_missing: "no_night" for a row scoring
// stored without a night (details.no_night), only while the row has no
// recovery. A row an older image wrote again has no key, and a row with a
// recovery never names a reason for its absence (D434).
func recoveryMissing(recovery *int, details map[string]any) *string {
	if noNight, _ := details["no_night"].(bool); !noNight || recovery != nil {
		return nil
	}
	reason := model.RecoveryMissingNoNight
	return &reason
}

// knownCalibration keeps a row's baseline_hrv_days, baseline_rhr_days and
// calibrating_reason only while they agree with its baseline_days and
// calibrating, as every row scoring writes does (baseline_days is the smaller
// count; a reason exactly when calibrating). A row that an older scoring image
// wrote again after this one (a rollback re-pins images; that image does not
// know the columns and leaves them as they were) no longer agrees, and reads as
// a row scored before the fields existed: all three null, "unknown"
// (docs/API.md → calibrating_reason), until it is scored again.
func knownCalibration(d *model.DailyScore) {
	h, r := d.BaselineHRVDays, d.BaselineRHRDays
	if h != nil && r != nil && min(*h, *r) == d.BaselineDays && (d.CalibratingReason != nil) == d.Calibrating {
		return
	}
	d.BaselineHRVDays, d.BaselineRHRDays, d.CalibratingReason = nil, nil, nil
}

// ---- trends ----------------------------------------------------------------

// trendColumns maps a trend metric to its daily_scores column. It is the
// whitelist: only these names are ever interpolated into SQL.
var trendColumns = map[string]string{
	model.MetricReadiness:   "readiness",
	model.MetricRecovery:    "recovery",
	model.MetricStrain:      "strain",
	model.MetricSleep:       "sleep_performance",
	model.MetricSleepMin:    "sleep_actual_min",
	model.MetricHRV:         "hrv_ms",
	model.MetricRHR:         "rhr",
	model.MetricSteps:       "steps",
	model.MetricActiveKcal:  "active_kcal",
	model.MetricStrengthMin: "strength_min",
	model.MetricVolumeKG:    "volume_kg",
	model.MetricSleepQual:   "sleep_quality",
	model.MetricSleepCons:   "sleep_consistency",
	model.MetricNapMin:      "nap_min",
}

var baselineColumns = map[string]string{
	model.MetricHRV: "hrv_baseline_ms",
	model.MetricRHR: "rhr_baseline",
}

// Trend returns metric's non-null values in [from, to] (inclusive local days),
// oldest first, and for hrv/rhr the baseline stored on the last day in the
// range that has one.
func (s *Store) Trend(ctx context.Context, userID uuid.UUID, metric, from, to string) ([]model.TrendPoint, *float64, error) {
	if metric == model.MetricHRV {
		return s.hrvTrend(ctx, userID, from, to)
	}
	col, ok := trendColumns[metric]
	if !ok {
		return nil, nil, fmt.Errorf("unknown trend metric %q", metric)
	}
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT to_char(day,'YYYY-MM-DD'), %[1]s::double precision
		FROM daily_scores WHERE user_id=$1 AND day >= $2::date AND day <= $3::date AND %[1]s IS NOT NULL
		ORDER BY day`, col), userID, from, to)
	if err != nil {
		return nil, nil, err
	}
	points, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.TrendPoint, error) {
		var p model.TrendPoint
		err := r.Scan(&p.Day, &p.Value)
		return p, err
	})
	if err != nil {
		return nil, nil, err
	}
	bcol, ok := baselineColumns[metric]
	if !ok {
		return points, nil, nil
	}
	var baseline *float64
	err = s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT %[1]s FROM daily_scores
		WHERE user_id=$1 AND day >= $2::date AND day <= $3::date AND %[1]s IS NOT NULL
		ORDER BY day DESC LIMIT 1`, bcol), userID, from, to).Scan(&baseline)
	if errors.Is(err, pgx.ErrNoRows) {
		return points, nil, nil
	}
	return points, baseline, err
}

// D257: select the newest reading's method and its points in one snapshot.
// A gap must not import a baseline from a different method.
func (s *Store) hrvTrend(ctx context.Context, userID uuid.UUID, from, to string) ([]model.TrendPoint, *float64, error) {
	rows, err := s.pool.Query(ctx, `WITH readings AS (
 SELECT day, hrv_ms, hrv_baseline_ms, COALESCE(hrv_metric,'sdnn') AS method
 FROM daily_scores WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date AND hrv_ms IS NOT NULL)
 SELECT to_char(day,'YYYY-MM-DD'),hrv_ms,hrv_baseline_ms FROM readings
 WHERE method=(SELECT method FROM readings ORDER BY day DESC LIMIT 1) ORDER BY day`, userID, from, to)
	if err != nil {
		return nil, nil, err
	}
	var baseline *float64
	points, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.TrendPoint, error) {
		var p model.TrendPoint
		err := r.Scan(&p.Day, &p.Value, &baseline)
		return p, err
	})
	if err != nil {
		return nil, nil, err
	}
	return points, baseline, nil
}
