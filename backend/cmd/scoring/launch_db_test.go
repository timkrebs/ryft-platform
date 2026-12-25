package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// D469 on Postgres, through the push's path and the pass: a scoring pause keeps the event (its redelivery is the same
// row) and scores nothing; the paused pass does nothing; the resume's pass scores it once and deletes the row. A
// block does the same until the unblock. Opt-in: RYFT_TEST_POSTGRES_URL.
func TestScoringPauseAndBlockWithPostgres(t *testing.T) {
	st, engine, user, pool := scoringStoreAndPool(t)
	ctx := context.Background()
	calls := 0
	handle := func(ctx context.Context, ev model.IngestedEvent) error {
		calls++
		return handleEvent(ctx, quietLog, engine, st, ev)
	}
	gated := deferring(quietLog, st, handle, handle)
	refreshed := 0
	pass := passWork(quietLog, st, handle, func(context.Context) { refreshed++ })
	ev := model.IngestedEvent{UserID: user, Days: []string{time.Now().UTC().Format(time.DateOnly)}, Reason: model.ReasonSync, RequestID: "rid"}
	audit := func(action string) store.AuditEntry {
		return store.AuditEntry{KeyFingerprint: "3fa1c2d9", Action: action, Status: 204, RequestID: uuid.NewString(),
			Details: map[string]any{"reason": "test"}, TargetUser: &user}
	}
	deferred := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM scoring_deferred WHERE user_id = $1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	scores := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM daily_scores WHERE user_id = $1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if err := st.TouchDevice(ctx, user, uuid.New(), "phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	if active, err := st.ActiveUsers(ctx, time.Now().Add(-activeWindow)); err != nil || len(active) != 1 {
		t.Fatalf("NULL blocked_at: the timer pass lists the account: %v %v", active, err)
	}
	if err := st.PauseScope(ctx, model.ScopeScoring, 300, "test", audit("POST /v1/admin/maintenance/{scope}")); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the event and its redelivery
		if err := gated(ctx, ev); err != nil {
			t.Fatalf("a paused event is acked: %v", err)
		}
	}
	if calls != 0 || deferred() != 1 || scores() != 0 {
		t.Fatalf("paused: %d scored, %d deferred, %d scores", calls, deferred(), scores())
	}
	pass(ctx)
	if calls != 0 || refreshed != 0 || deferred() != 1 {
		t.Fatalf("the paused pass ran: %d scored, %d refreshed", calls, refreshed)
	}
	if err := st.ResumeScope(ctx, model.ScopeScoring, audit("DELETE /v1/admin/maintenance/{scope}")); err != nil {
		t.Fatal(err)
	}
	pass(ctx)
	if calls != 1 || refreshed != 1 || deferred() != 0 {
		t.Fatalf("the resume: %d scored, %d refreshed, %d deferred", calls, refreshed, deferred())
	}
	pass(ctx)
	if calls != 1 {
		t.Fatalf("scored twice: %d", calls)
	}

	if err := st.BlockAccount(ctx, user, audit("POST /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	if err := gated(ctx, ev); err != nil {
		t.Fatalf("a blocked account's event is acked: %v", err)
	}
	pass(ctx)
	if calls != 1 || deferred() != 1 {
		t.Fatalf("blocked: %d scored, %d deferred", calls, deferred())
	}
	// SEC1: a deletion's event passes the block, scored at once and not kept.
	erased := model.IngestedEvent{UserID: user, Days: ev.Days, Reason: model.ReasonDisconnect}
	if err := gated(ctx, erased); err != nil || calls != 2 || deferred() != 1 {
		t.Fatalf("a blocked account's disconnect: %v, %d scored, %d deferred", err, calls, deferred())
	}
	if active, err := st.ActiveUsers(ctx, time.Now().Add(-activeWindow)); err != nil || len(active) != 0 {
		t.Fatalf("the timer pass lists a blocked account: %v %v", active, err)
	}
	if err := st.UnblockAccount(ctx, user, audit("DELETE /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	pass(ctx)
	if calls != 3 || deferred() != 0 {
		t.Fatalf("after the unblock: %d scored, %d deferred", calls, deferred())
	}
}
