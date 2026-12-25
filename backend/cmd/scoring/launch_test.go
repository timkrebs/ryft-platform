package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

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
	seq      int
	limits   []int // every read's limit
}

// put keeps ev as DeferScoring would, received after every row before it.
func (f *fakeDefer) put(t *testing.T, ev model.IngestedEvent) string {
	t.Helper()
	id, body, err := deferredEvent(ev)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.DeferScoring(t.Context(), id, ev.UserID, body); err != nil {
		t.Fatal(err)
	}
	return id
}

// putRaw keeps a row as it is stored (a body that may not decode).
func (f *fakeDefer) putRaw(id string, user uuid.UUID, body string) {
	f.seq++
	f.rows = append(f.rows, store.DeferredEvent{ID: id, User: user, Event: []byte(body), ReceivedAt: time.Unix(int64(f.seq), 0)})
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
		f.putRaw(id, user, string(event))
	}
	return nil
}

func (f *fakeDefer) DeferredScoring(_ context.Context, after store.DeferredCursor, limit int) ([]store.DeferredEvent, error) {
	f.limits = append(f.limits, limit)
	var out []store.DeferredEvent
	for _, r := range f.rows { // in received order
		past := r.ReceivedAt.After(after.At) || r.ReceivedAt.Equal(after.At) && r.ID > after.ID
		if past && !f.blocked[r.User] && len(out) < limit {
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
			gated := deferring(quietLog, st, h.handle, h.handle)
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
	gated := deferring(quietLog, st, h.handle, h.handle)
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
			err := deferring(quietLog, st, h.handle, h.handle)(t.Context(), syncEvent(uuid.New(), "2026-12-25"))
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
	gated := deferring(quietLog, st, h.handle, h.handle)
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
		st.put(t, syncEvent(u, "2026-12-25"))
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
		st.put(t, syncEvent(uuid.New(), fmt.Sprintf("2026-12-%02d", 20+i)))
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

// CR4: more failing rows than a page never stall the drain: it pages past them (each tried once a pass), reaches
// the good row behind them, and every read takes the same limit.
func TestScoringDrainPagesPastFailures(t *testing.T) {
	st := &fakeDefer{}
	failing := map[uuid.UUID]bool{}
	for range drainBatch + 20 {
		u := uuid.New()
		failing[u] = true
		st.put(t, syncEvent(u, "2026-12-25"))
	}
	good := uuid.New()
	st.put(t, syncEvent(good, "2026-12-25"))
	calls := map[uuid.UUID]int{}
	drainDeferred(t.Context(), quietLog, st, func(_ context.Context, ev model.IngestedEvent) error {
		calls[ev.UserID]++
		if failing[ev.UserID] {
			return errors.New("transient")
		}
		return nil
	})
	if calls[good] != 1 || len(st.rows) != drainBatch+20 {
		t.Fatalf("the good row behind %d failures: called %d, rows left %d", drainBatch+20, calls[good], len(st.rows))
	}
	for u := range failing {
		if calls[u] != 1 {
			t.Fatalf("a failing row tried %d times in one pass", calls[u])
		}
	}
	for _, l := range st.limits {
		if l != drainBatch {
			t.Fatalf("a read's limit grew: %v", st.limits)
		}
	}
}

// CR4: a row that does not decode, and one whose replay is a bad event, are dropped (deleted, counted), never
// retried each pass; a coalesced event that is bad is replayed row by row, so only the bad row goes.
func TestScoringDrainDropsBadRows(t *testing.T) {
	st, u, v := &fakeDefer{}, uuid.New(), uuid.New()
	st.putRaw("garbled", u, `{"days":`)
	st.put(t, syncEvent(u, "bad-day"))
	st.put(t, syncEvent(u, "2026-12-24"))
	st.put(t, syncEvent(v, "bad-day"))
	var scored []model.IngestedEvent
	drainDeferred(t.Context(), quietLog, st, func(_ context.Context, ev model.IngestedEvent) error {
		scored = append(scored, ev)
		if slices.Contains(ev.Days, "bad-day") {
			return events.Bad(errors.New("not a day"))
		}
		return nil
	})
	if len(st.rows) != 0 {
		t.Fatalf("rows left: %+v", st.rows)
	}
	// u: the coalesced event (bad), then row by row: the bad one and the good one; v: its one bad row.
	if len(scored) != 4 || !slices.Equal(scored[0].Days, []string{"2026-12-24", "bad-day"}) {
		t.Fatalf("scored %+v", scored)
	}
}

// SRE3: one account's deferred syncs are scored as one event with the union of their days; a range is replayed on
// its own; nothing is announced (no session id reaches score: the drain is score only); every row goes.
func TestScoringDrainCoalescesPerAccount(t *testing.T) {
	st, u, other := &fakeDefer{}, uuid.New(), uuid.New()
	session := uuid.New()
	st.put(t, syncEvent(u, "2026-12-23", "2026-12-24"))
	st.put(t, model.IngestedEvent{UserID: u, Days: []string{"2026-12-24"}, Reason: "session_completed", SessionID: &session})
	st.put(t, syncEvent(other, "2026-12-20"))
	st.put(t, model.IngestedEvent{UserID: u, Days: []string{"2026-12-01", "2026-12-10"}, Reason: "recompute"})
	st.put(t, syncEvent(u, "2026-12-25"))
	var scored []model.IngestedEvent
	drainDeferred(t.Context(), quietLog, st, func(_ context.Context, ev model.IngestedEvent) error {
		scored = append(scored, ev)
		return nil
	})
	if len(st.rows) != 0 || len(scored) != 3 {
		t.Fatalf("scored %+v, rows left %d", scored, len(st.rows))
	}
	first := scored[0]
	if first.UserID != u || first.Reason != reasonDrained || first.SessionID != nil ||
		!slices.Equal(first.Days, []string{"2026-12-23", "2026-12-24", "2026-12-25"}) {
		t.Fatalf("the coalesced event: %+v", first)
	}
	if r := scored[1]; r.UserID != u || r.Reason != "recompute" || !slices.Equal(r.Days, []string{"2026-12-01", "2026-12-10"}) {
		t.Fatalf("the range: %+v", r)
	}
	if o := scored[2]; o.UserID != other || o.Reason != model.ReasonSync {
		t.Fatalf("the other account: %+v", o)
	}
}

// SEC1: a deletion's event (a disconnect, a session's deletion) is never held: under a scoring pause, an unknown
// pause state, a block or an unknown block it is scored at once through quiet (score only, nothing announced) and
// nothing is deferred. A session's edit or completion waits out a pause; for a blocked account a session change
// is its deletion and passes, any other event is still deferred.
func TestScoringDeletionEventsPassTheHolds(t *testing.T) {
	u := uuid.New()
	day := []string{"2026-12-24"}
	disconnect := model.IngestedEvent{UserID: u, Days: day, Reason: model.ReasonDisconnect}
	deleted := model.IngestedEvent{UserID: u, Days: day, Reason: reasonSessionDeleted}
	edited := model.IngestedEvent{UserID: u, Days: day, Reason: reasonSession}
	session := uuid.New()
	completed := model.IngestedEvent{UserID: u, Days: day, Reason: events.ReasonSessionCompleted, SessionID: &session}
	for name, tc := range map[string]struct {
		st       *fakeDefer
		passed   []model.IngestedEvent // scored at once through quiet
		deferred []model.IngestedEvent // kept
	}{
		// A pause is passed only by what erases data; an edit and a completion wait.
		"paused":        {&fakeDefer{paused: []string{model.ScopeScoring}}, []model.IngestedEvent{disconnect, deleted}, []model.IngestedEvent{edited, completed}},
		"all paused":    {&fakeDefer{paused: []string{model.ScopeAll}}, []model.IngestedEvent{disconnect, deleted}, []model.IngestedEvent{edited, completed}},
		"pause unknown": {&fakeDefer{pauseErr: errors.New("db down")}, []model.IngestedEvent{disconnect, deleted}, nil},
		// A blocked account's session change is its deletion (an older api's reason included).
		"blocked":       {&fakeDefer{blocked: map[uuid.UUID]bool{u: true}}, []model.IngestedEvent{disconnect, deleted, edited}, []model.IngestedEvent{completed}},
		"block unknown": {&fakeDefer{blockErr: errors.New("db down")}, []model.IngestedEvent{disconnect, deleted, edited}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			h, q := &countingHandle{}, &countingHandle{}
			gated := deferring(quietLog, tc.st, h.handle, q.handle)
			for _, ev := range append(slices.Clone(tc.passed), tc.deferred...) {
				if err := gated(t.Context(), ev); err != nil {
					t.Fatalf("%s: %v", ev.Reason, err)
				}
			}
			if len(q.scored) != len(tc.passed) || len(h.scored) != 0 || len(tc.st.rows) != len(tc.deferred) {
				t.Fatalf("quiet %d, announced %d, deferred %d (want %d, 0, %d)", len(q.scored), len(h.scored), len(tc.st.rows),
					len(tc.passed), len(tc.deferred))
			}
		})
	}
	st, h, q := &fakeDefer{blocked: map[uuid.UUID]bool{u: true}}, &countingHandle{}, &countingHandle{}
	if err := deferring(quietLog, st, h.handle, q.handle)(t.Context(), syncEvent(u, "2026-12-24")); err != nil {
		t.Fatal(err)
	}
	if len(q.scored)+len(h.scored) != 0 || len(st.rows) != 1 {
		t.Fatalf("a blocked account's sync: quiet %d, announced %d, deferred %d", len(q.scored), len(h.scored), len(st.rows))
	}
	// Open: a deletion's event takes the push's whole handler as before.
	st, h, q = &fakeDefer{}, &countingHandle{}, &countingHandle{}
	if err := deferring(quietLog, st, h.handle, q.handle)(t.Context(), disconnect); err != nil || len(h.scored) != 1 || len(q.scored) != 0 {
		t.Fatalf("open: %v, handled %d, quiet %d", err, len(h.scored), len(q.scored))
	}
}

// scoreOnly drops a deleted account's event (Permanent) and passes every other answer through.
func TestScoreOnly(t *testing.T) {
	gone := scoreOnly(func(context.Context, model.IngestedEvent) error { return store.ErrNotFound })
	if err := gone(t.Context(), syncEvent(uuid.New(), "2026-12-24")); !events.IsPermanent(err) {
		t.Fatalf("a deleted account: %v", err)
	}
	fails := errors.New("transient")
	if err := scoreOnly(func(context.Context, model.IngestedEvent) error { return fails })(t.Context(), syncEvent(uuid.New())); !errors.Is(err, fails) {
		t.Fatalf("a failure: %v", err)
	}
}
