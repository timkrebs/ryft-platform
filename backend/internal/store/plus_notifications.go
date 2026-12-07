package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/storekit"
)

// StorePlusNotification commits the deduplication marker, verified facts and
// the outbox insert together. Raw signed objects have no persistence path.
func (s *Store) StorePlusNotification(ctx context.Context, n storekit.Notification, p storekit.Transaction, r *storekit.Renewal, outcome string, now time.Time,
	previous func(uuid.UUID, []model.PlusPurchase, *time.Time) bool, emit func(pgx.Tx, uuid.UUID) error) (string, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		id := uuid.New()
		appleID, err := uuid.Parse(n.ID)
		if err != nil {
			return errors.New("invalid notification ID")
		}
		tag, err := tx.Exec(ctx, `INSERT INTO plus_notifications
  (id,notification_uuid,type,subtype,environment,signed_at,received_at,outcome) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
  ON CONFLICT (notification_uuid) DO NOTHING`, id, appleID, n.Type, n.Subtype, strings.ToLower(n.Environment), time.UnixMilli(n.SignedDate), now, outcome)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			outcome = "duplicate"
			return nil
		}
		if outcome == "applied" {
			// The token's mapping before the purchase row (lockPlusToken), then the purchase: this serializes the
			// changing facts with the pre-change read and with the deletion of the account the token names.
			if err = lockPlusToken(ctx, tx, p.Token); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO plus_purchases (original_id,unbound_since) VALUES ($1,$2) ON CONFLICT DO NOTHING`, p.OriginalID, now); err != nil {
				return err
			}
			state, err := s.plusOwnership(ctx, tx, p)
			if err != nil {
				return err
			}
			active := false
			if state.Candidate != uuid.Nil {
				facts, end, err := plusFacts(ctx, tx, state.Candidate)
				if err != nil {
					return err
				}
				active = previous(state.Candidate, facts, end)
			}
			if _, err = s.recordPlus(ctx, tx, p, r, PlusEvidence{Notification: true, At: time.UnixMilli(n.SignedDate), RefundReversed: n.Type == "REFUND_REVERSED"}, now); err != nil {
				return err
			}
			owner := state.Owner
			if p.Ownership == "PURCHASED" {
				owner, err = s.bindPlus(ctx, tx, p)
				if err != nil {
					return err
				}
			}
			if owner == uuid.Nil {
				outcome = "unbound"
			}
			if _, err = tx.Exec(ctx, `UPDATE plus_notifications SET original_id=$2,outcome=$3,previous_active=$4 WHERE id=$1`, id, p.OriginalID, outcome, active); err != nil {
				return err
			}
		} else if (outcome == "ignored" || outcome == "invalid") && p.OriginalID != "" {
			if _, err = tx.Exec(ctx, `UPDATE plus_notifications SET original_id=(SELECT original_id FROM plus_purchases WHERE original_id=$2) WHERE id=$1`, id, p.OriginalID); err != nil {
				return err
			}
		}
		return emit(tx, id)
	})
	return outcome, err
}

// ProcessPlusNotification evaluates a notification once and records that it was processed.
func (s *Store) ProcessPlusNotification(ctx context.Context, id uuid.UUID, now time.Time,
	evaluate func(uuid.UUID, []model.PlusPurchase, *time.Time) bool) (string, error) {
	transition := ""
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var user *uuid.UUID
		var previous bool
		var outcome string
		err := tx.QueryRow(ctx, `SELECT p.user_id,n.previous_active,n.outcome FROM plus_notifications n
  LEFT JOIN plus_purchases p ON p.original_id=n.original_id WHERE n.id=$1 AND n.processed_at IS NULL
  FOR UPDATE OF n`, id).Scan(&user, &previous, &outcome)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if user != nil && outcome == "applied" {
			facts, end, err := plusFacts(ctx, tx, *user)
			if err != nil {
				return err
			}
			active := evaluate(*user, facts, end)
			switch {
			case active && !previous:
				transition = "activated"
			case !active && previous:
				transition = "ended"
			default:
				transition = "unchanged"
			}
		}
		_, err = tx.Exec(ctx, `UPDATE plus_notifications SET processed_at=$2 WHERE id=$1`, id, now)
		return err
	})
	return transition, err
}

// PurgePlus removes records past the retention limits and closes expired grants.
func (s *Store) PurgePlus(ctx context.Context, now time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM outbox WHERE routing_key='plus.changed' AND
  payload->>'notification_id' IN (SELECT id::text FROM plus_notifications WHERE received_at < $1)`, now.AddDate(0, 0, -30)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM plus_notifications WHERE received_at < $1`, now.AddDate(0, 0, -30)); err != nil {
			return err
		}
		// A purchase with a pending support link waits for the link to end (done, or failed after 7 days by the
		// reconcile), so the purge never cascades into a link whose outcome at Apple is still unknown (B2 review CR6).
		if _, err := tx.Exec(ctx, `WITH expired AS MATERIALIZED (
  SELECT p.original_id FROM plus_purchases p WHERE p.user_id IS NULL AND p.unbound_since <= $1
  AND NOT EXISTS (SELECT 1 FROM plus_links l WHERE l.original_id=p.original_id AND l.state='pending')
  ORDER BY p.original_id COLLATE "C" FOR UPDATE OF p
)
DELETE FROM plus_purchases p USING expired e WHERE p.original_id=e.original_id`, now.AddDate(0, 0, -60)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE plus_grants SET ended_at=until_at,ended_reason='expired' WHERE ended_at IS NULL AND until_at <= $1`, now)
		return err
	})
}
