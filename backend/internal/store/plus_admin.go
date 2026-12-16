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

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/storekit"
)

// PlusActor names the operator who created or ended a grant.
type PlusActor struct {
	Kind, Key string
	User      *uuid.UUID
}

// WritePlusGrant replaces or ends the current grant and records its history.
func (s *Store) WritePlusGrant(ctx context.Context, user uuid.UUID, until *time.Time, reason string, note *string, actor PlusActor, now time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, user).Scan(&user); err != nil {
			return err
		}
		ended := "revoked"
		if until != nil {
			ended = "replaced"
		}
		if _, err := tx.Exec(ctx, `UPDATE plus_grants SET ended_at=LEAST(until_at,$2), ended_reason=CASE WHEN until_at <= $2 THEN 'expired' ELSE $3 END,
  ended_kind=CASE WHEN until_at > $2 THEN $4 END,
  ended_actor_user=CASE WHEN until_at > $2 THEN (SELECT id FROM users WHERE id=$5) END,
  ended_actor_key=CASE WHEN until_at > $2 THEN NULLIF($6,'') END
  WHERE user_id=$1 AND ended_at IS NULL`, user, now, ended, actor.Kind, actor.User, actor.Key); err != nil {
			return err
		}
		if until == nil {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO plus_grants (id,user_id,until_at,reason,note,created_at,created_kind,created_actor_user,created_actor_key)
  VALUES ($1,$2,$3,$4,$5,$6,$7,(SELECT id FROM users WHERE id=$8),NULLIF($9,''))`, uuid.New(), user, until, reason, note, now, actor.Kind, actor.User, actor.Key)
		return err
	})
}

// UnbindPlus releases one purchase from the account that holds it.
func (s *Store) UnbindPlus(ctx context.Context, user uuid.UUID, id string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE plus_purchases SET user_id=NULL,unbound_since=$3
 WHERE original_id=$1 AND user_id=$2`, id, user, now)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ErrPlusOwner signals a conflicting binding, token owner or pending link.
var ErrPlusOwner = errors.New("plus purchase belongs to another account")

// BeginPlusLinks checks both owners and creates the pending links atomically.
func (s *Store) BeginPlusLinks(ctx context.Context, user uuid.UUID, items []storekit.Transaction, audit AuditEntry, now time.Time) ([]bool, error) {
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int { return strings.Compare(items[i].OriginalID, items[j].OriginalID) })
	resume := make([]bool, len(items))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, i := range order {
			var err error
			resume[i], err = s.beginPlusLink(ctx, tx, user, items[i], now)
			if err != nil {
				return err
			}
		}
		return writeAudit(ctx, tx, audit)
	})
	return resume, err
}

