package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

func setBlocked(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, blocked bool) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE users SET blocked_at = CASE WHEN $2 THEN now() END WHERE id = $1`, id, blocked); err != nil {
		t.Fatal(err)
	}
}

// D469, as the roles the workers run under: notify reads nothing of a blocked account (Recipient says
// ErrAccountBlocked, the stale check leaves it out), scoring's timer pass leaves it out, and the block read and the
// deferred events work as ryft_scoring. A NULL blocked_at is everything as before (review class 7).
func TestWorkersLeaveBlockedAccountsOut(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	ns, ss := asNotify(t, pool), asPushRole(t, pool, "ryft_scoring")
	now := time.Now().UTC().Truncate(time.Second)
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertSamples(ctx, id, []model.Sample{sample(now.Add(-21 * time.Hour))}); err != nil {
			t.Fatal(err)
		}
		if err := st.RegisterPushToken(ctx, id, uuid.New(), model.PushRegistration{Token: hexToken(id), Env: "production", Locale: "en"}); err != nil {
			t.Fatal(err)
		}
		if err := st.TouchDevice(ctx, id, uuid.New(), "phone", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	listed := func() (stale, active []uuid.UUID) {
		t.Helper()
		cands, err := ns.StaleCandidates(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cands {
			stale = append(stale, c.ID)
		}
		if active, err = ss.ActiveUsers(ctx, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		return stale, active
	}
	both := func(ids []uuid.UUID) bool { return slices.Contains(ids, a) && slices.Contains(ids, b) }
	if stale, active := listed(); !both(stale) || !both(active) {
		t.Fatalf("NULL blocked_at lists both: stale %v active %v", stale, active)
	}
	if r, err := ns.Recipient(ctx, a); err != nil || r.ID != a || len(r.Tokens) != 1 {
		t.Fatalf("recipient before the block: %+v %v", r, err)
	}

	setBlocked(t, pool, a, true)
	if _, err := ns.Recipient(ctx, a); !errors.Is(err, ErrAccountBlocked) {
		t.Fatalf("a blocked recipient: %v", err)
	}
	if _, err := ns.Recipient(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted recipient is still not found: %v", err)
	}
	stale, active := listed()
	if slices.Contains(stale, a) || slices.Contains(active, a) || !slices.Contains(stale, b) || !slices.Contains(active, b) {
		t.Fatalf("blocked: stale %v active %v", stale, active)
	}
	if blocked, err := ss.AccountBlocked(ctx, a); err != nil || !blocked {
		t.Fatalf("AccountBlocked as scoring: %v %v", blocked, err)
	}
	if _, err := ss.AccountBlocked(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AccountBlocked of nobody: %v", err)
	}
	if set, err := st.BlockedAccounts(ctx); err != nil || !set[a] || set[b] {
		t.Fatalf("BlockedAccounts: %v %v", set, err)
	}

	setBlocked(t, pool, a, false)
	if stale, active := listed(); !both(stale) || !both(active) {
		t.Fatalf("unblocked: stale %v active %v", stale, active)
	}
	if _, err := ns.Recipient(ctx, a); err != nil {
		t.Fatalf("recipient after the unblock: %v", err)
	}
}

// D469 (0124's claim_wearable): a blocked account's partner delivery is not leased, so its attempts stay as they
// were; after the unblock it is leased as before.
func TestWearableClaimLeavesABlockedAccountOut(t *testing.T) {
	f := newLeaseFixture(t)
	f.enqueue(t)
	setBlocked(t, f.pool, f.owner, true)
	job, err := f.st.ClaimWearable(f.ctx, f.now, relayPolicyFixture, []string{"garmin"})
	if err != nil || job != nil {
		t.Fatalf("a blocked account's delivery was leased: %+v %v", job, err)
	}
	var attempts int
	if err := f.pool.QueryRow(f.ctx, `SELECT attempts FROM nutrition.wearable_inbox WHERE completed_at IS NULL`).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatalf("attempts used while blocked: %d %v", attempts, err)
	}
	setBlocked(t, f.pool, f.owner, false)
	if j := f.claim(t, f.now); j.User != f.owner || j.Attempt != 1 {
		t.Fatalf("after the unblock: %+v", j)
	}
}

// scoring_deferred as ryft_scoring: a redelivery is one row, a blocked account's rows are not listed until the
// unblock, the list is oldest first, a row goes only when dropped, a deleted account's event is ErrNotFound, and the
// account's deletion takes its rows.
func TestDeferredScoringRows(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	ss := asPushRole(t, pool, "ryft_scoring")
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []struct {
		id   string
		user uuid.UUID
	}{{"e1", a}, {"e2", b}, {"e1", a}, {"e3", a}} {
		if err := ss.DeferScoring(ctx, d.id, d.user, []byte(`{"user_id":"`+d.user.String()+`","days":["2026-12-25"],"reason":"sync"}`)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // received_at orders them
	}
	if err := ss.DeferScoring(ctx, "e9", uuid.New(), []byte(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted account's event: %v", err)
	}
	ids := func() []string {
		t.Helper()
		rows, err := ss.DeferredScoring(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"e1", "e2", "e3"}) {
		t.Fatalf("a redelivery is one row, oldest first: %v", got)
	}
	setBlocked(t, pool, a, true)
	if got := ids(); !slices.Equal(got, []string{"e2"}) {
		t.Fatalf("a blocked account's rows wait: %v", got)
	}
	setBlocked(t, pool, a, false)
	if err := ss.DropDeferredScoring(ctx, "e1"); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !slices.Equal(got, []string{"e2", "e3"}) {
		t.Fatalf("after the drop: %v", got)
	}
	if err := st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !slices.Equal(got, []string{"e2"}) {
		t.Fatalf("the deletion takes the account's rows: %v", got)
	}
}

// D469 in the connect inbox: a blocked account's rows are held (InboxRow says Blocked, the republish leaves them
// out) and republished after the unblock; its deregistration is never held; the expiry and the purge keep running
// for it; and the refresh claim leaves its links out until the unblock.
func TestInboxAndRefreshHoldABlockedAccount(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	for _, it := range []HookItem{item("sleep", "held", "p1", 1, `{"id":"held"}`), item("sleep", "ancient", "p1", 1, `{"id":"ancient"}`),
		item("deregistration", "bye", "p1", 1, `{}`)} {
		if got := store1(t, st, it); got != HookStored {
			t.Fatalf("%s: %s", it.RecordID, got)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET received_at = now() - interval '2 hours' WHERE record_id IN ('held','bye')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET received_at = now() - interval '8 days' WHERE record_id = 'ancient'`); err != nil {
		t.Fatal(err)
	}
	var held int64
	if err := pool.QueryRow(ctx, `SELECT id FROM provider_inbox WHERE record_id='held'`).Scan(&held); err != nil {
		t.Fatal(err)
	}
	republish := func() []string {
		t.Helper()
		var kinds []string
		if _, err := st.RepublishInbox(ctx, 100, func(_ pgx.Tx, ev model.InboxReceivedEvent) error {
			kinds = append(kinds, ev.Kind)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(kinds)
		return kinds
	}
	if row, err := st.InboxRow(ctx, held); err != nil || row.Blocked {
		t.Fatalf("not blocked: %+v %v", row, err)
	}

	setBlocked(t, pool, u, true)
	if row, err := st.InboxRow(ctx, held); err != nil || !row.Blocked || row.State != "pending" {
		t.Fatalf("blocked: %+v %v", row, err)
	}
	if got := republish(); !slices.Equal(got, []string{"deregistration"}) {
		t.Fatalf("a blocked account's republish: %v", got)
	}
	if n, err := st.ExpireInbox(ctx, 500); err != nil || n != 1 {
		t.Fatalf("the expiry runs for a blocked account: %d %v", n, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET processed_at = now() - interval '30 days' WHERE record_id = 'ancient'`); err != nil {
		t.Fatal(err)
	}
	if purged, err := st.PurgeInbox(ctx, 500); err != nil || purged["failed"] != 1 {
		t.Fatalf("the purge runs for a blocked account: %v %v", purged, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE connection_tokens SET refresh_due_at = now() - interval '1 minute' WHERE user_id = $1`, u); err != nil {
		t.Fatal(err)
	}
	gate := model.ConnectGate{Policy: policy}
	if due, err := st.ClaimRefreshes(ctx, 20, gate); err != nil || slices.ContainsFunc(due, func(d RefreshDue) bool { return d.UserID == u }) {
		t.Fatalf("a blocked account's refresh is claimed: %+v %v", due, err)
	}

	setBlocked(t, pool, u, false)
	if got := republish(); !slices.Equal(got, []string{"deregistration", "sleep"}) {
		t.Fatalf("after the unblock: %v", got)
	}
	if due, err := st.ClaimRefreshes(ctx, 20, gate); err != nil || len(due) != 1 || due[0].UserID != u {
		t.Fatalf("the unblocked account's refresh, due all along: %+v %v", due, err)
	}
	if row, err := st.InboxRow(ctx, held); err != nil || row.Blocked || row.State != "pending" || row.Attempts != 0 {
		t.Fatalf("held untouched: %+v %v", row, err)
	}
}
