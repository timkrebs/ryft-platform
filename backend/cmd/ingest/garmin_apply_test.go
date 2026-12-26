package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// D468 step 3: CONNECT_GARMIN_APPLY. On, the consumer applies Garmin sleep and hrv (ranked, ReplaceOverlap) and the
// tick drains the held rows; off, both hold as before; daily and activity are always held.

// applyRig is a rig serving Garmin's sleep and hrv routes, with the fixtures' night inside the window.
func applyRig(t *testing.T, on bool) *hookRig {
	t.Helper()
	// Garmin is named by its own list only (D455, D466): the policy and the grant are 2026-12-23.
	rg := newGarminHookRig(t)
	garminMux(t, rg, true, true)
	rg.hook.apply = on
	rg.st.user = garminConsented()
	rg.now = time.Unix(1700000000, 0).Add(12 * time.Hour)
	return rg
}

func shape(t *testing.T, kind string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../internal/connect/garmin/testdata/shapes/" + kind + "-1.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func garminRow(t *testing.T, id int64, user uuid.UUID, kind, state string) store.InboxItem {
	return store.InboxItem{ID: id, UserID: user, Revision: 1, Provider: "garmin", Kind: kind, RecordID: "r" + kind, State: state, Payload: shape(t, kind),
		ReceivedAt: time.Unix(1700050000+id, 0)}
}

func TestGarminApplyConfigReachesTheHook(t *testing.T) {
	for _, on := range []bool{false, true} {
		h := newConnectHook(&stubStore{}, nil, config.Beta{}, config.Connect{GarminApply: on}, nil, logx.NewWriter(&strings.Builder{}, "ingest", 0))
		if h.apply != on || h.garminApplies(connect.KindSleep) != on || h.garminApplies(connect.KindHRV) != on || h.garminApplies(connect.KindDaily) || h.garminApplies(connect.KindActivity) {
			t.Errorf("on=%v: apply %v", on, h.apply)
		}
	}
}

// One warning at start for a value that is neither on nor off; the value is not in the log.
func TestGarminApplyUnknownWarnsOnce(t *testing.T) {
	var b strings.Builder
	logConnect(logx.NewWriter(&b, "ingest", 0), config.Connect{GarminApplyUnknown: true})
	if strings.Count(b.String(), `"level":"WARN"`) != 1 || !strings.Contains(b.String(), "CONNECT_GARMIN_APPLY") || !strings.Contains(b.String(), `"garmin_apply":false`) {
		t.Fatal(b.String())
	}
	b.Reset()
	logConnect(logx.NewWriter(&b, "ingest", 0), config.Connect{GarminApply: true})
	if strings.Contains(b.String(), "WARN") || !strings.Contains(b.String(), `"garmin_apply":true`) {
		t.Fatal(b.String())
	}
}

// B: on, sleep and hrv take the ApplyDirect branch (event, Also of the account's pending sleep/hrv rows, the route's
// consent floor, ranked); daily and activity, and everything while off, are held as before.
func TestGarminConsumerAppliesSleepAndHRVWhenOn(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		on    bool
		apply bool
	}{
		{"sleep", true, true}, {"hrv", true, true}, {"daily", true, false}, {"activity", true, false},
		{"sleep", false, false}, {"hrv", false, false},
	} {
		t.Run(tc.kind+map[bool]string{true: "/on", false: "/off"}[tc.on], func(t *testing.T) {
			rg := applyRig(t, tc.on)
			useNamedDailyFloor(rg.hook)
			rg.hook.garmin.Types = map[string]bool{"sleeps": true, "hrv": true, "dailies": true, "activities": true, "deregistrations": true, "permissions": true}
			row := garminRow(t, 1, uuid.New(), tc.kind, "pending")
			other := garminRow(t, 2, row.UserID, connect.KindHRV, "pending")
			if tc.kind == connect.KindHRV {
				other = garminRow(t, 2, row.UserID, connect.KindSleep, "pending")
			}
			daily := garminRow(t, 3, row.UserID, connect.KindDaily, "pending") // never batched
			rg.st.pending = []store.InboxItem{daily, other}
			if err := rg.consume(row); err != nil {
				t.Fatal(err)
			}
			if !tc.apply {
				if len(rg.st.held) != 1 || len(rg.st.applied) != 0 || len(rg.events) != 0 {
					t.Fatalf("held %d applied %d events %d", len(rg.st.held), len(rg.st.applied), len(rg.events))
				}
				return
			}
			if len(rg.st.held) != 0 || len(rg.st.applied) != 1 || len(rg.events) != 1 || rg.events[0].Key != events.KeyIngested || rg.events[0].Reason != model.ReasonConnect || rg.flush != 1 {
				t.Fatalf("held %d applied %d events %+v", len(rg.st.held), len(rg.st.applied), rg.events)
			}
			r := rg.st.applied[0]
			if !r.ReplaceOverlap || r.MinPolicy != "2026-12-08" || r.Emit == nil || r.Covers == nil || len(r.Also) != 1 || r.Also[0].InboxID != 2 || !r.Also[0].ReplaceOverlap || r.Also[0].MinPolicy != r.MinPolicy {
				t.Fatalf("record %+v", r)
			}
			if tc.kind == connect.KindSleep && (len(r.Sleep) != 5 || r.NightState != model.RecordFinal) || tc.kind == connect.KindHRV && len(r.Samples) != 3 {
				t.Fatalf("parsed %d segments %d samples", len(r.Sleep), len(r.Samples))
			}
		})
	}
}