func (s *Store) beginPlusLink(ctx context.Context, tx pgx.Tx, user uuid.UUID, p storekit.Transaction, now time.Time) (bool, error) {
	state, err := s.plusOwnership(ctx, tx, p) // locks the purchase row
	if err != nil {
		return false, err
	}
	appleOwner, err := plusTokenOwner(ctx, tx, p.Token)
	if err != nil {
		return false, err
	}
	// Apple's answer can be an older period naming nobody while a later stored one names a live account: that
	// account owns the purchase too (D365's order of answers), and no write to Apple may follow.
	latestOwner, err := plusLaterOwner(ctx, tx, p)
	if err != nil {
		return false, err
	}
	if (state.Owner != uuid.Nil && state.Owner != user) || (appleOwner != uuid.Nil && appleOwner != user) ||
		(latestOwner != uuid.Nil && latestOwner != user) {
		return false, ErrPlusOwner
	}
	var target uuid.UUID
	var link string
	err = tx.QueryRow(ctx, `SELECT user_id,state FROM plus_links WHERE original_id=$1`, p.OriginalID).Scan(&target, &link)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if link == "pending" && target != user {
		return false, ErrPlusOwner
	}
	if target == user && (link == "pending" || (link == "done" && state.Owner == user && appleOwner == user)) {
		return appleOwner == user, nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO plus_links(original_id,user_id,state,created_at,updated_at) VALUES ($1,$2,'pending',$3,$3)
 ON CONFLICT (original_id) DO UPDATE SET user_id=excluded.user_id,state='pending',created_at=excluded.created_at,updated_at=excluded.updated_at`, p.OriginalID, user, now)
	return false, err
}

// plusLaterOwner is the live account D365 rule 1 names relative to Apple's verified transaction p, the rule the
// app's binding applies (latestPlusToken): the latest later PURCHASED period that carries a live account's token, else
// p itself (its stored version when that is as new as Apple's). uuid.Nil when that token names no live account. A
// later period naming nobody does not hide an earlier later one that names somebody (RFT-144 Codex r2 finding 5).
// Begin and finish of a support link ask the same question, so a token stored between them is seen by both the same
// way (B2 review CR14).
func plusLaterOwner(ctx context.Context, tx pgx.Tx, p storekit.Transaction) (uuid.UUID, error) {
	p, err := latestPlusToken(ctx, tx, p)
	if err != nil {
		return uuid.Nil, err
	}
	return plusTokenOwner(ctx, tx, p.Token)
}

// FinishPlusLink ends a pending link and binds the purchase when Apple accepted the token. p is Apple's verified
// transaction the link is anchored on (the one its begin checked, or Apple's current one); only its original ID
// counts when the link failed.
func (s *Store) FinishPlusLink(ctx context.Context, user uuid.UUID, p storekit.Transaction, success bool, now time.Time, audit *AuditEntry) error {
	id := p.OriginalID
	lost := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockPlusPurchase(ctx, tx, id); err != nil {
			return err
		}
		var state string
		if err := tx.QueryRow(ctx, `SELECT state FROM plus_links WHERE original_id=$1 AND user_id=$2`, id, user).Scan(&state); err != nil {
			return err
		}
		if state == "done" && success {
			return nil
		}
		if state != "pending" {
			return ErrPlusOwner
		}
		state = "failed"
		if success {
			// A token of another live account stored since the link began (step 2 to step 4) names the owner: the
			// link fails and binds nothing.
			other, err := plusLaterOwner(ctx, tx, p)
			if err != nil {
				return err
			}
			lost = other != uuid.Nil && other != user
			if !lost {
				tag, err := tx.Exec(ctx, `UPDATE plus_purchases SET user_id=$2,unbound_since=NULL,
   (bound_purchase_at,bound_transaction_id)=(SELECT purchase_at,transaction_id FROM plus_transactions
   WHERE original_id=$1 ORDER BY purchase_at DESC,transaction_id COLLATE "C" DESC LIMIT 1)
   WHERE original_id=$1 AND (user_id IS NULL OR user_id=$2)`, id, user)
				if err != nil {
					return err
				}
				lost = tag.RowsAffected() == 0
			}
			if !lost {
				state = "done"
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE plus_links SET state=$3,updated_at=$4 WHERE original_id=$1 AND user_id=$2`, id, user, state, now); err != nil {
			return err
		}
		if audit != nil {
			entry := *audit
			// The audit outlives the account: no transaction reference (D365, Support's link).
			entry.Details = map[string]any{"outcome": state}
			return writeAudit(ctx, tx, entry)
		}
		return nil
	})
	if err == nil && lost {
		return ErrPlusOwner
	}
	return err
}

// PlusLink tracks a support attempt to link a verified purchase.
type PlusLink struct {
	ID      string    `json:"original_transaction_id"`
	User    uuid.UUID `json:"-"`
	State   string    `json:"state"`
	Created time.Time `json:"created_at"`
	Updated time.Time `json:"updated_at"`
}

// PlusReconcileItem identifies a bound purchase to check with Apple.
type PlusReconcileItem struct{ ID, Environment string }

