package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// Launch controls (D469; docs/API.md → Conventions → Launch controls): the account block (users.blocked_at) and the
// maintenance pauses (maintenance_pauses, migration 0124). Every change commits with its admin_audit row.

// BlockAccount blocks the account and writes audit in the same transaction. A blocked account stays blocked from its
// first block on (blocked_at is kept); a repeat changes nothing and is still audited. ErrNotFound when no account
// has the id. Nothing of the account is deleted.
func (s *Store) BlockAccount(ctx context.Context, id uuid.UUID, audit AuditEntry) error {
	return s.setBlocked(ctx, id, true, audit)
}

// UnblockAccount lifts the block, with its audit row in the same transaction. Idempotent and audited like BlockAccount.
func (s *Store) UnblockAccount(ctx context.Context, id uuid.UUID, audit AuditEntry) error {
	return s.setBlocked(ctx, id, false, audit)
}

func (s *Store) setBlocked(ctx context.Context, id uuid.UUID, block bool, audit AuditEntry) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE users SET blocked_at = CASE WHEN $2 THEN COALESCE(blocked_at, now()) END
			WHERE id = $1`, id, block)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if !block {
			owner := id
			if err := releaseHeldInbox(ctx, tx, &owner); err != nil {
				return err
			}
		}
		return writeAudit(ctx, tx, audit)
	})
}

// releaseHeldInbox restarts the 7-day expiry of the pending partner deliveries a block or a pause held (owner's, or
// every account's when owner is nil), in the transaction of the unblock or the resume: the hold never counts toward
// their age (provider_inbox.hold_released_at, nutrition.release_wearable; 0124). Releasing a row that was not held
// only gives it more time.
func releaseHeldInbox(ctx context.Context, tx pgx.Tx, owner *uuid.UUID) error {
	if _, err := tx.Exec(ctx, `UPDATE provider_inbox SET hold_released_at = now()
		WHERE state = 'pending' AND ($1::uuid IS NULL OR user_id = $1)`, owner); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT nutrition.release_wearable($1)`, owner)
	return err
}

// MaintenancePauses is every stored pause of a scope this build knows (model.MaintenanceScopes), by scope. A row of
// another scope is ignored: it pauses nothing here. An error is a failed read, which the callers treat as unknown
// (closed for the request's scope), never as open.
func (s *Store) MaintenancePauses(ctx context.Context) ([]model.AdminMaintenancePause, error) {
	rows, err := s.pool.Query(ctx, `SELECT scope, retry_after_sec, reason, paused_at, COALESCE(paused_by_key, ''), paused_by_user
		FROM maintenance_pauses ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	out := []model.AdminMaintenancePause{}
	var p model.AdminMaintenancePause
	var key string
	var user *uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&p.Scope, &p.RetryAfterSec, &p.Reason, &p.Since, &key, &user}, func() error {
		if model.KnownMaintenanceScope(p.Scope) {
			p.Since = p.Since.UTC()
			p.PausedBy = actorOf(key, user)
			out = append(out, p)
		}
		p, key, user = model.AdminMaintenancePause{}, "", nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PauseScope pauses scope (a model.MaintenanceScopes value; the caller checks it) with its audit row in the same
// transaction. On a paused scope it keeps paused_at and who paused it, and replaces the reason and retry_after_sec.
// The actor comes from audit (the key's fingerprint or the operator's account).
func (s *Store) PauseScope(ctx context.Context, scope string, retryAfterSec int, reason string, audit AuditEntry) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO maintenance_pauses (scope, retry_after_sec, reason, paused_by_key, paused_by_user)
			VALUES ($1, $2, $3, NULLIF($4, ''), $5)
			ON CONFLICT (scope) DO UPDATE SET retry_after_sec = EXCLUDED.retry_after_sec, reason = EXCLUDED.reason`,
			scope, retryAfterSec, reason, audit.KeyFingerprint, audit.ActorUser); err != nil {
			return err
		}
		return writeAudit(ctx, tx, audit)
	})
}

