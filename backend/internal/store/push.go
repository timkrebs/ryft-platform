package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
)

// prefsOf is the stored notification settings as the API shows them: every
// category, on unless turned off.
func prefsOf(stored map[string]bool, from, to *string) model.NotificationPrefs {
	p := model.NotificationPrefs{Categories: make(map[string]bool, len(model.NotifyCategories))}
	for _, c := range model.NotifyCategories {
		on, set := stored[c]
		p.Categories[c] = !set || on
	}
	if on, exists := stored[model.NotifyCoachGuardrail]; exists {
		p.Categories[model.NotifyCoachGuardrail] = on
	}
	if from != nil && to != nil {
		p.QuietHours = &model.QuietHours{From: *from, To: *to}
	}
	return p
}

// UpdateNotificationPrefs merges categories into the stored ones and sets or
// clears the quiet hours (quiet.Set); it returns the updated user.
func (s *Store) UpdateNotificationPrefs(ctx context.Context, id uuid.UUID, p model.NotificationPatch) (model.User, error) {
	cats := p.Categories
	if cats == nil {
		cats = map[string]bool{}
	}
	raw, err := json.Marshal(cats)
	if err != nil {
		return model.User{}, err
	}
	var from, to *string
	if p.QuietHours.Value != nil {
		from, to = &p.QuietHours.Value.From, &p.QuietHours.Value.To
	}
	u, err := scanUser(s.pool.QueryRow(ctx, `UPDATE users SET
		notify_categories = notify_categories || $2::jsonb,
		quiet_from = CASE WHEN $3 THEN $4::time ELSE quiet_from END,
		quiet_to   = CASE WHEN $3 THEN $5::time ELSE quiet_to END
		WHERE id=$1 RETURNING `+userColumns, id, string(raw), p.QuietHours.Set, from, to)) // a string: exec mode sends []byte as bytea (D221)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// ErrPushSuperseded is returned when the registration's access token is older than another
// account's binding of the same install or token. One account at a time is
// signed in on an install, so it was sent before its account signed out there
// (a retry, a slow network); nothing changes (D327). The same holds for the
// account's own binding of the token under another install ID.
var ErrPushSuperseded = errors.New("push registration superseded by a newer account")

// RegisterPushToken binds the install and token to the user, moving either
// from its previous registration in the same transaction, unless another
// account's binding of them is from a newer access token (ErrPushSuperseded).
func (s *Store) RegisterPushToken(ctx context.Context, userID, deviceID uuid.UUID, reg model.PushRegistration) error {
	var iat *time.Time // NULL: unknown, never ordered
	if !reg.AuthIssuedAt.IsZero() {
		iat = &reg.AuthIssuedAt
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var tokenKey, deviceKey int64
		if err := tx.QueryRow(ctx, `SELECT hashtextextended('push_token:' || $1::text, 0),
			hashtextextended('push_device:' || ($2::uuid)::text, 0)`, reg.Token, deviceID).Scan(&tokenKey, &deviceKey); err != nil {
			return err
		}
		// Use a common order even if keys from different namespaces collide.
		for _, key := range []int64{min(tokenKey, deviceKey), max(tokenKey, deviceKey)} {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, key); err != nil {
				return err
			}
		}
		// Two requests for swapped tokens have disjoint advisory keys but can
		// touch the same rows. Lock those rows in device order before either write.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM push_tokens WHERE token=$1 OR device_id=$2
			ORDER BY device_id FOR UPDATE`, reg.Token, deviceID); err != nil {
			return err
		}
		if iat != nil {
			// Newer than this request: another account's binding of the install or
			// token, or the account's own binding of the token under another install
			// ID (moving it back would store the older iat, which a signed-out
			// account's delayed request could then beat).
			var newer bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM push_tokens
				WHERE auth_iat > $4 AND ((token=$1 OR device_id=$2) AND user_id <> $3
				  OR token=$1 AND user_id=$3 AND device_id <> $2))`,
				reg.Token, deviceID, userID, *iat).Scan(&newer); err != nil {
				return err
			}
			if newer {
				return ErrPushSuperseded
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM push_tokens WHERE (token=$3 OR device_id=$2) AND (user_id, device_id) <> ($1, $2)`,
			userID, deviceID, reg.Token); err != nil {
			return err
		}
		// Refresh the timestamp after waiting for locks. An in-place registration
		// must advance it even if the clock repeats a Postgres microsecond. The
		// account's iat only moves forward (a delayed request of its own is older).
		_, err := tx.Exec(ctx, `INSERT INTO push_tokens (user_id, device_id, token, env, locale, updated_at, auth_iat)
			VALUES ($1, $2, $3, $4, $5, clock_timestamp(), $6)
			ON CONFLICT (user_id, device_id) DO UPDATE SET token=EXCLUDED.token, env=EXCLUDED.env,
			  locale=EXCLUDED.locale, updated_at=GREATEST(EXCLUDED.updated_at, push_tokens.updated_at + interval '1 microsecond'),
			  auth_iat=GREATEST(push_tokens.auth_iat, EXCLUDED.auth_iat)`,
			userID, deviceID, reg.Token, reg.Env, reg.Locale, iat)
		return err
	})
}

// DeletePushToken removes the install's token (sign-out); none is fine.
func (s *Store) DeletePushToken(ctx context.Context, userID, deviceID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM push_tokens WHERE user_id=$1 AND device_id=$2`, userID, deviceID)
	return err
}