// PlusReconcileItems lists subscriptions with current or provisional periods, and those whose period (or billing
// grace) has ended until Apple has answered successfully after that end: a renewal charged without a notification
// reaching us is found by the next answer (RFT-144 Codex r1 X3, D378). A purchase Apple last reported in billing
// retry (apple_status 3) stays in until Apple's status changes, even after one answer past the end: its recovery may
// arrive without a notification (B2 review CR13).
//
// At most limit purchases, the ones Apple was asked about longest ago first, and none asked within the last
// 20 hours: every tick takes a small batch, so each purchase is checked about once a day however many there are,
// and no tick waits on Apple for long (B2 review CR2). A call that failed marks the purchase as asked
// (MarkPlusReconciled) but leaves apple_answered_at, so the purchase is asked again the next day.
func (s *Store) PlusReconcileItems(ctx context.Context, now time.Time, limit int) ([]PlusReconcileItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.original_id,t.environment FROM plus_purchases p
 JOIN LATERAL (SELECT * FROM plus_transactions WHERE original_id=p.original_id
 ORDER BY purchase_at DESC,transaction_id COLLATE "C" DESC LIMIT 1) t ON true
 LEFT JOIN plus_renewals r ON r.original_id=p.original_id AND r.signed_at >= t.purchase_at
 WHERE p.user_id IS NOT NULL AND t.ownership='PURCHASED'
 AND (p.reconciled_at IS NULL OR p.reconciled_at < $1::timestamptz - interval '20 hours')
 AND (NOT t.confirmed OR NOT t.renewal_confirmed OR
 (t.revoked_at IS NULL AND t.apple_status <> 5 AND
  (t.apple_status = 3 OR
   (t.apple_status <> 2 AND (t.expires_at IS NULL OR t.expires_at>$1 OR r.grace_end>$1)) OR
   (GREATEST(t.expires_at,r.grace_end) <= $1 AND
    (p.apple_answered_at IS NULL OR p.apple_answered_at < GREATEST(t.expires_at,r.grace_end))))))
 ORDER BY p.reconciled_at NULLS FIRST,p.original_id LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (PlusReconcileItem, error) {
		var x PlusReconcileItem
		err := row.Scan(&x.ID, &x.Environment)
		return x, err
	})
}

// MarkPlusReconciled records that the reconcile asked Apple about a purchase, whatever Apple answered, so a
// purchase Apple cannot answer for does not hold the head of the queue.
func (s *Store) MarkPlusReconciled(ctx context.Context, id string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE plus_purchases SET reconciled_at=$2 WHERE original_id=$1`, id, now)
	return err
}

// MarkPlusNotFound records that Apple definitely knows no such subscription (its 404 for the purchase, a sandbox
// reset): that is Apple's answer, so the purchase leaves the reconcile once its period has ended, and it is marked
// as asked like any other call (B2 review CR12).
func (s *Store) MarkPlusNotFound(ctx context.Context, id string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE plus_purchases SET reconciled_at=$2,apple_answered_at=$2 WHERE original_id=$1`, id, now)
	return err
}

// PlusPendingLinks lists support links that still need Apple’s confirmation.
func (s *Store) PlusPendingLinks(ctx context.Context) ([]PlusLink, error) {
	return plusLinks(ctx, s.pool, plusLinksPending)
}

// plusLinkFilter picks one of the fixed WHERE/ORDER BY clauses of plusLinks.
type plusLinkFilter int

const (
	// plusLinksPending: every link that waits for Apple's confirmation.
	plusLinksPending plusLinkFilter = iota + 1
	// plusLinksOpenForUser: one user's links that are not done (args: the user id).
	plusLinksOpenForUser
)

const (
	plusLinksPendingSQL     = `WHERE state='pending' ORDER BY created_at,original_id`
	plusLinksOpenForUserSQL = `WHERE user_id=$1 AND state<>'done' ORDER BY created_at DESC,original_id`
)