// A Garmin row whose route is off is not batched into another row's apply: it is left to its own delivery.
func TestGarminBatchLeavesARowWhoseRouteIsOff(t *testing.T) {
	rg := applyRig(t, true)
	rg.hook.garmin.Types = map[string]bool{"sleeps": true, "deregistrations": true, "permissions": true}
	row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
	rg.st.pending = []store.InboxItem{garminRow(t, 2, row.UserID, connect.KindHRV, "pending")}
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || len(rg.st.applied[0].Also) != 0 {
		t.Fatalf("applied %+v", rg.st.applied)
	}
}

// A copy of main's night is never batched with it (its own delivery ranks it after main); another night is.
func TestGarminBatchLeavesACopyOfTheNightToItsOwnDelivery(t *testing.T) {
	rg := applyRig(t, true)
	row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
	copyOf := garminRow(t, 2, row.UserID, connect.KindSleep, "pending")
	copyOf.Payload = []byte(strings.Replace(string(copyOf.Payload), `"summary-2"`, `"summary-5"`, 1))
	earlier := garminRow(t, 3, row.UserID, connect.KindSleep, "pending")
	earlier.Payload = []byte(`{"userId":"user-1","summaryId":"s-3","calendarDate":"2023-11-13","startTimeInSeconds":1699827200,"startTimeOffsetInSeconds":3600,"durationInSeconds":28800,"validation":"ENHANCED_FINAL"}`)
	rg.st.pending = []store.InboxItem{copyOf, earlier}
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || len(rg.st.applied[0].Also) != 1 || rg.st.applied[0].Also[0].InboxID != 3 {
		t.Fatalf("applied %+v", rg.st.applied)
	}
}

// Other providers are never ranked by overlap.
func TestOnlyGarminIsRankedByOverlap(t *testing.T) {
	rg := newRig(t)
	rg.hook.apply = true
	rg.st.user = consented()
	row := sleepRow(rg.now)
	two := sleepRow(rg.now)
	two.ID, two.RecordID, two.UserID = 8, "n-2", row.UserID
	rg.st.pending = []store.InboxItem{two}
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || rg.st.applied[0].ReplaceOverlap || len(rg.st.applied[0].Also) != 1 || rg.st.applied[0].Also[0].ReplaceOverlap {
		t.Fatalf("applied %+v", rg.st.applied)
	}
}

// F2: an applied row's event delivered again does nothing (the row is processed).
func TestGarminAppliedEventRedeliveredIsANoOp(t *testing.T) {
	rg := applyRig(t, true)
	row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	row.State, row.Payload = "processed", nil
	for range 2 {
		if err := rg.consume(row); err != nil {
			t.Fatal(err)
		}
	}
	if len(rg.st.applied) != 1 || len(rg.events) != 1 || rg.st.bumps != 1 || len(rg.st.finished) != 0 {
		t.Fatalf("applied %d events %d bumps %d", len(rg.st.applied), len(rg.events), rg.st.bumps)
	}
}