// ---- notify ---------------------------------------------------------------------

// Recipient is what notify needs of a user: where they are, what they want, and
// where their apps are.
type Recipient struct {
	ID         uuid.UUID
	Loc        *time.Location
	Prefs      model.NotificationPrefs
	Tokens     []model.PushToken
	LastSample *time.Time // newest heart-rate or step sample of the last 7 days (stale check only)
}

// Recipient loads one user for notify; ErrNotFound when the user is gone, ErrAccountBlocked when the account is
// blocked (D469: nothing is sent or claimed to it; its devices are not read).
func (s *Store) Recipient(ctx context.Context, id uuid.UUID) (Recipient, error) {
	r, err := scanRecipient(s.pool.QueryRow(ctx, `SELECT id, tz, notify_categories,
		to_char(quiet_from, 'HH24:MI'), to_char(quiet_to, 'HH24:MI'), NULL::timestamptz
		FROM users WHERE id=$1 AND blocked_at IS NULL`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		var blocked bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1)`, id).Scan(&blocked); err != nil {
			return Recipient{}, err
		}
		if blocked { // the row is there, so the filter took it: blocked
			return Recipient{}, ErrAccountBlocked
		}
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Tokens, err = s.pushTokens(ctx, id)
	return r, err
}

func scanRecipient(row pgx.Row) (Recipient, error) {
	var r Recipient
	var tz string
	var cats map[string]bool
	var from, to *string
	if err := row.Scan(&r.ID, &tz, &cats, &from, &to, &r.LastSample); err != nil {
		return r, err
	}
	r.Prefs = prefsOf(cats, from, to)
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	r.Loc = loc
	return r, nil
}

func (s *Store) pushTokens(ctx context.Context, userID uuid.UUID) ([]model.PushToken, error) {
	rows, err := s.pool.Query(ctx, `SELECT device_id, token, env, locale, updated_at FROM push_tokens WHERE user_id=$1 ORDER BY device_id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.PushToken, error) {
		var t model.PushToken
		err := r.Scan(&t.DeviceID, &t.Token, &t.Env, &t.Locale, &t.UpdatedAt)
		return t, err
	})
}

// NoNightCandidate is an account whose day has no Recovery because it had no night (D434), and
// no MORNING_SCORE claim for that day yet (D435), or whose morning alert a failed send left undelivered.
type NoNightCandidate struct {
	Recipient
	Day string
}

// dayWithoutNight is a daily_scores row d whose recovery is null with details.no_night and some day
// data (steps, heart-rate minutes, active energy or a workout): a range rescore also stores an empty
// day, and the no-night alert would be false for it.
const dayWithoutNight = `(d.recovery IS NULL AND (d.details->>'no_night')::boolean IS TRUE
	AND (COALESCE(d.steps, 0) > 0 OR COALESCE(d.hr_min, 0) > 0 OR COALESCE(d.active_kcal, 0) > 0
	  OR COALESCE((d.details->>'workouts')::int, 0) > 0))`