// ResumeScope ends scope's pause with its audit row in the same transaction; a scope that was not paused is no
// error (and still audited).
func (s *Store) ResumeScope(ctx context.Context, scope string, audit AuditEntry) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM maintenance_pauses WHERE scope = $1`, scope); err != nil {
			return err
		}
		if scope == model.ScopeConnections || scope == model.ScopeAll {
			if err := releaseHeldInbox(ctx, tx, nil); err != nil {
				return err
			}
		}
		return writeAudit(ctx, tx, audit)
	})
}

// ---- the workers (D469) -----------------------------------------------------------------------------------------

// AccountBlocked says whether the account is blocked; ErrNotFound when it is gone. Scoring reads it per event.
func (s *Store) AccountBlocked(ctx context.Context, id uuid.UUID) (bool, error) {
	var blocked bool
	err := s.pool.QueryRow(ctx, `SELECT blocked_at IS NOT NULL FROM users WHERE id = $1`, id).Scan(&blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return blocked, err
}

// BlockedAccounts is every blocked account, read once per tick step by the api's coaching and calibration passes,
// whose due lists come from SQL functions: one read, not one per account. An error is a failed read, which the
// callers treat as "any account may be blocked" (the step does nothing).
func (s *Store) BlockedAccounts(ctx context.Context) (map[uuid.UUID]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users WHERE blocked_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// DeferredEvent is one row of scoring_deferred: an event scoring received while its scope was paused or its
// account blocked, kept as its JSON.
type DeferredEvent struct {
	ID         string
	User       uuid.UUID
	Event      []byte
	ReceivedAt time.Time
}

// DeferredCursor is where a read of DeferredScoring continues: after the row with this received_at and event_id.
// The zero cursor starts at the oldest row.
type DeferredCursor struct {
	At time.Time
	ID string
}

// After is the cursor just past row.
func (e DeferredEvent) After() DeferredCursor { return DeferredCursor{At: e.ReceivedAt, ID: e.ID} }

// DeferScoring keeps an event for after the pause or the block. id is the event's (a redelivery is the same row:
// ON CONFLICT DO NOTHING keeps the first, with its received_at); event is its JSON. ErrNotFound when the account is
// gone (nothing to keep: its deletion took its scores).
func (s *Store) DeferScoring(ctx context.Context, id string, user uuid.UUID, event []byte) error {
	var kept bool
	err := s.pool.QueryRow(ctx, `WITH ins AS (
			INSERT INTO scoring_deferred (event_id, user_id, event) SELECT $1, u.id, $3::jsonb FROM users u WHERE u.id = $2
			ON CONFLICT (event_id) DO NOTHING RETURNING 1)
		SELECT EXISTS (SELECT 1 FROM ins) OR EXISTS (SELECT 1 FROM scoring_deferred WHERE event_id = $1)`,
		id, user, string(event)).Scan(&kept)
	if err == nil && !kept {
		return ErrNotFound
	}
	return err
}

// DeferredScoring is up to limit deferred events of accounts that are not blocked, oldest first (received_at, then
// event_id), after the cursor: what the pass drains while scoring is not paused, page by page, so rows that fail
// stay behind it and never hold back the rest. A blocked account's rows stay until the unblock; a deleted
// account's went with it (ON DELETE CASCADE).
func (s *Store) DeferredScoring(ctx context.Context, after DeferredCursor, limit int) ([]DeferredEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.event_id, d.user_id, d.event::text, d.received_at FROM scoring_deferred d
		JOIN users u ON u.id = d.user_id WHERE u.blocked_at IS NULL AND (d.received_at, d.event_id) > ($1::timestamptz, $2::text)
		ORDER BY d.received_at, d.event_id LIMIT $3`, after.At, after.ID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (DeferredEvent, error) {
		var e DeferredEvent
		var raw string
		err := r.Scan(&e.ID, &e.User, &raw, &e.ReceivedAt)
		e.Event = []byte(raw)
		return e, err
	})
}

// OldestDeferredScoring is the age of the oldest deferred event of an account that is not blocked (0 without
// one): what the drain still owes. It grows during a scoring pause and should fall after the resume; a blocked
// account's rows are left out, they wait by design.
func (s *Store) OldestDeferredScoring(ctx context.Context) (time.Duration, error) {
	var secs float64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(EXTRACT(EPOCH FROM now() - min(d.received_at)), 0)::float8
		FROM scoring_deferred d JOIN users u ON u.id = d.user_id WHERE u.blocked_at IS NULL`).Scan(&secs)
	return time.Duration(secs * float64(time.Second)), err
}

// DropDeferredScoring deletes a deferred event once its replay succeeded. A crash before it replays the event on
// the next pass again, which the handler's idempotence makes harmless (D100).
func (s *Store) DropDeferredScoring(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM scoring_deferred WHERE event_id = $1`, id)
	return err
}
