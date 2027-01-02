package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// The owner-run re-delivery of older Garmin nights (POST /v1/admin/users/{id}/garmin/backfill; docs/OPERATIONS.md →
// Garmin). The api reads the link, its sealed access token and the consent in force, counts what is stored, and reads
// its own earlier requests from admin_audit. Nothing here writes: the audit row is the route's, written by the admin
// chain after the answer.

// BackfillLink is what the route needs of one account's provider link. Status is "" when the account has no row.
type BackfillLink struct {
	Status        string
	Permissions   []string
	ConnectedAt   time.Time
	AccessEnc     []byte     // nil: no token row
	AccessExpires *time.Time // connection_tokens.access_expires_at
	RefreshDue    *time.Time // connection_tokens.refresh_due_at
	ConsentID     int64      // the current consent when it names the provider (named or preview version); 0: none
}

// BackfillLink reads the link of user to provider, its token row and whether the current consent names the
// provider (the confirm's and the refresh's rule, D259/D459). ErrNotFound when there is no connection row.
func (s *Store) BackfillLink(ctx context.Context, user uuid.UUID, provider string, gate model.ConnectGate) (BackfillLink, error) {
	var l BackfillLink
	err := s.pool.QueryRow(ctx, `SELECT c.status, c.permissions, c.connected_at, t.access_enc, t.access_expires_at, t.refresh_due_at,
		  COALESCE((SELECT g.id FROM (`+currentConsentSQL+`) g WHERE `+
		connectConsentSQL("g.policy_version", "$2::text", "$1", "$3", "$4")+`), 0)
		FROM connections c LEFT JOIN connection_tokens t ON t.user_id = c.user_id AND t.provider = c.provider
		WHERE c.user_id = $1 AND c.provider = $2`,
		user, provider, gate.Versions(provider, false), gate.Versions(provider, true)).
		Scan(&l.Status, &l.Permissions, &l.ConnectedAt, &l.AccessEnc, &l.AccessExpires, &l.RefreshDue, &l.ConsentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return BackfillLink{}, ErrNotFound
	}
	if l.Permissions == nil {
		l.Permissions = []string{}
	}
	return l, err
}

// StoredDirectNights counts the provider's direct records of kind ("sleep" or "hrv") that end in [from, to): one per
// night (a record id), whatever its segments or points.
func (s *Store) StoredDirectNights(ctx context.Context, user uuid.UUID, provider, kind string, from, to time.Time) (int, error) {
	var q string
	switch kind {
	case "sleep":
		q = `SELECT count(DISTINCT record_id) FROM sleep_segments
			WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND end_at >= $3 AND end_at < $4`
	case "hrv":
		q = `SELECT count(DISTINCT record_id) FROM samples
			WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND type='hrv_rmssd' AND end_at >= $3 AND end_at < $4`
	default:
		return 0, errors.New("store: no stored nights for this kind")
	}
	var n int
	err := s.pool.QueryRow(ctx, q, user, provider, from, to).Scan(&n)
	return n, err
}

// BackfillRequest is one admin_audit row of an earlier backfill request that was not a dry run: the kind, the first
// and last day (YYYY-MM-DD), the state, how long ago (the database's clock) and the request id that ties a request's
// claim row (state "requested", written before the call) to its answer row.
type BackfillRequest struct {
	Type, From, To, State, RequestID string
	Age                              time.Duration
}

// BackfillOp marks a backfill call's audit row (details.op), so the route finds its own rows.
const BackfillOp = "garmin_backfill"

// BackfillRequests lists the account's earlier backfill rows that were not dry runs (claims and answers), newest
// first, from the last 400 days (the longest a range can reach back). Do not truncate before folding claims and
// answers: a newer refusal or unrelated call must not hide an overlapping request or the latest provider call.
func (s *Store) BackfillRequests(ctx context.Context, user uuid.UUID) ([]BackfillRequest, error) {
	return backfillRequests(ctx, s.pool, user)
}

// ClaimBackfill serialises the account's backfill requests (a transaction-scoped advisory lock on the op and the
// account), reads the earlier rows, and writes claim, the request's audit row before the call, only when decide
// admits the request. claimed false: decide refused, nothing written. admin_audit stays append-only: the answer is
// a second row (the admin chain's), tied to the claim by the request id.
func (s *Store) ClaimBackfill(ctx context.Context, user uuid.UUID, decide func([]BackfillRequest) bool, claim AuditEntry) (claimed bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1 || ':' || $2::text, 0))`, BackfillOp, user); err != nil {
		return false, err
	}
	earlier, err := backfillRequests(ctx, tx, user)
	if err != nil {
		return false, err
	}
	if !decide(earlier) {
		return false, nil
	}
	if err := writeAudit(ctx, tx, claim); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func backfillRequests(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, user uuid.UUID) ([]BackfillRequest, error) {
	rows, err := q.Query(ctx, `SELECT COALESCE(details->>'type', ''), COALESCE(details->>'from', ''), COALESCE(details->>'to', ''),
		  COALESCE(details->>'state', ''), COALESCE(request_id, ''), EXTRACT(EPOCH FROM (now() - at))::float8
		FROM admin_audit
		WHERE target_user = $1 AND details->>'op' = $2 AND details->>'dry_run' = 'false' AND at > now() - interval '400 days'
		ORDER BY at DESC, id DESC`, user, BackfillOp)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (BackfillRequest, error) {
		var b BackfillRequest
		var age float64
		err := r.Scan(&b.Type, &b.From, &b.To, &b.State, &b.RequestID, &age)
		b.Age = time.Duration(age * float64(time.Second))
		return b, err
	})
}