// NoNightCandidates are the accounts that are not blocked (D469) with a push token, a current health consent and a stored
// day from now's UTC date minus one to plus one (every zone's local today) that is either a day
// without a night (dayWithoutNight) with no MORNING_SCORE claim, or a day whose MORNING_SCORE claim
// a failed send left undelivered (NotificationUndelivered) and that has a night or is still a day
// without one. The second kind is the alert a scored event gave way to while the morning check held
// the claim: the night may have arrived since, and the check then sends the scored morning. A
// withdrawal after that claim (and a new grant since) does not list it: what was queued before the
// withdrawal is not sent under the new grant. The caller keeps the row whose day is the account's
// local today.
func (s *Store) NoNightCandidates(ctx context.Context, now time.Time) ([]NoNightCandidate, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.tz, u.notify_categories,
		to_char(u.quiet_from, 'HH24:MI'), to_char(u.quiet_to, 'HH24:MI'), NULL::timestamptz, to_char(d.day, 'YYYY-MM-DD')
		FROM users u JOIN daily_scores d ON d.user_id = u.id
		WHERE d.day BETWEEN ($1::timestamptz AT TIME ZONE 'UTC')::date - 1 AND ($1::timestamptz AT TIME ZONE 'UTC')::date + 1
		  AND u.blocked_at IS NULL
		  AND EXISTS (SELECT 1 FROM push_tokens p WHERE p.user_id = u.id)
		  AND EXISTS (SELECT 1 FROM consents c WHERE c.user_id = u.id AND c.kind = 'health_processing' AND c.revoked_at IS NULL)
		  AND ((`+dayWithoutNight+`
		      AND NOT EXISTS (SELECT 1 FROM notifications_sent n WHERE n.user_id = u.id AND n.day = d.day AND n.category = $2))
		    OR ((d.recovery IS NOT NULL OR `+dayWithoutNight+`)
		      AND EXISTS (SELECT 1 FROM notifications_sent n WHERE n.user_id = u.id AND n.day = d.day AND n.category = $2
		        AND n.devices = $3
		        AND NOT EXISTS (SELECT 1 FROM consents g WHERE g.user_id = u.id AND g.kind = 'health_processing'
		          AND g.revoked_at > n.sent_at))))
		ORDER BY u.id, d.day`, now, model.NotifyMorningScore, undeliveredDevices)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (NoNightCandidate, error) {
		var c NoNightCandidate
		var tz string
		var cats map[string]bool
		var from, to *string
		if err := r.Scan(&c.ID, &tz, &cats, &from, &to, &c.LastSample, &c.Day); err != nil {
			return c, err
		}
		c.Prefs = prefsOf(cats, from, to)
		if c.Loc, err = time.LoadLocation(tz); err != nil {
			c.Loc = time.UTC
		}
		return c, nil
	})
	if err != nil {
		return nil, err
	}
	for k := range out {
		if out[k].Tokens, err = s.pushTokens(ctx, out[k].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ActivityClaim is the notifications_sent category of one workout's ACTIVITY_SCORED claim (D435).
func ActivityClaim(workout uuid.UUID) string {
	return model.NotifyActivityScored + ":" + workout.String()
}

// ScoredActivity is a workout notify may announce.
type ScoredActivity struct {
	ID      uuid.UUID
	StartAt time.Time
	Strain  float64
}

// ScoredActivities are the user's workouts that ended at or after since and have their strain, while
// a health consent is current (D435). Not listed: a strength session's workout (SESSION_SCORED has it),
// a cross-source duplicate shown under another workout (duplicate_of), a workout already claimed, and a
// workout whose fold chain (workout_folds, followed back from the kept copy) or whose hidden
// duplicates hold a claim: a copy that replaces an announced one is the same activity.
func (s *Store) ScoredActivities(ctx context.Context, user uuid.UUID, since time.Time) ([]ScoredActivity, error) {
	rows, err := s.pool.Query(ctx, `WITH RECURSIVE w AS (
		SELECT id, start_at, strain FROM workouts
		WHERE user_id = $1 AND end_at >= $2 AND `+announceableWorkout+`
	), `+activityChainSQL+`
	SELECT w.id, w.start_at, w.strain FROM w
	WHERE NOT EXISTS (SELECT 1 FROM chain c JOIN notifications_sent n
		ON n.user_id = $1 AND n.category = $4 || ':' || c.id::text WHERE c.kept = w.id)
	ORDER BY w.start_at, w.id`, user, since, model.SessionSource, model.NotifyActivityScored)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ScoredActivity, error) {
		var a ScoredActivity
		err := r.Scan(&a.ID, &a.StartAt, &a.Strain)
		return a, err
	})
}

// announceableWorkout is the workouts row ScoredActivities lists and ClaimActivity claims ($1 the user,
// $3 model.SessionSource): scored, the kept copy of its activity, not a strength session's, under a
// current health consent.
const announceableWorkout = `strain IS NOT NULL AND duplicate_of IS NULL AND session_id IS NULL AND source <> $3
	AND EXISTS (SELECT 1 FROM consents c WHERE c.user_id = $1 AND c.kind = 'health_processing' AND c.revoked_at IS NULL)`

// activityChainSQL follows each row of w through its fold chain (workout_folds, kept → removed) and its
// hidden duplicates (duplicate_of): chain.kept is the w row, chain.id every copy of the same activity.
const activityChainSQL = `edges(parent, child) AS (
		SELECT kept_id, id FROM workout_folds WHERE user_id = $1
		UNION ALL
		SELECT duplicate_of, id FROM workouts WHERE user_id = $1 AND duplicate_of IS NOT NULL
	), chain(kept, id, path) AS (
		SELECT w.id, w.id, ARRAY[w.id] FROM w
		UNION ALL
		SELECT c.kept, e.child, c.path || e.child FROM chain c JOIN edges e ON e.parent = c.id
		WHERE cardinality(c.path) <= 64 AND NOT (e.child = ANY(c.path))
	)`

// ClaimActivity writes workout's ACTIVITY_SCORED claim for day (D435) under lockApply, the lock the fold
// (upsertWorkouts' fold), SetWorkoutDuplicates and RevokeConsent writers take, and only while workout is
// still announceable and no copy in its chain holds a claim. The list ScoredActivities returned may be
// stale by then: a fold or a duplicate marking that commits in between makes two workout ids one
// activity, and a second handler that claimed the other id first must win. false: not claimed.
func (s *Store) ClaimActivity(ctx context.Context, user uuid.UUID, day string, workout uuid.UUID) (claimed bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// A sync or fold holding the account's lock must not hold notify's few connections: after
		// PushBindingLockWait the claim gives up (ErrPushBindingBusy, nothing written) and the event is retried.
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+PushBindingLockWait.String()+`'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "55P03" {
				return ErrPushBindingBusy
			}
			return err
		}
		if err := claimOpen(ctx, tx, user); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `WITH RECURSIVE w AS (
			SELECT id FROM workouts WHERE user_id = $1 AND id = $2 AND `+announceableWorkout+`
		), `+activityChainSQL+`
		INSERT INTO notifications_sent (user_id, day, category)
		SELECT $1::uuid, $5::date, $4::text || ':' || w.id::text FROM w
		WHERE NOT EXISTS (SELECT 1 FROM chain c JOIN notifications_sent n
			ON n.user_id = $1 AND n.category = $4 || ':' || c.id::text WHERE c.kept = w.id)
		ON CONFLICT DO NOTHING`, user, workout, model.SessionSource, model.NotifyActivityScored, day)
		claimed = err == nil && tag.RowsAffected() == 1
		return err
	})
	return claimed, err
}

