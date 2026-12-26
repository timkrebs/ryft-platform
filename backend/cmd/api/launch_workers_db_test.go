package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// D469: the token refresh claims nothing while connections (or all) is paused, and fails the step without a claim
// when the pause state cannot be read; a blocked account's link is not refreshed until the unblock; the due time
// stays meanwhile. Postgres (testPool).
func TestConnectRefreshHoldsUnderPauseAndBlock(t *testing.T) {
	rg := newConnRig(t)
	ctx := context.Background()
	user := rg.account()
	rg.connectAccount(user, "fake")
	if _, err := rg.pool.Exec(ctx, `UPDATE connection_tokens SET refresh_due_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	var due time.Time
	if err := rg.pool.QueryRow(ctx, `SELECT refresh_due_at FROM connection_tokens WHERE user_id=$1`, user).Scan(&due); err != nil {
		t.Fatal(err)
	}
	calls0 := len(rg.fake.Calls())
	untouched := func(what string) {
		t.Helper()
		var now time.Time
		if err := rg.pool.QueryRow(ctx, `SELECT refresh_due_at FROM connection_tokens WHERE user_id=$1`, user).Scan(&now); err != nil {
			t.Fatal(err)
		}
		if !now.Equal(due) || len(rg.fake.Calls()) != calls0 {
			t.Fatalf("%s: claimed (due %v → %v) or called the provider (%d → %d)", what, due, now, calls0, len(rg.fake.Calls()))
		}
	}
	for _, scope := range []string{model.ScopeConnections, model.ScopeAll} {
		rg.conn.pauses = pausesOf(scope)
		if err := rg.conn.refreshStep(ctx); err != nil {
			t.Fatalf("%s paused: %v", scope, err)
		}
		untouched(scope + " paused")
	}
	rg.conn.pauses = func(context.Context) ([]model.AdminMaintenancePause, error) { return nil, errors.New("db down") }
	if err := rg.conn.refreshStep(ctx); err == nil {
		t.Fatal("an unknown pause state: the step must fail")
	}
	untouched("pause unknown")

	rg.conn.pauses = pausesOf(model.ScopeSync) // another scope: open
	audit := store.AuditEntry{KeyFingerprint: "3fa1c2d9", Action: "POST /v1/admin/users/{id}/block", Status: 204,
		RequestID: uuid.NewString(), TargetUser: &user, Details: map[string]any{"reason": "test"}}
	if err := rg.st.BlockAccount(ctx, user, audit); err != nil {
		t.Fatal(err)
	}
	if err := rg.conn.refreshStep(ctx); err != nil {
		t.Fatal(err)
	}
	untouched("blocked")
	audit.Action = "DELETE /v1/admin/users/{id}/block"
	if err := rg.st.UnblockAccount(ctx, user, audit); err != nil {
		t.Fatal(err)
	}
	if err := rg.conn.refreshStep(ctx); err != nil {
		t.Fatal(err)
	}
	if len(rg.fake.Calls()) == calls0 {
		t.Fatal("the unblocked account's link was not refreshed")
	}
}

func pausesOf(scopes ...string) func(context.Context) ([]model.AdminMaintenancePause, error) {
	return func(context.Context) ([]model.AdminMaintenancePause, error) {
		out := []model.AdminMaintenancePause{}
		for _, s := range scopes {
			out = append(out, model.AdminMaintenancePause{Scope: s, RetryAfterSec: 300})
		}
		return out, nil
	}
}
