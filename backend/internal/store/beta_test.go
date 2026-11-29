package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

func TestConsentHistory(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	u, _ := st.EnsureUser(ctx, Identity{ID: id})
	if u.Consent != nil || u.BetaAccess {
		t.Fatalf("a new account has no consent and no beta access (only accounts from before 0017 got it): %v %v", u.Consent, u.BetaAccess)
	}
	app := "0.9.0 (41)"
	if err := st.GrantConsent(ctx, id, "2026-10-20", &app); err != nil {
		t.Fatal(err)
	}
	g, _, _ := st.GetUser(ctx, id)
	if g.Consent == nil || g.Consent.PolicyVersion != "2026-10-20" {
		t.Fatalf("granted: %+v", g.Consent)
	}
	first := g.Consent.GrantedAt
	_ = st.GrantConsent(ctx, id, "2026-10-20", nil)
	if g, _, _ = st.GetUser(ctx, id); !g.Consent.GrantedAt.Equal(first) {
		t.Fatal("the same version again keeps the first grant")
	}
	_ = st.GrantConsent(ctx, id, "2026-12-01", nil)
	if g, _, _ = st.GetUser(ctx, id); g.Consent.PolicyVersion != "2026-12-01" {
		t.Fatalf("a new policy version is the current one: %+v", g.Consent)
	}
	if err := st.RevokeConsent(ctx, id); err != nil || st.RevokeConsent(ctx, id) != nil {
		t.Fatal("revoke, twice")
	}
	if g, _, _ = st.GetUser(ctx, id); g.Consent != nil {
		t.Fatalf("revoked: %+v", g.Consent)
	}
	var rows, revoked int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(revoked_at) FROM consents WHERE user_id=$1`, id).Scan(&rows, &revoked); err != nil || rows != 2 || revoked != 2 {
		t.Fatalf("the history stays: %d rows, %d revoked (%v)", rows, revoked, err)
	}
	if err := st.DeleteUser(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM consents WHERE user_id=$1`, id).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("deleted with the account")
	}
}