// HoldHealthPushBinding is HoldPushBinding for a push that discloses health data (MORNING_SCORE,
// ACTIVITY_SCORED, D435). In the same transaction it first takes lockApply, the lock RevokeConsent takes,
// and requires a current health_processing consent under it: a withdrawal committed before the check
// stops the send (ErrConsentRequired), one that comes later waits until APNs answered. The caller asks
// again for each device and each resend. A busy lock is ErrPushBindingBusy, as for the binding row.
// grant nil accepts the current grant and returns it; the caller passes it back for the delivery's later
// devices and resends, which then require that same grant: a withdrawal and a new grant between two devices
// stop the rest, so a grant never sends what was queued before the withdrawal (class 1). With claimedAt (the
// claim's generation, ClaimNotificationAt) the first device also requires that no grant was withdrawn after
// the claim, so a withdrawal and a new grant between the claim and the first device stop it too.
func (s *Store) HoldHealthPushBinding(ctx context.Context, userID uuid.UUID, token model.PushToken,
	grant *model.Consent, claimedAt time.Time) (release func(), current *model.Consent, err error) {
	release, err = s.holdPushBindingTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+PushBindingLockWait.String()+`'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, lockApply, userID); err != nil {
			if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "55P03" {
				return ErrPushBindingBusy
			}
			return err
		}
		var err error
		if current, err = currentConsent(ctx, tx, userID); err != nil {
			return err
		}
		if current == nil || (grant != nil && !sameGrant(current, grant)) {
			return ErrConsentRequired
		}
		if grant == nil && !claimedAt.IsZero() {
			var withdrawn bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM consents WHERE user_id=$1 AND kind='health_processing'
				AND revoked_at > $2)`, userID, claimedAt).Scan(&withdrawn); err != nil {
				return err
			}
			if withdrawn {
				return ErrConsentRequired
			}
		}
		return lockPushBinding(ctx, tx, userID, token)
	})
	if err != nil {
		return nil, nil, err
	}
	return release, current, nil
}

// StaleCandidates are the users who are not blocked (D469) with a push token and their newest heart-rate
// or step sample of the 7 days before now (nil: none, they stopped using RYFT).
func (s *Store) StaleCandidates(ctx context.Context, now time.Time) ([]Recipient, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.tz, u.notify_categories,
		to_char(u.quiet_from, 'HH24:MI'), to_char(u.quiet_to, 'HH24:MI'),
		greatest(
		  (SELECT max(start_at) FROM samples s WHERE s.user_id = u.id AND s.type = 'heart_rate' AND s.start_at > $1::timestamptz - interval '7 days'),
		  (SELECT max(start_at) FROM samples s WHERE s.user_id = u.id AND s.type = 'steps' AND s.start_at > $1::timestamptz - interval '7 days'))
		FROM users u WHERE u.blocked_at IS NULL AND EXISTS (SELECT 1 FROM push_tokens p WHERE p.user_id = u.id) ORDER BY u.id`, now)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Recipient, error) { return scanRecipient(r) })
	if err != nil {
		return nil, err
	}
	for k := range out {
		if out[k].Tokens, err = s.pushTokens(ctx, out[k].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// undeliveredDevices is notifications_sent.devices of a claim whose send reached no device
// (NotificationUndelivered). A claim is written with 0 and settled with the count APNs accepted, so
// no other row has it.
const undeliveredDevices = -1

// ErrPushPaused is a claim refused because the push scope (or all) is paused (D469).
var ErrPushPaused = errors.New("push is paused")

// claimOpen is the launch controls' check inside a claim's transaction (D469): ErrAccountBlocked for a blocked
// account, ErrPushPaused while push or all is paused, so a block or a pause that committed after the caller's read
// claims nothing. Read at the claim, with no cache; an error writes nothing.
func claimOpen(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	var blocked, paused bool
	if err := tx.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM users WHERE id = $1 AND blocked_at IS NOT NULL),
		EXISTS (SELECT 1 FROM maintenance_pauses WHERE scope IN ($2, $3))`, user, model.ScopePush, model.ScopeAll).Scan(&blocked, &paused); err != nil {
		return err
	}
	switch {
	case blocked:
		return ErrAccountBlocked
	case paused:
		return ErrPushPaused
	}
	return nil
}