// E, F1, F3: off, the tick drains nothing and the consumer holds; on, the held rows drain once each (a second tick
// finds them processed: one event per row); a row that does not parse stays held, never pending or failed; off
// again stops the drain and touches nothing that was applied. While connections is paused nothing drains.
func TestGarminHeldDrainFollowsTheSwitch(t *testing.T) {
	rg := applyRig(t, false)
	user := uuid.New()
	bad := garminRow(t, 3, user, connect.KindSleep, "held")
	bad.Payload = []byte(`{"calendarDate":"secret-day-61.7"}`)
	rg.st.heldRows = []store.InboxItem{garminRow(t, 1, user, connect.KindSleep, "held"), bad, garminRow(t, 2, user, connect.KindHRV, "held")}
	tick := func() {
		t.Helper()
		if err := rg.hook.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// Off: nothing drains, and a new delivery is held.
	tick()
	if err := rg.consume(garminRow(t, 9, user, connect.KindSleep, "pending")); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.heldKinds) != 0 || len(rg.st.appliedHeld) != 0 || len(rg.st.held) != 1 || len(rg.events) != 0 {
		t.Fatalf("off: listed %v applied %d held %d", rg.st.heldKinds, len(rg.st.appliedHeld), len(rg.st.held))
	}
	// Paused: nothing drains either.
	rg.hook.apply = true
	rg.hook.pauses = connectPauses(model.ScopeConnections)
	tick()
	if len(rg.st.heldKinds) != 0 {
		t.Fatal("drained while paused")
	}
	rg.hook.pauses = nil
	// On: both good rows drain, the bad one stays held.
	tick()
	tick()
	if len(rg.st.appliedHeld) != 2 || len(rg.events) != 2 || !rg.st.processed[1] || !rg.st.processed[2] || rg.st.processed[3] {
		t.Fatalf("on: applied %d events %d processed %v", len(rg.st.appliedHeld), len(rg.events), rg.st.processed)
	}
	for _, r := range rg.st.appliedHeld {
		if !r.ReplaceOverlap || r.MinPolicy != "2026-12-08" || r.Emit == nil || r.Covers == nil || len(r.Also) != 0 {
			t.Fatalf("drained record %+v", r)
		}
	}
	if !slices.Equal(rg.st.heldKinds[0], []string{"hrv", "sleep"}) || len(rg.st.finished) != 0 || rg.st.bumps != 1 { // the off phase's delivery only
		t.Fatalf("kinds %v finished %v bumps %d", rg.st.heldKinds, rg.st.finished, rg.st.bumps)
	}
	keys := map[string]bool{}
	for _, e := range rg.events {
		keys[e.ID] = true
	}
	if !keys["inbox:1:1"] || !keys["inbox:2:1"] {
		t.Fatalf("dedup keys %v", keys)
	}
	// Off again: no drain; what was applied stays applied.
	rg.hook.apply = false
	listed := len(rg.st.heldKinds)
	tick()
	if len(rg.st.heldKinds) != listed || len(rg.st.appliedHeld) != 2 {
		t.Fatal("drained while off")
	}
	lines := logcheck.Lines{
		"connect inbox":     {"provider": logcheck.Enum("garmin"), "kind": logcheck.Enum("sleep", "hrv"), "outcome": logcheck.Enum("processed", "held"), "days": logcheck.Count},
		"connect held kept": {"provider": logcheck.Enum("garmin"), "kind": logcheck.Enum("sleep", "hrv"), "outcome": logcheck.Enum("parse", "stale")},
	}
	_, problems := logcheck.Check(rg.log.String(), logcheck.Standard("ingest"), lines,
		logcheck.Forbidden{Texts: []string{"secret-day", "user-1", "summary-", "rsleep", user.String(), "33.5"}})
	for _, p := range problems {
		t.Error(p)
	}
	if strings.Count(rg.log.String(), `"msg":"connect held kept"`) != 2 { // the two ticks while on
		t.Error("the parse failure is not logged once per drain that saw it")
	}
}

// Only kinds whose route is enabled are listed; with none the drain reads nothing.
func TestGarminHeldDrainListsEnabledRoutesOnly(t *testing.T) {
	rg := applyRig(t, true)
	rg.hook.garmin.Types = map[string]bool{"hrv": true, "deregistrations": true, "permissions": true}
	if err := rg.hook.drainHeld(context.Background()); err != nil {
		t.Fatal(err)
	}
	rg.hook.garmin.Types = map[string]bool{"deregistrations": true, "permissions": true}
	if err := rg.hook.drainHeld(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.heldKinds) != 1 || !slices.Equal(rg.st.heldKinds[0], []string{"hrv"}) {
		t.Fatalf("kinds %v", rg.st.heldKinds)
	}
}

