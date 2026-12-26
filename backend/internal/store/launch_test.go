package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func launchAudit(action string, reason string) AuditEntry {
	return AuditEntry{KeyFingerprint: "3fa1c2d9", Action: action, Status: 204, RequestID: uuid.NewString(),
		Details: map[string]any{"reason": reason}}
}

func auditCount(t *testing.T, st *Store, action string) int {
	t.Helper()
	rows, err := st.AuditSince(context.Background(), time.Now().Add(-time.Hour), 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Action == action {
			n++
		}
	}
	return n
}

// The block is on the user row every request loads; it and its audit row commit together, a repeat keeps the first
// blocked_at and is audited again, an audit row that cannot be written leaves the account as it was, and nothing
// of the account is deleted.
func TestBlockAccountWithItsAudit(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	seedUser(t, st, pool, id)
	rowsBefore := owned(t, pool, id)
	const block, unblock = "POST /v1/admin/users/{id}/block", "DELETE /v1/admin/users/{id}/block"

	u, err := st.EnsureUser(ctx, Identity{ID: id})
	if err != nil || u.Blocked() {
		t.Fatalf("absent = open: %+v %v", u.BlockedAt, err)
	}
	e := launchAudit(block, "ticket 1")
	e.TargetUser = &id
	if err := st.BlockAccount(ctx, id, e); err != nil {
		t.Fatal(err)
	}
	u, err = st.EnsureUser(ctx, Identity{ID: id})
	if err != nil || !u.Blocked() {
		t.Fatalf("blocked: %+v %v", u.BlockedAt, err)
	}
	first := *u.BlockedAt
	if raw, _ := json.Marshal(u); json.Valid(raw) && containsKey(t, raw, "blocked_at") {
		t.Fatal("the block is served with the user")
	}
	if err := st.BlockAccount(ctx, id, e); err != nil {
		t.Fatal(err)
	}
	if u, _ = st.EnsureUser(ctx, Identity{ID: id}); !u.BlockedAt.Equal(first) {
		t.Errorf("a repeat moved blocked_at: %v → %v", first, u.BlockedAt)
	}
	if n := auditCount(t, st, block); n != 2 {
		t.Errorf("block audit rows: %d, want 2", n)
	}

	// An audit row the database refuses (two actors) rolls the unblock back.
	bad := launchAudit(unblock, "ticket 2")
	other := uuid.New()
	bad.ActorUser = &other
	if err := st.UnblockAccount(ctx, id, bad); err == nil {
		t.Fatal("an unwritable audit row did not fail the unblock")
	}
	if u, _ = st.EnsureUser(ctx, Identity{ID: id}); !u.Blocked() {
		t.Fatal("the unblock committed without its audit row")
	}
	if err := st.UnblockAccount(ctx, id, launchAudit(unblock, "ticket 2")); err != nil {
		t.Fatal(err)
	}
	if u, _ = st.EnsureUser(ctx, Identity{ID: id}); u.Blocked() {
		t.Fatal("still blocked")
	}
	if err := st.UnblockAccount(ctx, id, launchAudit(unblock, "ticket 3")); err != nil {
		t.Fatalf("a repeated unblock: %v", err)
	}
	if n := auditCount(t, st, unblock); n != 2 {
		t.Errorf("unblock audit rows: %d, want 2", n)
	}
	if err := st.BlockAccount(ctx, uuid.New(), launchAudit(block, "nobody")); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown account: %v", err)
	}
	if n := auditCount(t, st, block); n != 2 {
		t.Errorf("an unknown account was audited by the store: %d rows", n)
	}
	if got := owned(t, pool, id); got != rowsBefore {
		t.Errorf("the account's rows: %d before, %d after", rowsBefore, got)
	}
}

func containsKey(t *testing.T, raw []byte, key string) bool {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	_, ok := m[key]
	return ok
}

// A pause is a row: listed with its actor and reason, a repeat keeps since and replaces the reason and
// Retry-After, a row of a scope this build does not know is ignored, a resume deletes the row (also when there is
// none), and each change is audited in its transaction.
func TestMaintenancePauses(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	list := func() []model.AdminMaintenancePause {
		t.Helper()
		p, err := st.MaintenancePauses(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := list(); p == nil || len(p) != 0 {
		t.Fatalf("absent = open: %+v", p)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO maintenance_pauses (scope, retry_after_sec, reason) VALUES ('future_scope', 60, 'a later build')`); err != nil {
		t.Fatal(err)
	}
	if p := list(); len(p) != 0 {
		t.Fatalf("an unknown scope is listed: %+v", p)
	}
	const pause, resume = "POST /v1/admin/maintenance/{scope}", "DELETE /v1/admin/maintenance/{scope}"
	if err := st.PauseScope(ctx, model.ScopeSync, 300, "window OPS-31", launchAudit(pause, "window OPS-31")); err != nil {
		t.Fatal(err)
	}
	p := list()
	if len(p) != 1 || p[0].Scope != model.ScopeSync || p[0].RetryAfterSec != 300 || p[0].Reason != "window OPS-31" ||
		p[0].PausedBy.Kind != model.ActorKey || p[0].PausedBy.ID == nil || *p[0].PausedBy.ID != "3fa1c2d9" || p[0].Since.IsZero() {
		t.Fatalf("paused: %+v", p)
	}
	since := p[0].Since
	operator := uuid.New()
	again := launchAudit(pause, "longer")
	again.KeyFingerprint, again.ActorUser = "", &operator
	if err := st.PauseScope(ctx, model.ScopeSync, 900, "longer", again); err != nil {
		t.Fatal(err)
	}
	p = list()
	if len(p) != 1 || !p[0].Since.Equal(since) || p[0].RetryAfterSec != 900 || p[0].Reason != "longer" || p[0].PausedBy.Kind != model.ActorKey {
		t.Fatalf("a repeat: %+v", p)
	}
	if err := st.PauseScope(ctx, model.ScopeAll, 30, "all", launchAudit(pause, "all")); err != nil {
		t.Fatal(err)
	}
	if p = list(); len(p) != 2 {
		t.Fatalf("two pauses: %+v", p)
	}
	for _, scope := range []string{model.ScopeSync, model.ScopeSync, model.ScopePush} {
		if err := st.ResumeScope(ctx, scope, launchAudit(resume, "done")); err != nil {
			t.Fatal(err)
		}
	}
	if p = list(); len(p) != 1 || p[0].Scope != model.ScopeAll {
		t.Fatalf("after the resumes: %+v", p)
	}
	if auditCount(t, st, pause) != 3 || auditCount(t, st, resume) != 3 {
		t.Errorf("audit rows: %d pauses, %d resumes", auditCount(t, st, pause), auditCount(t, st, resume))
	}
	// The table's checks hold what the admin route checks.
	for _, q := range []string{
		`INSERT INTO maintenance_pauses (scope, retry_after_sec, reason) VALUES ('push', 29, 'x')`,
		`INSERT INTO maintenance_pauses (scope, retry_after_sec, reason) VALUES ('push', 3601, 'x')`,
		`INSERT INTO maintenance_pauses (scope, retry_after_sec, reason) VALUES ('push', 60, '  ')`,
	} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
}
