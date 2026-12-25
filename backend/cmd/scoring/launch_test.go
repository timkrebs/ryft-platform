package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// fakeDefer is the store as deferring and the drain see it: the pause rows, the blocked accounts and
// scoring_deferred (ON CONFLICT DO NOTHING on the id, a blocked account's rows not listed, oldest first).
type fakeDefer struct {
	paused   []string
	pauseErr error
	blocked  map[uuid.UUID]bool
	blockErr error
	gone     map[uuid.UUID]bool
	rows     []store.DeferredEvent
}

func (f *fakeDefer) MaintenancePauses(context.Context) ([]model.AdminMaintenancePause, error) {
	out := []model.AdminMaintenancePause{}
	for _, s := range f.paused {
		out = append(out, model.AdminMaintenancePause{Scope: s, RetryAfterSec: 300})
	}
	return out, f.pauseErr
}

func (f *fakeDefer) AccountBlocked(_ context.Context, id uuid.UUID) (bool, error) {
	if f.gone[id] {
		return false, store.ErrNotFound
	}
	return f.blocked[id], f.blockErr
}

func (f *fakeDefer) DeferScoring(_ context.Context, id string, user uuid.UUID, event []byte) error {
	if f.gone[user] {
		return store.ErrNotFound
	}
	if !slices.ContainsFunc(f.rows, func(r store.DeferredEvent) bool { return r.ID == id }) {
		f.rows = append(f.rows, store.DeferredEvent{ID: id, User: user, Event: event})
	}
	return nil
}