// Review 3: a row the database refuses (SQLSTATE class 22 or 23) is logged by provider, kind and class, stays held,
// and the rows behind it still apply; any other error ends the drain.
func TestGarminHeldDrainSkipsARefusedRow(t *testing.T) {
	for _, tc := range []struct {
		code      string
		wantErr   bool
		wantClass string
	}{{"23505", false, "23"}, {"22003", false, "22"}, {"40001", true, ""}} {
		t.Run(tc.code, func(t *testing.T) {
			rg := applyRig(t, true)
			user := uuid.New()
			rg.st.heldRows = []store.InboxItem{garminRow(t, 1, user, connect.KindSleep, "held"), garminRow(t, 2, user, connect.KindHRV, "held")}
			rg.st.heldApplyErr = map[int64]error{1: fmt.Errorf("insert direct sleep: %w", &pgconn.PgError{Code: tc.code, Message: "secret-value-61.7"})}
			err := rg.hook.drainHeld(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err %v", err)
			}
			if tc.wantErr {
				if rg.st.processed[2] {
					t.Fatal("drained past a transient error")
				}
				return
			}
			if rg.st.processed[1] || !rg.st.processed[2] || len(rg.events) != 1 {
				t.Fatalf("processed %v events %d", rg.st.processed, len(rg.events))
			}
			out := rg.log.String()
			if !strings.Contains(out, `"msg":"connect held refused"`) || !strings.Contains(out, `"class":"`+tc.wantClass+`"`) ||
				!strings.Contains(out, `"kind":"sleep"`) || strings.Contains(out, "secret-value") || strings.Contains(out, user.String()) {
				t.Fatalf("log %s", out)
			}
		})
	}
}

// Review 3: a held row with nothing left inside the window (screen "stale") is dropped stale through the store,
// never applied, counted once.
func TestGarminHeldDrainDropsAStaleRow(t *testing.T) {
	rg := applyRig(t, true)
	rg.now = rg.now.AddDate(3, 0, 0) // the fixtures' night is long outside the window
	user := uuid.New()
	rg.st.heldRows = []store.InboxItem{garminRow(t, 1, user, connect.KindSleep, "held"), garminRow(t, 2, user, connect.KindHRV, "held")}
	for range 2 {
		if err := rg.hook.drainHeld(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(rg.st.droppedHeld, []int64{1, 2}) || len(rg.st.appliedHeld) != 0 || len(rg.events) != 0 {
		t.Fatalf("dropped %v applied %d", rg.st.droppedHeld, len(rg.st.appliedHeld))
	}
	if n := strings.Count(rg.log.String(), `"outcome":"stale"`); n != 2 {
		t.Fatalf("%d stale lines", n)
	}
}

// SRE R1: a busy apply lock (store.ErrHeldBusy, or a 55P03 anywhere) or the drain's deadline leaves the row held,
// logs the class only and ends the drain without failing the tick.
func TestGarminHeldDrainEndsQuietlyWhenBusy(t *testing.T) {
	for _, tc := range []struct {
		err   error
		class string
	}{
		{store.ErrHeldBusy, "lock_timeout"},
		{fmt.Errorf("lock: %w", &pgconn.PgError{Code: "55P03"}), "lock_timeout"},
		{fmt.Errorf("apply: %w", context.DeadlineExceeded), "deadline"},
	} {
		t.Run(tc.class, func(t *testing.T) {
			rg := applyRig(t, true)
			user := uuid.New()
			rg.st.heldRows = []store.InboxItem{garminRow(t, 1, user, connect.KindSleep, "held"), garminRow(t, 2, user, connect.KindHRV, "held")}
			rg.st.heldApplyErr = map[int64]error{1: tc.err}
			if err := rg.hook.tick(context.Background()); err != nil {
				t.Fatalf("the tick failed: %v", err)
			}
			if rg.st.processed[1] || rg.st.processed[2] || len(rg.events) != 0 {
				t.Fatalf("processed %v events %d", rg.st.processed, len(rg.events))
			}
			out := rg.log.String()
			if !strings.Contains(out, `"msg":"connect held busy"`) || !strings.Contains(out, `"class":"`+tc.class+`"`) || strings.Contains(out, user.String()) {
				t.Fatalf("log %s", out)
			}
		})
	}
}

func TestDrainStoppedClasses(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	for _, tc := range []struct {
		ctx  context.Context
		err  error
		want string
	}{
		{context.Background(), nil, ""},
		{context.Background(), errors.New("other"), ""},
		{context.Background(), &pgconn.PgError{Code: "40001"}, ""},
		{context.Background(), store.ErrHeldBusy, "lock_timeout"},
		{expired, errors.New("a statement cut short"), "deadline"},
	} {
		if got := drainStopped(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.err, got, tc.want)
		}
	}
}

// SRE R2: in the daily notice slot, while the switch is on and held sleep/hrv rows remain, one warning with the
// count only; never while off or outside the slot.
func TestGarminHeldRowsInTheDailyNotice(t *testing.T) {
	slot := time.Date(2023, 11, 15, 6, 5, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		on   bool
		now  time.Time
		want bool
	}{
		{"on, in the slot", true, slot, true},
		{"off", false, slot, false},
		{"outside the slot", true, slot.Add(time.Hour), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := applyRig(t, tc.on)
			rg.now = tc.now
			rg.st.ages = store.InboxAges{HeldRows: 3}
			if err := rg.hook.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			out := rg.log.String()
			got := strings.Contains(out, `"msg":"connect inbox held"`)
			if got != tc.want || (got && !strings.Contains(out, `"rows":3`)) {
				t.Fatalf("log %s", out)
			}
		})
	}
}

