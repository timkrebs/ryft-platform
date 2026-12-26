package main

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func connectPauses(scopes ...string) controls.Pauses {
	return func(context.Context) ([]model.AdminMaintenancePause, error) {
		out := []model.AdminMaintenancePause{}
		for _, s := range scopes {
			out = append(out, model.AdminMaintenancePause{Scope: s, RetryAfterSec: 300})
		}
		return out, nil
	}
}

func unreadablePauses(context.Context) ([]model.AdminMaintenancePause, error) {
	return nil, errors.New("db down")
}

// tickCounter counts the tick's sweeps on the stub.
type tickCounter struct {
	*stubStore
	republish, expire, purge int
}

func (s *tickCounter) RepublishInbox(ctx context.Context, n int, emit func(pgx.Tx, model.InboxReceivedEvent) error) (int, error) {
	s.republish++
	return s.stubStore.RepublishInbox(ctx, n, emit)
}
func (s *tickCounter) ExpireInbox(ctx context.Context, n int) (int64, error) {
	s.expire++
	return s.stubStore.ExpireInbox(ctx, n)
}
func (s *tickCounter) PurgeInbox(ctx context.Context, n int) (map[string]int64, error) {
	s.purge++
	return s.stubStore.PurgeInbox(ctx, n)
}

// D469: a partner push is accepted into the inbox while connections (or all) is paused, never refused; its
// processing waits: the row stays pending and untouched (no attempt counted) and the event is acked. After the
// resume the same row is processed.
func TestConnectPushAcceptedWhilePausedAndProcessedAfter(t *testing.T) {
	for _, scope := range []string{model.ScopeConnections, model.ScopeAll} {
		t.Run(scope, func(t *testing.T) {
			rg := newRig(t)
			rg.st.user = consented()
			rg.hook.pauses = connectPauses(scope)
			if w := rg.signed(goodPush); w.Code != 200 || len(rg.st.stored) != 1 {
				t.Fatalf("the push while paused: %d, stored %d", w.Code, len(rg.st.stored))
			}
			pushed := len(rg.events)
			row := sleepRow(rg.now)
			if err := rg.consume(row); err != nil {
				t.Fatalf("a paused row is acked: %v", err)
			}
			if rg.st.bumps != 0 || len(rg.st.applied) != 0 || len(rg.st.finished) != 0 || len(rg.events) != pushed {
				t.Fatalf("processed while paused: bumps %d applied %d finished %v", rg.st.bumps, len(rg.st.applied), rg.st.finished)
			}
			rg.hook.pauses = connectPauses(model.ScopeSync) // resumed; another scope pauses nothing here
			if err := rg.consume(row); err != nil || rg.st.bumps != 1 || len(rg.st.applied) != 1 {
				t.Fatalf("after the resume: %v bumps %d applied %d", err, rg.st.bumps, len(rg.st.applied))
			}
		})
	}
}

// A failed read of the pause is a retry: nothing processed, nothing lost (the row stays pending).
func TestConnectInboxUnknownPauseRetries(t *testing.T) {
	rg := newRig(t)
	rg.st.user = consented()
	rg.hook.pauses = unreadablePauses
	if err := rg.consume(sleepRow(rg.now)); err == nil {
		t.Fatal("an unknown pause state is acked")
	}
	if rg.st.bumps != 0 || len(rg.st.applied) != 0 || len(rg.st.finished) != 0 {
		t.Fatal("processed with an unknown pause state")
	}
}

// D469: a blocked account's row is held (acked, untouched) and processed once the account is unblocked; a blocked
// account's deregistration still runs.
func TestConnectInboxHoldsABlockedAccount(t *testing.T) {
	rg := newRig(t)
	rg.st.user = consented()
	row := sleepRow(rg.now)
	row.Blocked = true
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if rg.st.bumps != 0 || len(rg.st.applied) != 0 || len(rg.st.finished) != 0 || len(rg.events) != 0 {
		t.Fatalf("processed for a blocked account: bumps %d applied %d", rg.st.bumps, len(rg.st.applied))
	}
	row.Blocked = false
	if err := rg.consume(row); err != nil || rg.st.bumps != 1 || len(rg.st.applied) != 1 {
		t.Fatalf("after the unblock: %v bumps %d applied %d", err, rg.st.bumps, len(rg.st.applied))
	}
	dereg := store.InboxItem{ID: 8, UserID: uuid.New(), Provider: "fake", Kind: "deregistration", RecordID: "d", State: "pending",
		Payload: []byte(`{"kind":"deregistration"}`), Blocked: true}
	if err := rg.consume(dereg); err != nil || rg.st.deregCalls != 1 {
		t.Fatalf("a blocked account's deregistration: %v %d", err, rg.st.deregCalls)
	}
}

// The tick: no republish and no expiry while connections or all is paused (or its state cannot be read: then the
// step fails), so a paused row never expires; the purge always. Absent pause: as before.
func TestConnectTickWhilePaused(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pauses controls.Pauses
		sweeps int // republish and expiry
		fails  bool
	}{
		{"no pause", nil, 1, false},
		{"another scope", connectPauses(model.ScopePush), 1, false},
		{"paused", connectPauses(model.ScopeConnections), 0, false},
		{"all paused", connectPauses(model.ScopeAll), 0, false},
		{"unknown", unreadablePauses, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := newRig(t)
			counter := &tickCounter{stubStore: rg.st}
			rg.hook.st = counter
			rg.hook.pauses = tc.pauses
			err := rg.hook.tick(context.Background())
			if (err != nil) != tc.fails || counter.republish != tc.sweeps || counter.expire != tc.sweeps || counter.purge != 1 {
				t.Fatalf("err %v republish %d expire %d purge %d", err, counter.republish, counter.expire, counter.purge)
			}
		})
	}
}
