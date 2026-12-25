package store

import (
	"context"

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
		return writeAudit(ctx, tx, audit)
	})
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
		return writeAudit(ctx, tx, audit)
	})
}