// Security 1: an account blocked between the list and the apply (the store's DirectBlocked) leaves the held row held:
// not counted as processed, no event, no drop; and a pending row's consume leaves it pending, no finish, no event.
func TestGarminBlockedAtWriteTimeLeavesTheRow(t *testing.T) {
	rg := applyRig(t, true)
	user := uuid.New()
	rg.st.heldRows = []store.InboxItem{garminRow(t, 1, user, connect.KindSleep, "held")}
	rg.st.heldOut = store.DirectBlocked
	if err := rg.hook.drainHeld(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.droppedHeld) != 0 || len(rg.events) != 0 || strings.Contains(rg.log.String(), `"msg":"connect inbox"`) {
		t.Fatalf("drain: dropped %v events %d log %s", rg.st.droppedHeld, len(rg.events), rg.log.String())
	}
	rg.st.applyOut = store.DirectBlocked
	if err := rg.consume(garminRow(t, 2, user, connect.KindSleep, "pending")); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || len(rg.st.finished) != 0 || len(rg.events) != 0 || strings.Contains(rg.log.String(), `"msg":"connect inbox"`) {
		t.Fatalf("consume: applied %d finished %v events %d", len(rg.st.applied), rg.st.finished, len(rg.events))
	}
}

// Security 2: a pause set while the drain runs stops it before the next page.
func TestGarminHeldDrainStopsWhenPausedBetweenPages(t *testing.T) {
	rg := applyRig(t, true)
	user := uuid.New()
	for i := range heldBatch + 1 {
		bad := garminRow(t, int64(i+1), user, connect.KindHRV, "held")
		bad.Payload = []byte(`[]`)
		rg.st.heldRows = append(rg.st.heldRows, bad)
	}
	reads := 0
	rg.hook.pauses = func(ctx context.Context) ([]model.AdminMaintenancePause, error) {
		reads++
		if reads == 1 {
			return nil, nil
		}
		return connectPauses(model.ScopeConnections)(ctx)
	}
	if err := rg.hook.drainHeld(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads != 2 || len(rg.st.heldKinds) != 1 {
		t.Fatalf("%d pause reads, %d pages", reads, len(rg.st.heldKinds))
	}
}

// Rows that stay held at the head do not stop the drain: it pages past them, at most heldBatch applies a tick.
func TestGarminHeldDrainPagesPastKeptRows(t *testing.T) {
	rg := applyRig(t, true)
	user := uuid.New()
	for i := range heldBatch {
		bad := garminRow(t, int64(i+1), user, connect.KindHRV, "held")
		bad.Payload = []byte(`[]`)
		rg.st.heldRows = append(rg.st.heldRows, bad)
	}
	for i := range heldBatch + 5 {
		rg.st.heldRows = append(rg.st.heldRows, garminRow(t, int64(100+i), user, connect.KindHRV, "held"))
	}
	if err := rg.hook.drainHeld(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.appliedHeld) != heldBatch || rg.st.appliedHeld[0].InboxID != 100 {
		t.Fatalf("applied %d", len(rg.st.appliedHeld))
	}
}
