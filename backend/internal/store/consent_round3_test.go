package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Codex's third pass on #276 (D319): the refresh write of EnsureUser, the merge's consent copy and DeleteUser's
// lock order. Each test needs a throwaway Postgres (testStore) and two connections, one of them held open.

// waitForBlockedBackend polls until some backend of this database waits for a lock (a row, a transaction or an
// advisory lock), failing if the call behind done finishes first or nothing waits within 10 s.
func waitForBlockedBackend(t *testing.T, pool *pgxpool.Pool, what string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for count(t, pool, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
		select {
		case err := <-done:
			t.Fatalf("%s finished while the other connection held its locks: %v", what, err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never waited for a lock", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// consentUser is a user row, optionally with an active grant of 2026-11-26.
func consentUser(t *testing.T, st *Store, granted bool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if granted {
		if err := st.GrantConsent(ctx, id, "2026-11-26", nil); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// unrevokedGrants counts the user's unrevoked health_processing rows.
func unrevokedGrants(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) int {
	t.Helper()
	return count(t, pool, `SELECT count(*) FROM consents WHERE user_id = $1 AND kind = 'health_processing' AND revoked_at IS NULL`, id)
}

// consentRevOf reads users.consent_rev.
func consentRevOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) int64 {
	t.Helper()
	var rev int64
	if err := pool.QueryRow(context.Background(), `SELECT consent_rev FROM users WHERE id = $1`, id).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	return rev
}

// EnsureUser's write (the refresh upsert, and the smoke account's UPDATE) waits behind a withdrawal that has not
// committed. Under Read Committed the returned row is the new version (the post-withdrawal consent_rev), but the
// consent subqueries of RETURNING read the statement's older snapshot: the pair (grant still active, revision
// after the withdrawal) is a state that never existed, and a grant request that read it would pass the revision
// check against a consent the user has withdrawn. The returned consent and revision must be one state.
func TestEnsureUserConsentAndRevisionOneSnapshot(t *testing.T) {
	st, pool := testStore(t)
	for _, c := range []struct {
		name      string
		mustExist bool
	}{{"refresh upsert", false}, {"must exist update", true}} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			id := consentUser(t, st, true)
			// Well over seenEvery ago: EnsureUser takes the write path.
			if _, err := pool.Exec(ctx, `UPDATE users SET last_seen_at = now() - interval '1 hour' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			before := consentRevOf(t, pool, id) // the grant's revision

			// Connection 2: a withdrawal under the apply lock, revision moved, not committed.
			w := begin(t, pool)
			if _, err := w.Exec(ctx, lockApply, id); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Exec(ctx, `UPDATE consents SET revoked_at = GREATEST(clock_timestamp(), granted_at)
				WHERE user_id = $1 AND kind = 'health_processing' AND revoked_at IS NULL`, id); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Exec(ctx, bumpConsentRev, id); err != nil {
				t.Fatal(err)
			}

			type result struct {
				consent bool
				rev     int64
				err     error
			}
			got := make(chan result, 1)
			blocked := make(chan error, 1)
			go func() {
				u, err := st.EnsureUser(ctx, Identity{ID: id, MustExist: c.mustExist})
				got <- result{consent: u.Consent != nil, rev: u.ConsentRev, err: err}
				blocked <- err
			}()
			waitForBlockedBackend(t, pool, "EnsureUser", blocked)
			if err := w.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.err != nil {
				t.Fatalf("EnsureUser: %v", r.err)
			}
			switch {
			case r.consent && r.rev == before:
				// read before the withdrawal: a consistent, older state
			case !r.consent && r.rev == before+1:
				// read after it
			default:
				t.Fatalf("EnsureUser returned consent=%v with revision %d (the grant was revision %d, the withdrawal %d): not one state",
					r.consent, r.rev, before, before+1)
			}

			// The request's first read saw the grant, before the withdrawal committed; the refresh only waited for
			// it. Its POST /v1/me/consent carries the revision EnsureUser returned and must not undo the withdrawal
			// (Codex's final pass on #276): the precondition is the first read's revision, not the refresh's.
			err := st.GrantConsentSeen(ctx, id, "2026-11-28", nil, r.rev)
			if n := unrevokedGrants(t, pool, id); n != 0 {
				t.Fatalf("a grant read before the withdrawal undid it: %d unrevoked grants (revision carried %d, grant %d, withdrawal %d)",
					n, r.rev, before, before+1)
			}
			if !errors.Is(err, ErrConsentChanged) {
				t.Fatalf("GrantConsentSeen = %v, want ErrConsentChanged", err)
			}
		})
	}
}

// The admin merge copies from's grant only into an account that never decided: no health_processing row and
// consent_rev 0. An account that withdrew (its rows revoked, or a withdrawal with no grant, which moves only
// consent_rev) is not reactivated by a merge: it needs a fresh grant (D319).
func TestMergeKeepsDestinationWithdrawal(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	merge := func(t *testing.T, from, to uuid.UUID) string {
		t.Helper()
		dry, err := st.MergeUsers(ctx, from, to, true)
		if err != nil {
			t.Fatal(err)
		}
		res, err := st.MergeUsers(ctx, from, to, false)
		if err != nil {
			t.Fatal(err)
		}
		if dry.Consent != res.Consent {
			t.Errorf("the dry run said %q, the merge %q", dry.Consent, res.Consent)
		}
		return res.Consent
	}

	t.Run("to granted then withdrew", func(t *testing.T) {
		from, to := consentUser(t, st, true), consentUser(t, st, true)
		if err := st.RevokeConsent(ctx, to); err != nil {
			t.Fatal(err)
		}
		rev := consentRevOf(t, pool, to)
		if got := merge(t, from, to); got != "withdrawn" {
			t.Errorf("Consent = %q, want withdrawn", got)
		}
		if n := unrevokedGrants(t, pool, to); n != 0 {
			t.Errorf("the merge reactivated the withdrawn account: %d unrevoked rows", n)
		}
		if got := consentRevOf(t, pool, to); got != rev {
			t.Errorf("consent_rev %d -> %d: nothing was copied, nothing moves", rev, got)
		}
	})

	t.Run("to withdrew with nothing active", func(t *testing.T) {
		from, to := consentUser(t, st, true), consentUser(t, st, false)
		if err := st.RevokeConsent(ctx, to); err != nil { // no grant: only consent_rev moves
			t.Fatal(err)
		}
		if rev := consentRevOf(t, pool, to); rev != 1 {
			t.Fatalf("setup: consent_rev = %d, want 1", rev)
		}
		if got := merge(t, from, to); got != "withdrawn" {
			t.Errorf("Consent = %q, want withdrawn", got)
		}
		if n := unrevokedGrants(t, pool, to); n != 0 {
			t.Errorf("the merge reactivated the withdrawn account: %d unrevoked rows", n)
		}
		if got := consentRevOf(t, pool, to); got != 1 {
			t.Errorf("consent_rev = %d, want 1", got)
		}
	})

	t.Run("to never consented", func(t *testing.T) {
		from, to := consentUser(t, st, true), consentUser(t, st, false)
		if got := merge(t, from, to); got != "copied" {
			t.Errorf("Consent = %q, want copied", got)
		}
		if n := unrevokedGrants(t, pool, to); n != 1 {
			t.Errorf("%d unrevoked rows after the copy, want 1", n)
		}
		if got := consentRevOf(t, pool, to); got != 1 {
			t.Errorf("consent_rev = %d, want 1 (the copy is a consent event)", got)
		}
	})

	t.Run("to has an active grant", func(t *testing.T) {
		from, to := consentUser(t, st, true), consentUser(t, st, true)
		if got := merge(t, from, to); got != "kept" {
			t.Errorf("Consent = %q, want kept", got)
		}
		if n := unrevokedGrants(t, pool, to); n != 1 {
			t.Errorf("%d unrevoked rows, want 1", n)
		}
	})
}

// A withdrawal takes lockApply, then its consent rows, then the users row (the revision). DeleteUser took lockUser,
// then the users row FOR UPDATE, then deleted the consent rows, and no lockApply: against a withdrawal in flight the
// two lock the same rows in opposite orders, and Postgres aborts one with 40P01. DeleteUser takes lockApply right
// after lockUser (the merge's order, D302), so it waits for the withdrawal before it locks any row.
func TestDeleteUserWaitsForWithdrawal(t *testing.T) {
	st, pool := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := consentUser(t, st, true)

	// Connection 2: the withdrawal's first two steps, not committed.
	w := begin(t, pool)
	if _, err := w.Exec(ctx, lockApply, id); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Exec(ctx, `UPDATE consents SET revoked_at = GREATEST(clock_timestamp(), granted_at)
		WHERE user_id = $1 AND kind = 'health_processing' AND revoked_at IS NULL`, id); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- st.DeleteUser(ctx, id) }()
	waitForBlockedBackend(t, pool, "DeleteUser", done)

	// The withdrawal's last step: the revision on the users row. On the old order DeleteUser holds that row.
	bumpErr := func() error {
		_, err := w.Exec(ctx, bumpConsentRev, id)
		return err
	}()
	var commitErr error
	if bumpErr != nil {
		_ = w.Rollback(context.Background())
	} else {
		commitErr = w.Commit(ctx)
	}
	var deleteErr error
	select {
	case deleteErr = <-done:
	case <-ctx.Done():
		t.Fatal("DeleteUser never returned")
	}
	if bumpErr != nil {
		t.Errorf("the withdrawal's revision step: %v (the lock orders cross)", bumpErr)
	}
	if commitErr != nil {
		t.Errorf("the withdrawal's commit: %v", commitErr)
	}
	if deleteErr != nil {
		t.Errorf("DeleteUser: %v", deleteErr)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id = $1`, id); n != 0 {
		t.Errorf("the user row is still there: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM consents WHERE user_id = $1`, id); n != 0 {
		t.Errorf("%d consent rows left", n)
	}
	if n := tombstones(t, pool, id); n != 1 {
		t.Errorf("tombstones: %d, want 1", n)
	}
}