// A grant makes its version current, also an older one than the newest grant: the services rolled back to the
// revision that requires 2026-11-26 after the user granted 2026-11-28 (D319).
func TestConsentGrantAfterRollback(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	current := func() (string, time.Time) {
		t.Helper()
		u, _, err := st.GetUser(ctx, id)
		if err != nil || u.Consent == nil {
			t.Fatalf("current consent: %+v %v", u.Consent, err)
		}
		return u.Consent.PolicyVersion, u.Consent.GrantedAt
	}
	rows := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM consents WHERE user_id=$1 AND revoked_at IS NULL`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, v := range []string{"2026-11-26", "2026-11-28", "2026-11-26"} {
		if err := st.GrantConsent(ctx, id, v, nil); err != nil {
			t.Fatal(err)
		}
	}
	v, at := current()
	if v != "2026-11-26" || rows() != 3 {
		t.Fatalf("the grant after the rollback is current: %s, %d unrevoked rows", v, rows())
	}
	// A rerun of the current version inserts nothing and keeps its granted_at, also when asked twice.
	for range 2 {
		if err := st.GrantConsent(ctx, id, "2026-11-26", nil); err != nil {
			t.Fatal(err)
		}
	}
	if v, again := current(); v != "2026-11-26" || !again.Equal(at) || rows() != 3 {
		t.Fatalf("a rerun changes nothing: %s %v (was %v), %d rows", v, again, at, rows())
	}
	// The roll-forward grant is current again.
	if err := st.GrantConsent(ctx, id, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if v, _ := current(); v != "2026-11-28" || rows() != 4 {
		t.Fatalf("roll forward: %s, %d rows", v, rows())
	}
	// After a withdrawal the same version is granted again.
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if v, _ := current(); v != "2026-11-28" || rows() != 1 {
		t.Fatalf("grant after revoke: %s, %d unrevoked rows", v, rows())
	}
}

// A delayed 2026-11-26 POST from the retiring revision reaches the lock after the user's 2026-11-28 grant on
// the new revision committed: it was authenticated with the older consent, so it is superseded and records
// nothing; the 2026-11-28 grant stays current (D319, Codex on #276). The rolled-back revision's grant, which saw
// the newer consent, still lands.
func TestConsentDelayedGrantFromRetiringRevision(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "2026-10-26", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, id)
	if err != nil || u.Consent == nil {
		t.Fatalf("seen: %+v %v", u.Consent, err)
	}
	seen := u // what the retiring revision's request read when it authenticated

	holder := holdApplyLock(t, pool, id)
	var superseded bool
	done := make(chan error, 1)
	go func() {
		err := grantAsRead(ctx, st, id, "2026-11-26", seen)
		superseded = isConsentChanged(err)
		if superseded {
			err = nil
		}
		done <- err
	}()
	waitForApplyLockWaiter(t, pool, done)
	// The new revision's grant commits while the delayed one waits (as GrantConsentSeen writes it).
	if _, err := holder.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at)
		VALUES ($1, 'health_processing', '2026-11-28', clock_timestamp())`, id); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || !superseded {
		t.Fatalf("the delayed grant: superseded %v, err %v; want superseded", superseded, err)
	}
	u, _, _ = st.GetUser(ctx, id)
	if u.Consent == nil || u.Consent.PolicyVersion != "2026-11-28" {
		t.Fatalf("the new revision's grant must stay current, got %+v", u.Consent)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM consents WHERE user_id=$1 AND policy_version='2026-11-26'`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the delayed grant recorded %d rows (%v)", n, err)
	}

	// The rollback case: the rolled-back revision's request saw 2026-11-28 and grants 2026-11-26: it lands.
	if err := grantAsRead(ctx, st, id, "2026-11-26", u); err != nil {
		t.Fatalf("the grant after a rollback: %v", err)
	}
	if u, _, _ = st.GetUser(ctx, id); u.Consent == nil || u.Consent.PolicyVersion != "2026-11-26" {
		t.Fatalf("after the rollback grant: %+v", u.Consent)
	}
	// A double tap: the second request saw the state before the first; the version is current, nothing changes.
	if err := grantAsRead(ctx, st, id, "2026-11-26", seen); err != nil {
		t.Fatalf("the same version again: %v", err)
	}
	// A withdrawal that committed after the request read the account wins.
	before := u
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := grantAsRead(ctx, st, id, "2026-11-28", before); !isConsentChanged(err) {
		t.Fatalf("a grant read before a withdrawal: %v; want consent changed", err)
	}
	if u, _, _ = st.GetUser(ctx, id); u.Consent != nil {
		t.Fatalf("the withdrawal must stand: %+v", u.Consent)
	}
	// The next request reads no consent and grants: it lands.
	if err := grantAsRead(ctx, st, id, "2026-11-28", u); err != nil {
		t.Fatalf("a grant after the withdrawal: %v", err)
	}
}

// Codex's second pass on #276, finding 1: a grant read while the account had no consent must not undo a
// withdrawal that committed after the read (another device granted and withdrew). "No consent" before and after
// are different states: the withdrawal moved the account's consent revision (D319).
func TestConsentGrantReadBeforeGrantAndWithdrawal(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	read, _, err := st.GetUser(ctx, id) // device A's request authenticates: no consent
	if err != nil || read.Consent != nil {
		t.Fatalf("read: %+v %v", read.Consent, err)
	}
	// Device B grants and withdraws while A's request is on its way.
	if err := st.GrantConsent(ctx, id, "2026-11-26", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := grantAsRead(ctx, st, id, "2026-11-26", read); !isConsentChanged(err) {
		t.Fatalf("the delayed grant: %v; want consent changed", err)
	}
	if u, _, _ := st.GetUser(ctx, id); u.Consent != nil {
		t.Fatalf("the withdrawal was undone: %+v", u.Consent)
	}

	// The same with the delayed grant already waiting for the lock while B's withdrawal holds it.
	read, _, _ = st.GetUser(ctx, id)
	if err := st.GrantConsent(ctx, id, "2026-11-26", nil); err != nil { // B grants
		t.Fatal(err)
	}
	holder := holdApplyLock(t, pool, id)
	done := make(chan error, 1)
	go func() { done <- grantAsRead(ctx, st, id, "2026-11-26", read) }()
	waitForApplyLockWaiter(t, pool, done)
	// B's withdrawal commits (as RevokeConsent writes it) while A's grant waits.
	if _, err := holder.Exec(ctx, `UPDATE consents SET revoked_at = clock_timestamp()
		WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
		t.Fatal(err)
	}
	bumpRevForTest(ctx, t, holder, id)
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !isConsentChanged(err) {
		t.Fatalf("the waiting delayed grant: %v; want consent changed", err)
	}
	if u, _, _ := st.GetUser(ctx, id); u.Consent != nil {
		t.Fatalf("the waiting grant undid the withdrawal: %+v", u.Consent)
	}
	// A withdrawal with no active grant moves the revision as well: a grant read before it is refused.
	read, _, _ = st.GetUser(ctx, id)
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := grantAsRead(ctx, st, id, "2026-11-26", read); !isConsentChanged(err) {
		t.Fatalf("a grant read before an empty withdrawal: %v; want consent changed", err)
	}
	// Read again, the grant lands.
	read, _, _ = st.GetUser(ctx, id)
	if err := grantAsRead(ctx, st, id, "2026-11-26", read); err != nil {
		t.Fatalf("a fresh grant: %v", err)
	}
	if u, _, _ := st.GetUser(ctx, id); u.Consent == nil || u.Consent.PolicyVersion != "2026-11-26" {
		t.Fatalf("after the fresh grant: %+v", u.Consent)
	}
}

