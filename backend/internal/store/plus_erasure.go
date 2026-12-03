package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// plusErasureContext domain-separates the erasure hash from any other use of the key.
const plusErasureContext = "ryft plus erased v1\x00"

// WithPlusErasureKey sets the key of the erasure hash (D362, PLUS_ERASURE_KEY) and returns s. Without a key
// (nil or empty) an account's deletion erases its purchases without leaving a hash, and no purchase counts as erased.
func (s *Store) WithPlusErasureKey(key []byte) *Store {
	s.plusKey = append([]byte(nil), key...)
	return s
}

// plusHash is the keyed hash of an original transaction ID, nil without a key.
func (s *Store) plusHash(originalID string) []byte {
	if len(s.plusKey) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, s.plusKey)
	mac.Write([]byte(plusErasureContext + originalID))
	return mac.Sum(nil)
}

// plusErased reports whether the purchase's account was deleted and its hash is still held: while it is, no token
// binds the purchase (D365 rule 1 is suspended); only support's link does, and it removes the hash.
func (s *Store) plusErased(ctx context.Context, tx pgx.Tx, originalID string) (bool, error) {
	hash := s.plusHash(originalID)
	if hash == nil {
		return false, nil
	}
	var erased bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM plus_erased WHERE hash=$1)`, hash).Scan(&erased)
	return erased, err
}

// erasePlusPurchases is eraseUser's Plus step, run before the account's tokens go. Under one set of purchase row
// locks, taken in original_id order as every other writer takes them, it handles each purchase that holds the
// account or one of its tokens (B2 review r1 SR9):
//   - bound to the account: its hash is kept (the cascade of the account's deletion removes the rows);
//   - unbound, with a transaction carrying one of the account's tokens: deleted with its facts and, with a key,
//     hashed, so it does not keep the raw IDs and the token for the 60 days of an unbound record;
//   - bound to another account, with a transaction carrying one of the account's tokens: the token is removed
//     from that transaction.
//
// The hash row holds nothing else: no account and no time (SR8). A merge has moved purchases and tokens away
// before it erases the source account, so it finds none of this. Without a key nothing is hashed.
func (s *Store) erasePlusPurchases(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT original_id,user_id FROM plus_purchases
 WHERE user_id=$1 OR original_id IN (SELECT original_id FROM plus_transactions
   WHERE app_account_token IN (SELECT token FROM plus_tokens WHERE user_id=$1))
 ORDER BY original_id FOR UPDATE`, user)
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
	var unbound, others []string
	for _, p := range purchases {
		switch {
		case p.owner == nil:
			unbound = append(unbound, p.id)
		case *p.owner != user:
			others = append(others, p.id) // another account's purchase: no hash, only the token goes
			continue
		}
		if hash := s.plusHash(p.id); hash != nil {
			if _, err = tx.Exec(ctx, `INSERT INTO plus_erased (hash) VALUES ($1) ON CONFLICT DO NOTHING`, hash); err != nil {
				return err
			}
		}
	}
	if len(unbound) > 0 {
		// The pending events of the notifications that go with them (the bound ones' are deleted by eraseUser).
		if _, err = tx.Exec(ctx, `DELETE FROM outbox WHERE routing_key='plus.changed' AND payload->>'notification_id' IN (
 SELECT id::text FROM plus_notifications WHERE original_id = ANY($1))`, unbound); err != nil {
			return err
		}
		// The transactions, renewals, notifications and links cascade.
		if _, err = tx.Exec(ctx, `DELETE FROM plus_purchases WHERE original_id = ANY($1) AND user_id IS NULL`, unbound); err != nil {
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

// forgetPlusErasure removes the purchase's hash once support's link bound it again.
func (s *Store) forgetPlusErasure(ctx context.Context, tx pgx.Tx, originalID string) error {
	hash := s.plusHash(originalID)
	if hash == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `DELETE FROM plus_erased WHERE hash=$1`, hash)
	return err
}
