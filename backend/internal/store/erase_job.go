package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// The erasure of an account's health data after a withdrawal is a job on the withdrawn consent row (D442): the
// withdrawal sets erase_due_at (RevokeConsent), the erasure sets erased_at in its own transaction (eraseHealthData),
// and a failed try sets erase_attempted_at. Pending means: a revoked health-data row with erase_due_at and without
// erased_at. A job is never created for a withdrawal made before the policy that says so was in force (no backfill).
//
// Why a mark on the row and not the erasure inside the withdrawal's transaction: the erasure of a large account takes
// longer than a withdrawal may, and a failure in it must never undo the withdrawal. Why the consent row and not a
// table or an outbox event: the row is written in the same transaction as revoked_at, so a committed withdrawal always
// has its job and a repeated withdrawal, which revokes nothing, has none. A restore brings the marks back with the
// consent rows (docs/OPERATIONS.md, Backups, step 6).

// ErrErasurePending is a grant refused because the account's health-data erasure after a withdrawal has not run yet:
// nothing is recorded, so a new consent never brings erased data back. The caller runs the erasure
// (RunDueHealthErasure) and asks again.
var ErrErasurePending = errors.New("store: a health-data erasure is pending for the account")

// ErrMergeErasurePending is the merge's refusal while either account has a pending erasure: it would move un-erased
// health data into a consenting account.
var ErrMergeErasurePending = errors.New("an account has a health-data erasure pending")

// ErrMergeTargetErased is the merge's refusal for a target account that has no current consent and had an automatic
// erasure: the merge would refill it with health data it holds no consent for.
var ErrMergeTargetErased = errors.New("the target account withdrew its consent and was erased")

const (
	// erasureRetryAfter is how long the tick leaves a job alone after a try that failed. The first retry is not held
	// back: a try within erasureFirstTry of the job's due time is the withdrawal's own inline one, and the next tick
	// repeats it.
	erasureRetryAfter = time.Hour
	erasureFirstTry   = 2 * time.Minute
)

// pendingErasureWhere selects the pending jobs of a consents row (the caller adds the user).
const pendingErasureWhere = `kind='health_processing' AND revoked_at IS NOT NULL AND erase_due_at IS NOT NULL AND erased_at IS NULL`

// HasPendingHealthErasure is a cheap read, with no lock, of whether the account has a pending erasure: the answer of a
// withdrawal decides from it whether to run the erasure on the request at all. A stale answer is harmless: the erasure
// itself looks again under the locks.
func (s *Store) HasPendingHealthErasure(ctx context.Context, user uuid.UUID) (bool, error) {
	return hasPendingErasure(ctx, s.pool, user)
}

// hasPendingErasure says whether the account has a pending erasure. One account, no list: a uuid array needs the
// array type registered on the connection, which not every pool of the tests has.
func hasPendingErasure(ctx context.Context, q querier, user uuid.UUID) (bool, error) {
	var pending bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.consents WHERE user_id = $1 AND `+pendingErasureWhere+`)`, user).Scan(&pending)
	return pending, err
}

// RunDueHealthErasure erases the health data of an account whose withdrawal left a pending job, and marks the job
// done in the same transaction (the operator's erasure, with the same locks and the same list: EraseHealthData). ran
// is false when there was nothing to do: no pending job, so a second runner at the same time, the withdrawal's inline
// run and the tick, or a repeated call, erase once. Under the locks it refuses a current consent with
// ErrConsentActive (a job and a grant together can only come from operator SQL): nothing is erased and the caller
// reports it. A failure rolls back the erasure and the mark, so nothing is half done; it is then recorded on the job
// (erase_attempted_at) by a separate statement, best effort, so the tick tries other accounts first.
func (s *Store) RunDueHealthErasure(ctx context.Context, user uuid.UUID, rules ErasureRules) (out HealthErasure, ran bool, err error) {
	if rules.Records == nil || rules.MaxHR == nil {
		return nil, false, ErrRecordsRule
	}
	out, ran, err = s.eraseHealthData(ctx, user, rules, false, true)
	if isDeadlock(err) {
		out, ran, err = s.eraseHealthData(ctx, user, rules, false, true)
	}
	if errors.Is(err, ErrNotFound) {
		// The account was deleted since the caller listed it: its consent rows went with it, so there is no job left.
		return newHealthErasure(), false, nil
	}
	if err != nil {
		s.recordErasureAttempt(ctx, user)
	}
	return out, ran, err
}

// recordErasureAttempt notes a failed try on the account's pending jobs. It runs after the erasure's rollback, on a
// context that outlives the one that failed (a deadline is the usual failure), and its own error is dropped: the job
// stays pending either way.
func (s *Store) recordErasureAttempt(ctx context.Context, user uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.pool.Exec(ctx, `UPDATE consents SET erase_attempted_at = now() WHERE user_id=$1 AND `+pendingErasureWhere, user)
}

// DueErasure is an account with a pending erasure.
type DueErasure struct {
	User  uuid.UUID
	DueAt time.Time // the oldest pending job's due time
}

// DueHealthErasures lists accounts with a pending erasure that the tick may try now, at most limit: the ones never
// tried first, then the one tried longest ago, then the longest due. A job whose last try failed less than an hour ago
// is left alone, except the first retry: a try within two minutes of the job's due time is the withdrawal's own inline
// one and does not count. A failing account moves to the back and stays out for an hour, so it cannot hold the others
// up or its locks for 25 s on every tick.
func (s *Store) DueHealthErasures(ctx context.Context, limit int) ([]DueErasure, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, min(erase_due_at) FROM consents WHERE `+pendingErasureWhere+`
		AND (erase_attempted_at IS NULL OR erase_attempted_at < now() - make_interval(secs => $2::float8)
		  OR erase_attempted_at < erase_due_at + make_interval(secs => $3::float8))
		GROUP BY user_id
		ORDER BY bool_or(erase_attempted_at IS NULL) DESC, min(erase_attempted_at), min(erase_due_at), user_id
		LIMIT $1`, limit, erasureRetryAfter.Seconds(), erasureFirstTry.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DueErasure
	for rows.Next() {
		var d DueErasure
		if err := rows.Scan(&d.User, &d.DueAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ErasureBacklog is what the tick reports about pending erasures: how many accounts wait, how many of them for longer
// than the overdue age, and since when the oldest one has been due (nil when none waits).
type ErasureBacklog struct {
	Pending, Overdue int
	OldestDue        *time.Time
}

// HealthErasureBacklog counts the pending erasures. overdueAfter is the age past which a job counts as overdue.
func (s *Store) HealthErasureBacklog(ctx context.Context, overdueAfter time.Duration) (ErasureBacklog, error) {
	var b ErasureBacklog
	err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT user_id),
		count(DISTINCT user_id) FILTER (WHERE erase_due_at < now() - make_interval(secs => $1::float8)), min(erase_due_at)
		FROM consents WHERE `+pendingErasureWhere, overdueAfter.Seconds()).Scan(&b.Pending, &b.Overdue, &b.OldestDue)
	return b, err
}
