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

// PlusEvidence describes which Apple source confirms a purchase period.
type PlusEvidence struct {
	Notification   bool
	Status         int
	At             time.Time
	RefundReversed bool
}

// PlusState contains normalized facts, the current binding and the verified candidate owner.
type PlusState struct {
	Purchase         model.PlusPurchase
	Owner, Candidate uuid.UUID
}

// PlusToken mints the account’s own token on the first request.
func (s *Store) PlusToken(ctx context.Context, user uuid.UUID) (uuid.UUID, error) {
	var token uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO plus_tokens (token,user_id) VALUES ($1,$2)
 ON CONFLICT (user_id) WHERE own DO UPDATE SET own=true RETURNING token`, uuid.New(), user).Scan(&token)
	return token, err
}

func plusTokenOwner(ctx context.Context, tx pgx.Tx, token string) (uuid.UUID, error) {
	id := parsePlusToken(token)
	if id == nil {
		return uuid.Nil, nil
	}
	var user uuid.UUID
	err := tx.QueryRow(ctx, `SELECT user_id FROM plus_tokens WHERE token=$1 FOR SHARE`, id).Scan(&user)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return user, err
}

// lockPlusToken locks the mapping of the token a transaction carries, FOR SHARE, before any row of the purchase.
// An account's deletion locks its mappings FOR UPDATE before it looks for its purchases (erasePlus), so a write
// carrying its token either commits before that search runs and is erased with it, or waits and then finds the
// mapping gone: what it stores is unbound and its token names nobody, as after the deletion (RFT-144 Codex r2
// finding 3). Every purchase write calls it first: recordPlus and StorePlusNotification.
func lockPlusToken(ctx context.Context, tx pgx.Tx, token string) error {
	id := parsePlusToken(token)
	if id == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM plus_tokens WHERE token=$1 FOR SHARE`, id)
	return err
}

func nullableMillis(ms int64) *time.Time {
	if ms <= 0 {
		return nil
	}
	at := time.UnixMilli(ms).UTC()
	return &at
}

// RecordPlus writes just the verified transaction and renewal facts.
func (s *Store) RecordPlus(ctx context.Context, p storekit.Transaction, r *storekit.Renewal, e PlusEvidence, now time.Time) (PlusState, error) {
	var state PlusState
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		state, err = s.recordPlus(ctx, tx, p, r, e, now)
		return err
	})
	return state, err
}

