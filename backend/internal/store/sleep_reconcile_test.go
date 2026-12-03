package store

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/testsupport"
)

// ReconcileSleepBase as scoring runs it, with its own role (0095's grants, FOR NO KEY UPDATE included): the first
// decision for a model version is stored with the base; a second for the same version returns it without the estimate
// or a write; another version decides afresh; a grant that is no longer the current consent changes nothing
// (Codex #311 r2, D340).
func TestReconcileSleepBaseAsScoringRole(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "test", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, id)
	if err != nil || u.Consent == nil {
		t.Fatalf("user %v, consent %v", err, u.Consent)
	}
	pw := testsupport.RolePassword("ryft_scoring")
	if err := testsupport.WithRoleLock(ctx, func() error { return db.SetRolePassword(ctx, pool, "ryft_scoring", pw) }); err != nil {
		t.Fatal(err)
	}
	cs, err := url.Parse(pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	cs.User = url.UserPassword("ryft_scoring", pw)
	sp, err := pgxpool.New(ctx, cs.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sp.Close)
	scoring := New(sp)

	estimates := 0
	learn := func(minutes int, ok bool) func([]History) (int, bool) {
		return func([]History) (int, bool) { estimates++; return minutes, ok }
	}
	check := func(step, model string, minutes int, ok bool, wantOutcome string, wantDecided bool, wantBase int) {
		t.Helper()
		n := estimates
		outcome, decided, err := scoring.ReconcileSleepBase(ctx, id, BaseReconcile{Model: model, Grant: u.Consent,
			Before: "2026-12-04", Days: 31, Estimate: learn(minutes, ok)})
		if err != nil || outcome != wantOutcome || decided != wantDecided || (estimates > n) != wantDecided {
			t.Fatalf("%s: %q decided=%v estimated=%v err=%v; want %q decided=%v", step, outcome, decided, estimates > n, err,
				wantOutcome, wantDecided)
		}
		got, _, err := st.GetUser(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if m, o, err := st.SleepBaseReconciled(ctx, id); err != nil || m != model || o != wantOutcome || got.SleepBaseMin != wantBase {
			t.Fatalf("%s: stored %q %q (%v), base %d; want %q %q, base %d", step, m, o, err, got.SleepBaseMin, model, wantOutcome, wantBase)
		}
	}
	check("first", "m1", 480, true, BaseApplied, true, 480)
	check("repeat", "m1", 400, true, BaseApplied, false, 480) // the stored decision; 400 is never looked at
	check("next model", "m2", 0, false, BaseReset, true, defaultSleepBase)

	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := scoring.ReconcileSleepBase(ctx, id, BaseReconcile{Model: "m3", Grant: u.Consent, Before: "2026-12-04",
		Days: 31, Estimate: learn(500, true)}); !errors.Is(err, ErrConsentChanged) {
		t.Fatalf("after a withdrawal: %v; want ErrConsentChanged", err)
	}
	if m, o, _ := st.SleepBaseReconciled(ctx, id); m != "m2" || o != BaseReset {
		t.Fatalf("after a withdrawal: stored %q %q; want m2 reset", m, o)
	}
}
