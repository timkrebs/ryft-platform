package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// erasePlus is eraseUser's Plus step (D362, the owner's decision of 2026-12-04): everything Plus holds for the
// account goes, and nothing is kept in its place (no hash, no digest, no tombstone).
//
// First it locks the account's token mappings. Every purchase write locks the mapping of the token it carries before
// any row of the purchase (lockPlusToken: recordPlus, StorePlusNotification), so a write that recorded a purchase
// carrying one of these tokens has committed before the search below, which then sees it; a later one waits for this
// transaction, finds the mapping gone and stores an unbound purchase whose token names nobody, as any write after the
// deletion does (RFT-144 Codex r2 finding 3). Then, under the purchase row locks, taken in original_id order as every
// other writer takes them, each purchase that holds the account or one of its tokens:
//   - bound to the account, or unbound with a period carrying one of its tokens: deleted with its periods, renewal
//     facts, notifications and links (the cascade), and the pending events of those notifications. An unbound
//     purchase goes whole, with a later period another account's token may carry and that account's pending link:
//     that account's next submission, Apple's next notification or support binds it again (D365 rule 1);
//   - bound to another account, with a period carrying one of its tokens: the token is removed from that period.
//
// The tokens, grants and links themselves go in eraseUser's list. A merge has moved the purchases and tokens away
// before it erases the source account, so it finds none of this. A later account on the same Apple ID binds a
// still-paid period again by the normal submission (D365 rule 1).
func erasePlus(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT token FROM plus_tokens WHERE user_id=$1 ORDER BY token FOR UPDATE`, user); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT original_id,user_id FROM plus_purchases
 WHERE user_id=$1 OR original_id IN (SELECT original_id FROM plus_transactions
   WHERE app_account_token IN (SELECT token FROM plus_tokens WHERE user_id=$1))
 ORDER BY original_id COLLATE "C" FOR UPDATE`, user)
	if err != nil {
		return err
	}
	type held struct {
		id    string
		owner *uuid.UUID
	}
	purchases, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
		var h held
		err := row.Scan(&h.id, &h.owner)
		return h, err
	})
	if err != nil {
		return err
	}
	var erased, others []string
	for _, p := range purchases {
		if p.owner != nil && *p.owner != user {
			others = append(others, p.id) // another account's purchase: only the token goes
			continue
		}
		erased = append(erased, p.id)
	}
	if len(erased) > 0 {
		if _, err = tx.Exec(ctx, `DELETE FROM outbox WHERE routing_key='plus.changed' AND payload->>'notification_id' IN (
 SELECT id::text FROM plus_notifications WHERE original_id = ANY($1))`, erased); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM plus_purchases WHERE original_id = ANY($1) AND (user_id IS NULL OR user_id=$2)`, erased, user); err != nil {
			return err
		}
	}
	if len(others) > 0 {
		if _, err = tx.Exec(ctx, `UPDATE plus_transactions SET app_account_token=NULL
 WHERE original_id = ANY($1) AND app_account_token IN (SELECT token FROM plus_tokens WHERE user_id=$2)`, others, user); err != nil {
			return err
		}
	}
	return nil
}