// ClaimNotification reserves the user's one notification of category for day;
// false when it was claimed before (sent, or being sent by another delivery). See
// ClaimNotificationAt.
func (s *Store) ClaimNotification(ctx context.Context, userID uuid.UUID, day, category string) (bool, error) {
	_, ok, err := s.ClaimNotificationAt(ctx, userID, day, category)
	return ok, err
}

// ClaimNotificationAt is ClaimNotification that also returns the claim's sent_at, its generation: a
// later give-back (RetryGiveback) and the first device's consent check (HoldHealthPushBinding) are
// bound to it. A claim a failed send left undelivered (NotificationUndelivered) is taken over, which
// moves sent_at: nobody is sending it, and nothing reached a device. Of two takers one wins. It is not
// taken over once a health grant was withdrawn after the claim (and given again since): what was queued
// before the withdrawal is not sent under the new grant. A new policy version's grant without a
// withdrawal (grantConsent keeps the old row) does not count.
func (s *Store) ClaimNotificationAt(ctx context.Context, userID uuid.UUID, day, category string) (claimedAt time.Time, ok bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := claimOpen(ctx, tx, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, $2::date, $3)
		ON CONFLICT (user_id, day, category) DO UPDATE SET devices = 0, sent_at = now()
		WHERE notifications_sent.devices = $4
		  AND NOT EXISTS (SELECT 1 FROM consents g WHERE g.user_id = $1 AND g.kind = 'health_processing'
		    AND g.revoked_at > notifications_sent.sent_at)
		RETURNING sent_at`, userID, day, category, undeliveredDevices).Scan(&claimedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return claimedAt, true, nil
}

// NotificationUndelivered gives a MORNING_SCORE claim back without deleting it: the send reached no
// device. The next ClaimNotification takes it over, and the morning check lists the day again
// (NoNightCandidates) even when its night arrived meanwhile, so a scored event that met the claim
// while it was held, and gave way, still gets its alert once.
func (s *Store) NotificationUndelivered(ctx context.Context, userID uuid.UUID, day, category string) error {
	_, err := s.pool.Exec(ctx, `UPDATE notifications_sent SET devices = $4
		WHERE user_id=$1 AND day=$2::date AND category=$3`, userID, day, category, undeliveredDevices)
	return err
}

// RetryGiveback is a give-back (NotificationUndelivered if undelivered, else a release) that failed, tried
// again later for the claim of generation claimedAt (ClaimNotificationAt). It touches the claim only while it
// is still that held, unsettled claim (devices 0, the same sent_at): a first attempt that did land, a claim
// taken over since (the takeover moves sent_at) and a settled one (so does the settlement) are left alone, so a
// late retry never reopens an alert another sender holds or sent. Not for COACH_GUARDRAIL, whose release takes
// its period.
func (s *Store) RetryGiveback(ctx context.Context, userID uuid.UUID, day, category string, undelivered bool, claimedAt time.Time) error {
	if category == model.NotifyCoachGuardrail || claimedAt.IsZero() {
		return errors.New("store: only a claim with its generation is given back later, never a guardrail's")
	}
	if undelivered {
		_, err := s.pool.Exec(ctx, `UPDATE notifications_sent SET devices = $5
			WHERE user_id=$1 AND day=$2::date AND category=$3 AND devices = 0 AND sent_at = $4`,
			userID, day, category, claimedAt, undeliveredDevices)
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM notifications_sent
		WHERE user_id=$1 AND day=$2::date AND category=$3 AND devices = 0 AND sent_at = $4`, userID, day, category, claimedAt)
	return err
}

// ReleaseNotification gives a claim back when nothing reached a device, so a
// retry may send it. A guardrail claim takes the period it opened with it (D380),
// or the retry would find a running period and never send.
func (s *Store) ReleaseNotification(ctx context.Context, userID uuid.UUID, day, category string) error {
	if category != model.NotifyCoachGuardrail {
		_, err := s.pool.Exec(ctx, `DELETE FROM notifications_sent WHERE user_id=$1 AND day=$2::date AND category=$3`,
			userID, day, category)
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, userID); err != nil { // the claim's lock: no deadlock with it
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notifications_sent WHERE user_id=$1 AND day=$2::date AND category=$3`,
			userID, day, category); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM coach_guardrail_periods WHERE user_id=$1 AND claimed_on=$2::date`, userID, day)
		return err
	})
}

// NotificationSent records on how many devices APNs accepted the claimed send.
func (s *Store) NotificationSent(ctx context.Context, userID uuid.UUID, day, category string, devices int) error {
	_, err := s.pool.Exec(ctx, `UPDATE notifications_sent SET devices=$4, sent_at=now()
		WHERE user_id=$1 AND day=$2::date AND category=$3`, userID, day, category, devices)
	return err
}