// Codex's second pass on #276, finding 2: a regrant after a withdrawal is dated after the withdrawal, also when
// the withdrawn grant lay ahead of the database clock; and a regrant of the same version at the same time is
// another grant for the sync recheck, which compares grant ids (D319).
func TestConsentRegrantAfterWithdrawal(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at)
		VALUES ($1, 'health_processing', '2026-11-26', now() + interval '1 hour')`, id); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "2026-11-26", nil); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM consents g, consents w
		WHERE g.user_id=$1 AND w.user_id=$1 AND g.revoked_at IS NULL AND w.revoked_at IS NOT NULL
		  AND g.granted_at <= w.revoked_at`, id).Scan(&before); err != nil || before != 0 {
		t.Fatalf("the regrant is dated at or before %d withdrawals (%v)", before, err)
	}
	if u, _, _ := st.GetUser(ctx, id); u.Consent == nil || u.Consent.PolicyVersion != "2026-11-26" {
		t.Fatalf("after the regrant: %+v", u.Consent)
	}

	// The sync admitted with the first grant; a withdrawal and a regrant of the same version with the same
	// granted_at follow (a stepped clock, written directly): the recheck refuses the first grant.
	id2 := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id2}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id2, "2026-11-26", nil); err != nil {
		t.Fatal(err)
	}
	admitted, _, err := st.GetUser(ctx, id2)
	if err != nil || admitted.Consent == nil {
		t.Fatalf("admitted: %+v %v", admitted.Consent, err)
	}
	if err := st.RevokeConsent(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at)
		VALUES ($1, 'health_processing', '2026-11-26', $2)`, id2, admitted.Consent.GrantedAt); err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return requireGrant(ctx, tx, id2, admitted.Consent) })
	if !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("the recheck of a withdrawn grant against its same-time regrant: %v; want consent changed", err)
	}
}

// A withdrawal that waited for a grant holding the lock is recorded after that grant: revoked_at is taken after
// the lock and never before granted_at (D319, Codex on #276; now() was the waiting transaction's start).
func TestConsentRevokeAfterWaitingGrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "2026-11-26", nil); err != nil {
		t.Fatal(err)
	}
	holder := holdApplyLock(t, pool, id)
	done := make(chan error, 1)
	go func() { done <- st.RevokeConsent(ctx, id) }()
	waitForApplyLockWaiter(t, pool, done)
	time.Sleep(50 * time.Millisecond) // the waiting withdrawal's transaction is clearly older than the grant
	if _, err := holder.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at)
		VALUES ($1, 'health_processing', '2026-11-28', clock_timestamp())`, id); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var rows, revoked, inverted int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(revoked_at), count(*) FILTER (WHERE revoked_at < granted_at)
		FROM consents WHERE user_id=$1`, id).Scan(&rows, &revoked, &inverted); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || revoked != 2 || inverted != 0 {
		t.Fatalf("%d rows, %d revoked, %d revoked before they were granted", rows, revoked, inverted)
	}
}

// The current grant lies ahead of the database clock (a clock step back): a new grant is still the newer one,
// and the confirmation read (GetUser), the sync recheck (requireGrant) and the profile gate
// (requireProfileConsent) all select it (D319, Codex on #276).
func TestConsentGrantAfterClockStep(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at)
		VALUES ($1, 'health_processing', '2026-11-26', now() + interval '1 hour')`, id); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, id)
	if err != nil || u.Consent == nil || u.Consent.PolicyVersion != "2026-11-26" {
		t.Fatalf("seen: %+v %v", u.Consent, err)
	}
	if err := grantAsRead(ctx, st, id, "2026-11-28", u); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if u, _, err = st.GetUser(ctx, id); err != nil || u.Consent == nil || u.Consent.PolicyVersion != "2026-11-28" {
		t.Fatalf("the confirmation read: %+v %v", u.Consent, err)
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := requireProfileConsent(ctx, tx, id, func(v string) bool { return v == "2026-11-28" }); err != nil {
			return fmt.Errorf("the profile gate: %w", err)
		}
		if err := requireGrant(ctx, tx, id, u.Consent); err != nil {
			return fmt.Errorf("the sync recheck: %w", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	var inverted int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM consents WHERE user_id=$1 AND (revoked_at IS NULL OR revoked_at < granted_at)`, id).Scan(&inverted); err != nil || inverted != 0 {
		t.Fatalf("%d rows unrevoked or revoked before their grant (%v)", inverted, err)
	}
}

// grantAsRead is POST /v1/me/consent's grant by a request that read the account as read.
// RED SHIM: maps the helpers onto 81aa6f1's API so the new tests run against the old code; the fix replaces it.
func grantAsRead(ctx context.Context, st *Store, id uuid.UUID, version string, read model.User) error {
	superseded, err := st.GrantConsentSeen(ctx, id, version, nil, read.Consent)
	if err == nil && superseded {
		return errRedShimSuperseded
	}
	return err
}

var errRedShimSuperseded = errors.New("superseded (red shim)")

// isConsentChanged says whether err is the grant's refusal because the account's consent changed since the read.
func isConsentChanged(err error) bool { return errors.Is(err, errRedShimSuperseded) }

// bumpRevForTest: 81aa6f1 has no consent revision.
func bumpRevForTest(_ context.Context, t *testing.T, _ pgx.Tx, _ uuid.UUID) { t.Helper() }

func TestInviteCodes(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	inv, err := st.CreateInvite(ctx, NewInvite{Note: "Anna", MaxUses: 2, CreatedBy: "key"})
	if err != nil || len(inv.Code) != 14 || !strings.HasPrefix(inv.Code, "RYFT-") || inv.Uses != 0 || inv.MaxUses != 2 {
		t.Fatalf("create: %+v %v", inv, err)
	}
	for _, typed := range []string{inv.Code, strings.ToLower(inv.Code), strings.ReplaceAll(inv.Code, "-", " "), inv.Code[5:]} {
		if NormalizeInvite(typed) != strings.ReplaceAll(inv.Code, "-", "") {
			t.Errorf("%q does not normalise", typed)
		}
	}
	if NormalizeInvite("RYFT-0O1I-LLLL") != "" || NormalizeInvite("short") != "" {
		t.Fatal("ambiguous or short codes are not codes")
	}
	newUser := func() uuid.UUID {
		id := uuid.New()
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE users SET beta_access_at = NULL WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b, c := newUser(), newUser(), newUser()
	if used, err := st.RedeemInvite(ctx, a, strings.ToLower(inv.Code), ""); err != nil || !used {
		t.Fatalf("a: %v %v", used, err)
	}
	if used, err := st.RedeemInvite(ctx, a, "RYFT-2222-2222", ""); err != nil || used {
		t.Fatalf("an account with access spends nothing, whatever it sends: %v %v", used, err)
	}
	if _, err := st.RedeemInvite(ctx, b, inv.Code, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RedeemInvite(ctx, c, inv.Code, ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("used up: %v", err)
	}
	if ga, _, _ := st.GetUser(ctx, a); !ga.BetaAccess {
		t.Fatal("a has access")
	}
	past := time.Now().Add(-time.Hour)
	expired, _ := st.CreateInvite(ctx, NewInvite{Note: "old", MaxUses: 5, ExpiresAt: &past, CreatedBy: "key"})
	if _, err := st.RedeemInvite(ctx, c, expired.Code, ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := st.RedeemInvite(ctx, c, "RYFT-ZZZZ-ZZZZ", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("unknown: %v", err)
	}
	list, _ := st.Invites(ctx)
	if len(list) != 2 || list[1].Uses != 2 {
		t.Fatalf("list: %+v", list)
	}
	if err := st.RevokeInvite(ctx, inv.Code); err != nil || st.RevokeInvite(ctx, inv.Code) != nil || !errors.Is(st.RevokeInvite(ctx, "RYFT-ZZZZ-ZZZZ"), ErrNotFound) {
		t.Fatal("revoke, revoke again, then unknown")
	}
	if ga, _, _ := st.GetUser(ctx, a); !ga.BetaAccess {
		t.Fatal("revoking the code keeps the access it gave")
	}
}