// sql returns the clause for f; unknown values have none.
func (f plusLinkFilter) sql() (string, bool) {
	switch f {
	case plusLinksPending:
		return plusLinksPendingSQL, true
	case plusLinksOpenForUser:
		return plusLinksOpenForUserSQL, true
	}
	return "", false
}

// plusLinks reads plus_links rows under one of the fixed filters; args bind the
// filter's $n placeholders.
func plusLinks(ctx context.Context, db plusReader, filter plusLinkFilter, args ...any) ([]PlusLink, error) {
	clause, ok := filter.sql()
	if !ok {
		return nil, fmt.Errorf("store: unknown plus links filter %d", int(filter))
	}
	rows, err := db.Query(ctx, `SELECT original_id,user_id,state,created_at,updated_at FROM plus_links `+clause, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (PlusLink, error) {
		var x PlusLink
		err := row.Scan(&x.ID, &x.User, &x.State, &x.Created, &x.Updated)
		return x, err
	})
}

// PlusGrant is the grant history the operator can read.
type PlusGrant struct {
	Until       time.Time    `json:"until"`
	Reason      string       `json:"reason"`
	Note        *string      `json:"note"`
	Created     time.Time    `json:"created_at"`
	CreatedBy   model.Actor  `json:"created_by"`
	Ended       *time.Time   `json:"ended_at"`
	EndedBy     *model.Actor `json:"ended_by"`
	EndedReason *string      `json:"ended_reason"`
}

// PlusNotice is the retained notification history the operator can read.
type PlusNotice struct {
	Type        string    `json:"type"`
	Subtype     *string   `json:"subtype"`
	Environment string    `json:"environment"`
	Signed      time.Time `json:"signed_at"`
	Received    time.Time `json:"received_at"`
	Outcome     string    `json:"outcome"`
}

// PlusAdminHistory reads the account’s grant, link and notification history.
func (s *Store) PlusAdminHistory(ctx context.Context, user uuid.UUID) ([]PlusGrant, []PlusLink, []PlusNotice, error) {
	rows, err := s.pool.Query(ctx, `SELECT until_at,reason,note,created_at,created_kind,COALESCE(created_actor_user::text,created_actor_key),
 COALESCE(ended_at,CASE WHEN until_at <= now() THEN until_at END),
 ended_kind,COALESCE(ended_actor_user::text,ended_actor_key),
 COALESCE(ended_reason,CASE WHEN until_at <= now() THEN 'expired' END)
 FROM plus_grants WHERE user_id=$1 ORDER BY created_at DESC,id`, user)
	if err != nil {
		return nil, nil, nil, err
	}
	grants, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PlusGrant, error) {
		var x PlusGrant
		var kind, id *string
		err := row.Scan(&x.Until, &x.Reason, &x.Note, &x.Created, &x.CreatedBy.Kind, &x.CreatedBy.ID, &x.Ended, &kind, &id, &x.EndedReason)
		if kind != nil {
			x.EndedBy = &model.Actor{Kind: *kind, ID: id}
		}
		return x, err
	})
	if err != nil {
		return nil, nil, nil, err
	}
	links, err := plusLinks(ctx, s.pool, plusLinksOpenForUser, user)
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT n.type,NULLIF(n.subtype,''),n.environment,n.signed_at,n.received_at,n.outcome
 FROM plus_notifications n JOIN plus_purchases p USING(original_id) WHERE p.user_id=$1
 ORDER BY n.received_at DESC,n.id LIMIT 20`, user)
	if err != nil {
		return nil, nil, nil, err
	}
	notices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PlusNotice, error) {
		var x PlusNotice
		err := row.Scan(&x.Type, &x.Subtype, &x.Environment, &x.Signed, &x.Received, &x.Outcome)
		return x, err
	})
	return grants, links, notices, err
}