// DropPushToken removes the exact binding APNs reported as no longer valid.
// invalidSince is a 410's timestamp (zero: none): a binding registered at or
// after it is kept, since the app registered the token again after APNs found
// it invalid (D327).
func (s *Store) DropPushToken(ctx context.Context, userID uuid.UUID, token model.PushToken, invalidSince time.Time) (bool, error) {
	var since *time.Time
	if !invalidSince.IsZero() {
		since = &invalidSince
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM push_tokens WHERE token=$1 AND user_id=$2 AND device_id=$3 AND updated_at=$4
		AND ($5::timestamptz IS NULL OR updated_at < $5)`,
		token.Token, userID, token.DeviceID, token.UpdatedAt, since)
	return err == nil && tag.RowsAffected() == 1, err
}

// PushBindingLockWait bounds both starting the transaction and waiting on a binding lock.
const PushBindingLockWait = 3 * time.Second

// PushBindingSlotWait bounds how long a delivery waits for a slot before trying later.
const PushBindingSlotWait = 2 * time.Second

var (
	// ErrPushBindingChanged means the loaded binding no longer matches the stored row.
	ErrPushBindingChanged = errors.New("push binding changed")
	// ErrPushBindingBusy means the transaction or binding lock could not be obtained in time.
	ErrPushBindingBusy = errors.New("push binding busy")
	// ErrPushBindingDeferred means no binding slot opened before PushBindingSlotWait.
	ErrPushBindingDeferred = errors.New("push binding deferred")
	// ErrPushFlagRead means the guarded attempt could not read the live flag.
	ErrPushFlagRead = errors.New("push flag unavailable")
	// ErrRolloutRead means the guarded attempt could not read the account's rollout flags.
	ErrRolloutRead = errors.New("rollout flags unavailable")
)

var pushBindingSlots = struct {
	sync.Mutex
	byPool map[*pgxpool.Pool]chan struct{}
}{byPool: make(map[*pgxpool.Pool]chan struct{})}

func pushBindingSlotCapacity(maxConns int32) int {
	return max(1, int(maxConns)-1)
}

// PushBindingSlot reserves capacity for one delivery's sequential binding holds.
// Stores on the same pool share slots so ordinary queries can use the remaining connection.
func (s *Store) PushBindingSlot(ctx context.Context) (release func(), err error) {
	pushBindingSlots.Lock()
	slot := pushBindingSlots.byPool[s.pool]
	if slot == nil {
		slot = make(chan struct{}, pushBindingSlotCapacity(s.pool.Config().MaxConns))
		pushBindingSlots.byPool[s.pool] = slot
	}
	pushBindingSlots.Unlock()

	waitCtx, cancel := context.WithTimeout(ctx, PushBindingSlotWait)
	defer cancel()
	select {
	case slot <- struct{}{}:
		if waitCtx.Err() == nil {
			return sync.OnceFunc(func() { <-slot }), nil
		}
		<-slot
	case <-waitCtx.Done():
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, ErrPushBindingDeferred
}

// HoldPushBinding checks the exact row notify loaded for userID and takes a
// shared lock on it. Re-registration waits for release, closing the window
// between the binding check and APNs answering (D429). The returned release
// rolls back the transaction and can be called more than once.
func (s *Store) HoldPushBinding(ctx context.Context, userID uuid.UUID, token model.PushToken) (func(), error) {
	return s.holdPushBindingTx(ctx, func(tx pgx.Tx) error {
		return lockPushBinding(ctx, tx, userID, token)
	})
}

// HoldGuardedPushBinding checks the grant, exact binding and live push flag in one transaction (D424).
// afterGrant checks the time window before the row hold. checkRollout evaluates fresh account flags under
// both holds and must refuse absent flags. A failed rollout read returns ErrRolloutRead.
// The caller holds a slot and releases the transaction when APNs answers or before another attempt.
func (s *Store) HoldGuardedPushBinding(ctx context.Context, userID uuid.UUID, token model.PushToken,
	grant *model.Consent, afterGrant func() error, checkRollout func([]model.FeatureFlag) error) (release func(), pushEnabled bool, err error) {
	if grant == nil {
		return nil, false, ErrConsentRequired
	}
	release, err = s.holdPushBindingTx(ctx, func(tx pgx.Tx) error {
		if err := lockGrant(ctx, tx, userID, grant); err != nil {
			if errors.Is(err, ErrHealthKitConsentChanged) {
				return ErrConsentRequired
			}
			return err
		}
		if err := afterGrant(); err != nil {
			return err
		}
		if err := lockPushBinding(ctx, tx, userID, token); err != nil {
			return err
		}
		// Use the held connection: an observer waiting for this grant may occupy the other pool slot.
		rows, err := tx.Query(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key IN ($1,$2)`,
			model.FlagNutrition, model.FlagTodayRecommendation)
		if err != nil {
			return ErrRolloutRead
		}
		rollout, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.FeatureFlag, error) { return scanFlag(row) })
		if err != nil {
			return ErrRolloutRead
		}
		if err := checkRollout(rollout); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT enabled FROM feature_flags WHERE key=$1`, model.FlagPushEnabled).Scan(&pushEnabled)
		if errors.Is(err, pgx.ErrNoRows) {
			pushEnabled = true // only an explicit off switch stops a send (D416)
		} else if err != nil {
			return ErrPushFlagRead
		}
		return nil
	})
	return release, pushEnabled, err
}

func (s *Store) holdPushBindingTx(ctx context.Context, prepare func(pgx.Tx) error) (func(), error) {
	beginCtx, cancel := context.WithTimeout(ctx, PushBindingLockWait)
	tx, err := s.pool.Begin(beginCtx)
	cancel() // pgx uses this context only for acquiring a connection and sending BEGIN.
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrPushBindingBusy
	}
	if err != nil {
		return nil, err
	}
	release := sync.OnceFunc(func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	})
	if err := prepare(tx); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func lockPushBinding(ctx context.Context, tx pgx.Tx, userID uuid.UUID, token model.PushToken) error {
	_, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+PushBindingLockWait.String()+`'`)
	if err == nil {
		var one int
		err = tx.QueryRow(ctx, `SELECT 1 FROM push_tokens
			WHERE token=$1 AND user_id=$2 AND device_id=$3 AND updated_at=$4 FOR SHARE`,
			token.Token, userID, token.DeviceID, token.UpdatedAt).Scan(&one)
	}
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrPushBindingChanged
	case errors.As(err, &pgErr) && pgErr.Code == "55P03":
		return ErrPushBindingBusy
	default:
		return err
	}
}