func (f *fakeDefer) DeferredScoring(_ context.Context, limit int) ([]store.DeferredEvent, error) {
	var out []store.DeferredEvent
	for _, r := range f.rows {
		if !f.blocked[r.User] && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeDefer) DropDeferredScoring(_ context.Context, id string) error {
	f.rows = slices.DeleteFunc(f.rows, func(r store.DeferredEvent) bool { return r.ID == id })
	return nil
}

// countingHandle is the push's handler: it counts what it scored and answers with err.
type countingHandle struct {
	scored []model.IngestedEvent
	err    error
}

func (c *countingHandle) handle(_ context.Context, ev model.IngestedEvent) error {
	if c.err != nil {
		return c.err
	}
	c.scored = append(c.scored, ev)
	return nil
}

var quietLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func syncEvent(user uuid.UUID, days ...string) model.IngestedEvent {
	return model.IngestedEvent{UserID: user, Days: days, Reason: model.ReasonSync, RequestID: "rid"}
}

// The id an event is deferred under is its own: the same event again (days in any order) is the same id, another
// event another one.
func TestDeferredEventID(t *testing.T) {
	u := uuid.New()
	a, body, err := deferredEvent(syncEvent(u, "2026-12-25", "2026-12-24"))
	if err != nil || len(a) != 64 || len(body) == 0 {
		t.Fatalf("%q %s %v", a, body, err)
	}
	for _, same := range []model.IngestedEvent{syncEvent(u, "2026-12-25", "2026-12-24"), syncEvent(u, "2026-12-24", "2026-12-25")} {
		if b, _, _ := deferredEvent(same); b != a {
			t.Errorf("the same event: %s, want %s", b, a)
		}
	}
	other := syncEvent(u, "2026-12-25")
	if b, _, _ := deferredEvent(other); b == a {
		t.Error("another event has the same id")
	}
	other = syncEvent(uuid.New(), "2026-12-25", "2026-12-24")
	if b, _, _ := deferredEvent(other); b == a {
		t.Error("another account's event has the same id")
	}
}

// D469: while scoring (or all) is paused an event is kept and acked, nothing is scored; its redelivery is the same
// row; the resume's pass scores it once and deletes the row; another pass scores nothing again.
func TestScoringPauseDefersAndDrainsOnce(t *testing.T) {
	for _, scope := range []string{model.ScopeScoring, model.ScopeAll} {
		t.Run(scope, func(t *testing.T) {
			st, h := &fakeDefer{paused: []string{scope}}, &countingHandle{}
			gated := deferring(quietLog, st, h.handle)
			u := uuid.New()
			for _, ev := range []model.IngestedEvent{syncEvent(u, "2026-12-25"), syncEvent(u, "2026-12-25")} {
				if err := gated(t.Context(), ev); err != nil {
					t.Fatalf("a paused event is acked: %v", err)
				}
			}
			if len(h.scored) != 0 || len(st.rows) != 1 {
				t.Fatalf("scored %d, deferred %d rows (want 0 and 1)", len(h.scored), len(st.rows))
			}
			refreshed := 0
			pass := passWork(quietLog, st, h.handle, func(context.Context) { refreshed++ })
			pass(t.Context()) // still paused: nothing
			if len(h.scored) != 0 || refreshed != 0 || len(st.rows) != 1 {
				t.Fatalf("a paused pass: scored %d, refreshed %d, rows %d", len(h.scored), refreshed, len(st.rows))
			}
			st.paused = nil // resumed
			pass(t.Context())
			if len(h.scored) != 1 || h.scored[0].UserID != u || !slices.Equal(h.scored[0].Days, []string{"2026-12-25"}) ||
				h.scored[0].Reason != model.ReasonSync || refreshed != 1 || len(st.rows) != 0 {
				t.Fatalf("the resume: scored %+v, refreshed %d, rows %d", h.scored, refreshed, len(st.rows))
			}
			pass(t.Context())
			if len(h.scored) != 1 || refreshed != 2 {
				t.Fatalf("scored again: %d", len(h.scored))
			}
		})
	}
}

// D469: a blocked account's event is kept and acked; the pass leaves it while the block lasts and drains it after
// the unblock. Another account is scored as before.
func TestScoringBlockDefersUntilTheUnblock(t *testing.T) {
	blocked, open := uuid.New(), uuid.New()
	st, h := &fakeDefer{blocked: map[uuid.UUID]bool{blocked: true}}, &countingHandle{}
	gated := deferring(quietLog, st, h.handle)
	for _, u := range []uuid.UUID{blocked, open} {
		if err := gated(t.Context(), syncEvent(u, "2026-12-25")); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.scored) != 1 || h.scored[0].UserID != open || len(st.rows) != 1 || st.rows[0].User != blocked {
		t.Fatalf("scored %+v, rows %+v", h.scored, st.rows)
	}
	pass := passWork(quietLog, st, h.handle, func(context.Context) {})
	pass(t.Context())
	if len(h.scored) != 1 || len(st.rows) != 1 {
		t.Fatalf("drained while blocked: %+v", h.scored)
	}
	st.blocked = nil
	pass(t.Context())
	if len(h.scored) != 2 || h.scored[1].UserID != blocked || len(st.rows) != 0 {
		t.Fatalf("after the unblock: %+v, rows %d", h.scored, len(st.rows))
	}
}

// D469 (review class 6): a failed read of the pause or the block is an error, so Pub/Sub delivers the event again;
// nothing is scored, nothing kept, and the pass does nothing.
func TestScoringFailedReadsRetry(t *testing.T) {
	for name, st := range map[string]*fakeDefer{
		"pause": {pauseErr: errors.New("db down")},
		"block": {blockErr: errors.New("db down")},
	} {
		t.Run(name, func(t *testing.T) {
			h := &countingHandle{}
			err := deferring(quietLog, st, h.handle)(t.Context(), syncEvent(uuid.New(), "2026-12-25"))
			if err == nil || events.IsPermanent(err) || events.IsBad(err) {
				t.Fatalf("want a retry, got %v", err)
			}
			if len(h.scored) != 0 || len(st.rows) != 0 {
				t.Fatalf("scored %d, rows %d", len(h.scored), len(st.rows))
			}
		})
	}
	st, h, refreshed := &fakeDefer{pauseErr: errors.New("db down")}, &countingHandle{}, 0
	st.rows = []store.DeferredEvent{{ID: "e1", User: uuid.New(), Event: []byte(`{"days":["2026-12-25"]}`)}}
	passWork(quietLog, st, h.handle, func(context.Context) { refreshed++ })(t.Context())
	if len(h.scored) != 0 || refreshed != 0 || len(st.rows) != 1 {
		t.Fatalf("an unknown pause state ran the pass: scored %d, refreshed %d, rows %d", len(h.scored), refreshed, len(st.rows))
	}
}

// Review class 7: no pause row (or another scope's) and NULL blocked_at score at once, as before; a deleted
// account's event goes to the handler, which drops it as before.
func TestScoringOpenWithoutAPauseOrBlock(t *testing.T) {
	gone := uuid.New()
	st, h := &fakeDefer{paused: []string{model.ScopeSync, model.ScopePush, "rescoring"}, gone: map[uuid.UUID]bool{gone: true}}, &countingHandle{}
	gated := deferring(quietLog, st, h.handle)
	for _, u := range []uuid.UUID{uuid.New(), gone} {
		if err := gated(t.Context(), syncEvent(u, "2026-12-25")); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.scored) != 2 || len(st.rows) != 0 {
		t.Fatalf("scored %d, deferred %d", len(h.scored), len(st.rows))
	}
	refreshed := 0
	passWork(quietLog, st, h.handle, func(context.Context) { refreshed++ })(t.Context())
	if refreshed != 1 {
		t.Fatal("the pass did not run")
	}
}

// A replay that fails keeps its row for the next pass (tried once a pass) and does not hold back the others; a
// replay the handler drops (a deleted account) deletes its row.
func TestScoringDrainKeepsAFailedReplay(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	st := &fakeDefer{}
	for _, u := range []uuid.UUID{a, b} {
		id, body, _ := deferredEvent(syncEvent(u, "2026-12-25"))
		st.rows = append(st.rows, store.DeferredEvent{ID: id, User: u, Event: body})
	}
	calls := map[uuid.UUID]int{}
	handle := func(_ context.Context, ev model.IngestedEvent) error {
		calls[ev.UserID]++
		if ev.UserID == a {
			return errors.New("transient")
		}
		return nil
	}
	drainDeferred(t.Context(), quietLog, st, handle)
	if calls[a] != 1 || calls[b] != 1 || len(st.rows) != 1 || st.rows[0].User != a {
		t.Fatalf("calls %v, rows %+v", calls, st.rows)
	}
	handle = func(context.Context, model.IngestedEvent) error { return events.Permanent(store.ErrNotFound) }
	drainDeferred(t.Context(), quietLog, st, handle)
	if len(st.rows) != 0 {
		t.Fatalf("a dropped replay keeps its row: %+v", st.rows)
	}
}

// The drain stops at the tick's budget, between two events, and leaves the rest for the next pass; the event the
// budget ended during is scored and its row still deleted.
func TestScoringDrainRespectsTheBudget(t *testing.T) {
	st := &fakeDefer{}
	for i := range 5 {
		u := uuid.New()
		id, body, _ := deferredEvent(syncEvent(u, fmt.Sprintf("2026-12-%02d", 20+i)))
		st.rows = append(st.rows, store.DeferredEvent{ID: id, User: u, Event: body})
	}
	ctx, cancel := context.WithCancel(t.Context())
	n := 0
	drainDeferred(ctx, quietLog, st, func(context.Context, model.IngestedEvent) error {
		if n++; n == 2 {
			cancel()
		}
		return nil
	})
	if n != 2 || len(st.rows) != 3 {
		t.Fatalf("replayed %d, rows left %d (want 2 and 3)", n, len(st.rows))
	}
}