func (s *Store) recordPlus(ctx context.Context, tx pgx.Tx, p storekit.Transaction, r *storekit.Renewal, e PlusEvidence, now time.Time) (PlusState, error) {
	if err := lockPlusToken(ctx, tx, p.Token); err != nil {
		return PlusState{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO plus_purchases (original_id,unbound_since) VALUES ($1,$2) ON CONFLICT DO NOTHING`, p.OriginalID, now); err != nil {
		return PlusState{}, err
	}
	if err := lockPlusPurchase(ctx, tx, p.OriginalID); err != nil {
		return PlusState{}, err
	}
	if e.Status != 0 {
		// Apple's status API answered: the reconcile reads when it last did (PlusReconcileItems). The answer covers
		// its own period and the older ones, so it counts only when no later period is stored: a stale answer about
		// an older period leaves a newer ended one in the reconcile (RFT-144 Codex r2 finding 7).
		if _, err := tx.Exec(ctx, `UPDATE plus_purchases SET apple_answered_at=$2 WHERE original_id=$1
 AND NOT EXISTS (SELECT 1 FROM plus_transactions t WHERE t.original_id=$1
   AND (t.purchase_at,t.transaction_id COLLATE "C") > ($3::timestamptz,$4::text COLLATE "C"))`,
			p.OriginalID, now, time.UnixMilli(p.PurchaseDate).UTC(), p.ID); err != nil {
			return PlusState{}, err
		}
	}
	var state PlusState
	var err error
	purchaseAt, signedAt := time.UnixMilli(p.PurchaseDate).UTC(), time.UnixMilli(p.SignedDate).UTC()
	expiry, revoked := nullableMillis(p.ExpiresDate), nullableMillis(p.RevocationDate)
	if e.RefundReversed {
		revoked = nil
	}
	if e.At.IsZero() {
		e.At = signedAt
	}
	var token *uuid.UUID
	if parsed, err := uuid.Parse(p.Token); err == nil && parsed != uuid.Nil {
		token = &parsed
	}
	trusted := e.Notification || e.Status != 0
	fresh := !purchaseAt.Before(now.Add(-24 * time.Hour))
	_, err = tx.Exec(ctx, `INSERT INTO plus_transactions
 (transaction_id,original_id,product,environment,ownership,app_account_token,purchase_at,signed_at,recorded_at,expires_at,revoked_at,confirmed,renewal_confirmed,apple_status,evidence_at,refund_reversed_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,CASE WHEN $13 THEN $15::timestamptz END,CASE WHEN $16 THEN $15::timestamptz END)
 ON CONFLICT (transaction_id) DO UPDATE SET
 product=CASE WHEN excluded.signed_at > plus_transactions.signed_at THEN excluded.product ELSE plus_transactions.product END,
 ownership=CASE WHEN excluded.signed_at > plus_transactions.signed_at THEN excluded.ownership ELSE plus_transactions.ownership END,
 app_account_token=CASE WHEN excluded.signed_at > plus_transactions.signed_at THEN excluded.app_account_token ELSE plus_transactions.app_account_token END,
 expires_at=CASE WHEN excluded.signed_at > plus_transactions.signed_at THEN excluded.expires_at ELSE plus_transactions.expires_at END,
 revoked_at=CASE WHEN $16 AND (plus_transactions.evidence_at IS NULL OR $15 >= plus_transactions.evidence_at)
                      AND (plus_transactions.revoked_at IS NULL OR plus_transactions.revoked_at <= $15) THEN NULL
                 WHEN NOT $16 AND excluded.signed_at > plus_transactions.signed_at AND (plus_transactions.refund_reversed_at IS NULL
                      OR excluded.revoked_at IS NULL OR excluded.revoked_at > plus_transactions.refund_reversed_at)
                 THEN excluded.revoked_at
                 ELSE plus_transactions.revoked_at END,
 refund_reversed_at=CASE WHEN $16 AND (plus_transactions.evidence_at IS NULL OR $15 >= plus_transactions.evidence_at)
                          AND (plus_transactions.revoked_at IS NULL OR plus_transactions.revoked_at <= $15)
                          THEN $15 ELSE plus_transactions.refund_reversed_at END,
 signed_at=GREATEST(excluded.signed_at,plus_transactions.signed_at),
 confirmed=plus_transactions.confirmed OR (excluded.renewal_confirmed AND ($14<>0 OR $15 > plus_transactions.recorded_at)),
 renewal_confirmed=plus_transactions.renewal_confirmed OR (excluded.renewal_confirmed AND ($14<>0 OR $15 > plus_transactions.recorded_at)),
 apple_status=CASE WHEN excluded.renewal_confirmed AND (plus_transactions.evidence_at IS NULL OR $15 >= plus_transactions.evidence_at)
                   THEN excluded.apple_status ELSE plus_transactions.apple_status END,
 evidence_at=GREATEST(plus_transactions.evidence_at,excluded.evidence_at)
 WHERE plus_transactions.original_id=excluded.original_id`,
		p.ID, p.OriginalID, p.Product, strings.ToLower(p.Environment), p.Ownership, token, purchaseAt, signedAt, now, expiry, revoked, trusted || fresh, trusted, e.Status, e.At, e.RefundReversed)
	if err != nil {
		return state, err
	}
	if e.Notification {
		if _, err = tx.Exec(ctx, `UPDATE plus_transactions SET confirmed=true,renewal_confirmed=true
  WHERE original_id=$1 AND (purchase_at,transaction_id COLLATE "C") < ($2::timestamptz,$3::text COLLATE "C")
  AND recorded_at < $4 AND NOT renewal_confirmed`, p.OriginalID, purchaseAt, p.ID, e.At); err != nil {
			return state, err
		}
	}
	if r != nil {
		_, err = tx.Exec(ctx, `INSERT INTO plus_renewals (original_id,signed_at,will_renew,billing_retry,grace_end) VALUES ($1,$2,$3,$4,$5)
  ON CONFLICT (original_id) DO UPDATE SET signed_at=excluded.signed_at,will_renew=excluded.will_renew,billing_retry=excluded.billing_retry,grace_end=excluded.grace_end
  WHERE excluded.signed_at>plus_renewals.signed_at`, p.OriginalID, time.UnixMilli(r.SignedDate), *r.AutoRenewStatus == 1, r.BillingRetry, nullableMillis(r.GraceEnd))
		if err != nil {
			return state, err
		}
	}
	p, err = latestPlusToken(ctx, tx, p)
	if err != nil {
		return state, err
	}
	state, err = s.plusOwnership(ctx, tx, p)
	if err != nil {
		return state, err
	}
	state.Purchase, err = readPlusPurchase(ctx, tx, p.OriginalID)
	return state, err
}

func lockPlusPurchase(ctx context.Context, tx pgx.Tx, id string) error {
	return tx.QueryRow(ctx, `SELECT original_id FROM plus_purchases WHERE original_id=$1 FOR UPDATE`, id).Scan(&id)
}

// plusOwnership reads who holds the purchase and who the token names (D365 rule 1).
func (s *Store) plusOwnership(ctx context.Context, tx pgx.Tx, p storekit.Transaction) (PlusState, error) {
	var state PlusState
	var owner *uuid.UUID
	var later bool
	err := tx.QueryRow(ctx, `SELECT user_id,(bound_purchase_at IS NULL OR (bound_purchase_at,bound_transaction_id COLLATE "C") < ($2::timestamptz,$3::text COLLATE "C"))
 FROM plus_purchases WHERE original_id=$1 FOR UPDATE`, p.OriginalID, time.UnixMilli(p.PurchaseDate), p.ID).Scan(&owner, &later)
	if err != nil {
		return state, err
	}
	if owner != nil {
		state.Owner = *owner
	}
	state.Candidate = state.Owner
	if later || owner == nil {
		user, err := plusTokenOwner(ctx, tx, p.Token)
		if err != nil {
			return state, err
		}
		if user != uuid.Nil {
			state.Candidate = user
		}
	}
	return state, nil
}

// BindPlus conditionally applies the token's ownership in a short database transaction.
func (s *Store) BindPlus(ctx context.Context, p storekit.Transaction) (uuid.UUID, error) {
	var owner uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		owner, err = s.bindPlus(ctx, tx, p)
		return err
	})
	return owner, err
}

// BindPlusFor rechecks the verified state and owner under the purchase row lock
// before an app submission can bind it, including after a status API round trip.
func (s *Store) BindPlusFor(ctx context.Context, p storekit.Transaction, user uuid.UUID, mayBind func(PlusState, bool) bool) (PlusState, error) {
	var state PlusState
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockPlusPurchase(ctx, tx, p.OriginalID); err != nil {
			return err
		}
		var err error
		p, err = latestPlusToken(ctx, tx, p)
		if err != nil {
			return err
		}
		state, err = s.plusOwnership(ctx, tx, p)
		if err != nil {
			return err
		}
		state.Purchase, err = readPlusPurchase(ctx, tx, p.OriginalID)
		if err != nil {
			return err
		}
		listed, err := plusSandboxListed(ctx, tx, user, true)
		if err != nil || !mayBind(state, listed) || state.Candidate != user {
			return err
		}
		state.Owner, err = s.bindPlus(ctx, tx, p)
		return err
	})
	return state, err
}

// A restore of an older period cannot use its former token to claim a
// purchase whose later recorded period names a live account.
func latestPlusToken(ctx context.Context, tx pgx.Tx, p storekit.Transaction) (storekit.Transaction, error) {
	var token *string
	var purchaseAt time.Time
	err := tx.QueryRow(ctx, `SELECT t.transaction_id,t.purchase_at,t.app_account_token::text
 FROM plus_transactions t WHERE t.original_id=$1 AND
 ((t.transaction_id=$2 AND t.signed_at >= $3) OR
 ((t.purchase_at,t.transaction_id COLLATE "C") > ($4::timestamptz,$2::text COLLATE "C")
 AND t.ownership='PURCHASED' AND EXISTS (SELECT 1 FROM plus_tokens pt WHERE pt.token=t.app_account_token)))
 ORDER BY t.purchase_at DESC,t.transaction_id COLLATE "C" DESC LIMIT 1`,
		p.OriginalID, p.ID, time.UnixMilli(p.SignedDate), time.UnixMilli(p.PurchaseDate)).Scan(&p.ID, &purchaseAt, &token)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p.PurchaseDate = purchaseAt.UnixMilli()
	p.Token = ""
	if token != nil {
		p.Token = *token
	}
	return p, nil
}

func (s *Store) bindPlus(ctx context.Context, tx pgx.Tx, p storekit.Transaction) (uuid.UUID, error) {
	if err := lockPlusPurchase(ctx, tx, p.OriginalID); err != nil {
		return uuid.Nil, err
	}
	p, err := latestPlusToken(ctx, tx, p)
	if err != nil {
		return uuid.Nil, err
	}
	state, err := s.plusOwnership(ctx, tx, p)
	if err != nil || state.Candidate == uuid.Nil {
		return state.Candidate, err
	}
	_, err = tx.Exec(ctx, `UPDATE plus_purchases SET user_id=$2,unbound_since=NULL,bound_purchase_at=$3,bound_transaction_id=$4
 WHERE original_id=$1 AND (user_id IS NULL OR bound_purchase_at IS NULL OR
 (bound_purchase_at,bound_transaction_id COLLATE "C") < ($3::timestamptz,$4::text COLLATE "C"))
 AND EXISTS (SELECT 1 FROM plus_tokens WHERE user_id=$2 AND token=$5)`,
		p.OriginalID, state.Candidate, time.UnixMilli(p.PurchaseDate), p.ID, parsePlusToken(p.Token))
	return state.Candidate, err
}

func parsePlusToken(token string) *uuid.UUID {
	id, err := uuid.Parse(token)
	if err != nil || id == uuid.Nil {
		return nil
	}
	return &id
}

type plusReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readPlusPurchase(ctx context.Context, db plusReader, id string) (model.PlusPurchase, error) {
	p := model.PlusPurchase{ID: id}
	rows, err := db.Query(ctx, `SELECT transaction_id,product,environment,ownership,purchase_at,signed_at,recorded_at,expires_at,revoked_at,confirmed,renewal_confirmed,apple_status
 FROM plus_transactions WHERE original_id=$1`, id)
	if err != nil {
		return p, err
	}
	p.Periods, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.PlusPeriod, error) {
		var x model.PlusPeriod
		err := row.Scan(&x.ID, &x.Product, &x.Environment, &x.Ownership, &x.PurchaseAt, &x.SignedAt, &x.RecordedAt, &x.ExpiresAt, &x.RevokedAt, &x.Confirmed, &x.RenewalConfirmed, &x.Status)
		return x, err
	})
	if err != nil {
		return p, err
	}
	r := &p.Renewal
	err = db.QueryRow(ctx, `SELECT signed_at,will_renew,billing_retry,grace_end FROM plus_renewals WHERE original_id=$1`, id).Scan(&r.SignedAt, &r.WillRenew, &r.BillingRetry, &r.GraceEnd)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	err = db.QueryRow(ctx, `SELECT COALESCE(pt.user_id<>p.user_id AND
 (p.bound_purchase_at IS NULL OR (t.purchase_at,t.transaction_id COLLATE "C") >
 (p.bound_purchase_at,p.bound_transaction_id COLLATE "C")),false)
 FROM plus_purchases p LEFT JOIN LATERAL
 (SELECT transaction_id,purchase_at,app_account_token FROM plus_transactions WHERE original_id=p.original_id
 ORDER BY purchase_at DESC,transaction_id COLLATE "C" DESC LIMIT 1) t ON true
 LEFT JOIN plus_tokens pt ON pt.token=t.app_account_token WHERE p.original_id=$1`, id).Scan(&p.TokenConflicts)
	return p, err
}

// PlusAccountFacts are the account's verified purchases, current grant and sandbox membership.
type PlusAccountFacts struct {
	Purchases []model.PlusPurchase
	Grant     *time.Time
	Listed    bool
}

// PlusFacts reads the account's entitlement inputs in one snapshot.
func (s *Store) PlusFacts(ctx context.Context, user uuid.UUID) (PlusAccountFacts, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return PlusAccountFacts{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return plusFacts(ctx, tx, user)
}

func plusFacts(ctx context.Context, db plusReader, user uuid.UUID) (PlusAccountFacts, error) {
	ids, err := plusPurchaseIDs(ctx, db, user, false)
	if err != nil {
		return PlusAccountFacts{}, err
	}
	return readPlusFacts(ctx, db, user, ids, false)
}

func plusPurchaseIDs(ctx context.Context, db plusReader, user uuid.UUID, lock bool) ([]string, error) {
	query := `SELECT original_id FROM plus_purchases WHERE user_id=$1`
	if lock {
		// Match the byte order used for multiple purchases by support, erasure and purge.
		query += ` ORDER BY original_id COLLATE "C" FOR SHARE`
	} else {
		query += ` ORDER BY original_id`
	}
	rows, err := db.Query(ctx, query, user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func readPlusFacts(ctx context.Context, db plusReader, user uuid.UUID, ids []string, lock bool) (PlusAccountFacts, error) {
	facts := PlusAccountFacts{Purchases: make([]model.PlusPurchase, 0, len(ids))}
	for _, id := range ids {
		p, err := readPlusPurchase(ctx, db, id)
		if err != nil {
			return PlusAccountFacts{}, err
		}
		facts.Purchases = append(facts.Purchases, p)
	}
	// The partial unique index allows one current grant. WritePlusGrant locks
	// the users row before inserting or ending a grant. The row lock here
	// also coordinates with the purge of an expired grant.
	query := `SELECT until_at FROM plus_grants WHERE user_id=$1 AND ended_at IS NULL`
	if lock {
		query += ` FOR SHARE`
	}
	if err := db.QueryRow(ctx, query, user).Scan(&facts.Grant); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PlusAccountFacts{}, err
	}
	listed, err := plusSandboxListed(ctx, db, user, lock)
	facts.Listed = listed
	return facts, err
}