// PushDelivered records that APNs accepted a notification for token (the
// admin view's "last success").
func (s *Store) PushDelivered(ctx context.Context, token string) error {
	_, err := s.pool.Exec(ctx, `UPDATE push_tokens SET last_success_at = now() WHERE token=$1`, token)
	return err
}

// SessionNotice is what the session and record notifications say.
type SessionNotice struct {
	Title         string
	Status        string
	EndedAt       *time.Time
	Strain        *float64
	MuscularTRIMP *float64
	Origin        string // "app" or "import": notify sends nothing for an imported session (D125)
	PRs           []PRNotice
}

// PRNotice is one record a session set, with the exercise's names.
type PRNotice struct {
	ExerciseEN, ExerciseDE string
	Kind                   string
	Value                  float64
}

// SessionNotice loads a session for its notification; ErrNotFound when it is gone.
func (s *Store) SessionNotice(ctx context.Context, userID, sessionID uuid.UUID) (SessionNotice, error) {
	var n SessionNotice
	err := s.pool.QueryRow(ctx, `SELECT title, status, ended_at, strain, muscular_trimp, origin FROM sessions
		WHERE user_id=$1 AND id=$2`, userID, sessionID).Scan(&n.Title, &n.Status, &n.EndedAt, &n.Strain, &n.MuscularTRIMP, &n.Origin)
	if errors.Is(err, pgx.ErrNoRows) {
		return n, ErrNotFound
	}
	if err != nil {
		return n, err
	}
	rows, err := s.pool.Query(ctx, `SELECT e.name_en, e.name_de, p.kind, p.value FROM personal_records p
		JOIN exercises e ON e.id = p.exercise_id WHERE p.user_id=$1 AND p.session_id=$2
		ORDER BY p.kind = 'e1rm' DESC, e.name_en, p.kind`, userID, sessionID)
	if err != nil {
		return n, err
	}
	n.PRs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PRNotice, error) {
		var p PRNotice
		err := r.Scan(&p.ExerciseEN, &p.ExerciseDE, &p.Kind, &p.Value)
		return p, err
	})
	return n, err
}

// Morning is a day's score as the morning push states it.
type Morning struct {
	Recovery  *int
	Readiness *int
	State     string
	// NoNight: the day has no night and some day data (dayWithoutNight), what the no-night alert says (D435).
	// False for a day a range rescore emptied after the morning check read it.
	NoNight bool
}

// MorningScore reads day's score at send time (not the event's copy, which a
// deferral may have outdated); ErrNotFound when the day has no score.
func (s *Store) MorningScore(ctx context.Context, userID uuid.UUID, day string) (Morning, error) {
	var m Morning
	err := s.pool.QueryRow(ctx, `SELECT d.recovery, d.readiness, d.state, `+dayWithoutNight+` FROM daily_scores d
		WHERE d.user_id=$1 AND d.day=$2::date`,
		userID, day).Scan(&m.Recovery, &m.Readiness, &m.State, &m.NoNight)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// GuardrailObservation is what one morning's brief says of the guardrail period (D380).
type GuardrailObservation struct {
	Day          string // the local day of the brief
	Availability string // the served day's complete-day availability: GREEN, YELLOW, RED, UNKNOWN; "" without the grant
	Since        string // the 14-day walk's first active day; "" when the brief has no guardrail
	Open         bool   // the walk saw no GREEN
	// LastGreen is the latest GREEN day of the brief's 14-day window, "" when it has none: a GREEN day that had
	// no brief of its own (no sync, no device) still ends the period at the next observation (code review R1).
	LastGreen string
}

// GuardrailPeriodEnds says whether the observation ends the period claimed on claimedOn: the day is GREEN,
// the window holds a GREEN day on or after the claim day, or the walk saw a GREEN (it is not open) and its period
// starts after the claim. UNKNOWN and missing days never end a period.
func GuardrailPeriodEnds(claimedOn string, o GuardrailObservation) bool {
	// A GREEN on the claim day itself (a later sync completed it) ends the period too.
	return o.Availability == periodization.AvailabilityGreen || o.LastGreen != "" && o.LastGreen >= claimedOn ||
		o.Since != "" && !o.Open && o.Since > claimedOn
}

// ObserveGuardrailPeriod follows the account's period on a morning brief, whether or not the day sends
// (D380): a GREEN day, or a walk that saw one after the claim, ends it; any other day keeps it and moves
// seen_on. A period has no timeout: it ends on a GREEN day, a withdrawal, a merge or the account's deletion,
// however long nobody observed it, so one period sends at most one alert. Without a period it does nothing.
// A nil grant (no Nutrition grant, so no availability) observes nothing, and neither does a grant that is no
// longer the current one under the lock (as ClaimGuardrail). An observation dated before the period's claim
// is a brief computed late, before the claim existed: it neither ends the period nor moves seen_on.
func (s *Store) ObserveGuardrailPeriod(ctx context.Context, user uuid.UUID, o GuardrailObservation, grant *model.Consent) error {
	if grant == nil {
		return nil
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		current, err := currentConsent(ctx, tx, user)
		if err != nil || current == nil || !sameGrant(current, grant) {
			return err
		}
		var claimedOn string
		var late bool
		err = tx.QueryRow(ctx, `SELECT claimed_on::text, $2::date < claimed_on FROM coach_guardrail_periods
			WHERE user_id=$1 FOR UPDATE`, user, o.Day).Scan(&claimedOn, &late)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && late {
			return nil
		}
		if err != nil {
			return err
		}
		if GuardrailPeriodEnds(claimedOn, o) {
			_, err = tx.Exec(ctx, `DELETE FROM coach_guardrail_periods WHERE user_id=$1`, user)
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE coach_guardrail_periods SET seen_on=GREATEST(seen_on, $2::date) WHERE user_id=$1`, user, o.Day)
		return err
	})
}

// ClaimGuardrail claims the one COACH_GUARDRAIL alert of a period (D380): the account's period row and its
// claim in notifications_sent are written in one transaction under the apply lock, which also rechecks the
// grant used by the brief and the flag. A period that exists and is not ended by this brief's walk (since,
// open) keeps its row, moves seen_on and claims nothing; an ended one is replaced. A period never times
// out (see ObserveGuardrailPeriod); notify calls ObserveGuardrailPeriod first, which ends it on a GREEN day.
func (s *Store) ClaimGuardrail(ctx context.Context, user uuid.UUID, day, since string, open bool, grant *model.Consent) (bool, error) {
	var claimed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		current, err := currentConsent(ctx, tx, user)
		if err != nil || current == nil || !sameGrant(current, grant) {
			return err
		}
		on, err := todayRecommendationOn(ctx, tx, user)
		if err != nil || !on {
			return err
		}
		if err := claimOpen(ctx, tx, user); err != nil {
			return err
		}
		var claimedOn string
		err = tx.QueryRow(ctx, `SELECT claimed_on::text FROM coach_guardrail_periods WHERE user_id=$1 FOR UPDATE`, user).Scan(&claimedOn)
		switch {
		case err == nil:
			if !GuardrailPeriodEnds(claimedOn, GuardrailObservation{Day: day, Since: since, Open: open}) {
				_, err = tx.Exec(ctx, `UPDATE coach_guardrail_periods SET seen_on=GREATEST(seen_on, $2::date) WHERE user_id=$1`, user, day)
				return err
			}
			if _, err = tx.Exec(ctx, `DELETE FROM coach_guardrail_periods WHERE user_id=$1`, user); err != nil {
				return err
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO notifications_sent (user_id,day,category) VALUES ($1,$2::date,$3)
			ON CONFLICT DO NOTHING`, user, day, model.NotifyCoachGuardrail)
		if err != nil {
			return err
		}
		// The period exists from the claim on, also when the day's claim was made before (a period that
		// ended and began again within the day).
		if _, err = tx.Exec(ctx, `INSERT INTO coach_guardrail_periods (user_id,claimed_on,seen_on) VALUES ($1,$2::date,$2::date)
			ON CONFLICT (user_id) DO NOTHING`, user, day); err != nil {
			return err
		}
		claimed = tag.RowsAffected() != 0
		return nil
	})
	return claimed, err
}
