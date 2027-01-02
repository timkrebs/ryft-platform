package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// D468 step 3 on a real database (skips without RYFT_TEST_POSTGRES_URL): the switch, the held drain, the rank and
// the redelivery, through the store's own locks.

type garminDB struct {
	rg   *hookRig
	st   *store.Store
	pool *pgxpool.Pool
	user uuid.UUID
}

func newGarminDB(t *testing.T) *garminDB {
	t.Helper()
	pool := testPool(t)
	ctx := t.Context()
	g := &garminDB{rg: applyRig(t, false), st: store.New(pool), pool: pool, user: uuid.New()}
	g.rg.hook.st = g.st
	if _, err := g.st.EnsureUser(ctx, store.Identity{ID: g.user, Email: "u@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := g.st.GrantConsent(ctx, g.user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id,provider,provider_user_id,status,permissions,policy_version)
		VALUES ($1,'garmin','user-1','connected','{HEALTH_EXPORT,ACTIVITY_EXPORT}','2026-12-08')`, g.user); err != nil {
		t.Fatal(err)
	}
	return g
}

// deliver stores one Garmin item as the receiver does and returns its event.
func (g *garminDB) deliver(t *testing.T, kind string, payload []byte) model.InboxReceivedEvent {
	t.Helper()
	key := map[string]string{connect.KindSleep: "sleeps", connect.KindHRV: "hrv"}[kind]
	items, err := garmin.SplitPush(kind, []byte(`{"`+key+`":[`+string(payload)+`]}`))
	if err != nil || len(items) != 1 {
		t.Fatalf("split: %v", err)
	}
	ps, _ := g.rg.hook.reg.Get("garmin")
	it := items[0]
	var ev model.InboxReceivedEvent
	outs, err := g.st.StoreInbox(t.Context(), "garmin", max(g.rg.hook.minPolicy, garminRoutes[kind].minPolicy), g.rg.hook.gate,
		[]store.HookItem{{Kind: kind, RecordID: it.RecordID, ProviderUserID: it.ProviderUserID, Version: it.Version, Payload: it.Payload, Covers: ps.Covers}},
		func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
	if err != nil || len(outs) != 1 || (outs[0] != store.HookStored && outs[0] != store.HookUpdated) {
		t.Fatalf("store: %v %v", outs, err)
	}
	return ev
}

func (g *garminDB) consume(t *testing.T, ev model.InboxReceivedEvent) {
	t.Helper()
	for range 2 {
		if err := g.rg.hook.consume(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
}

func (g *garminDB) tick(t *testing.T) {
	t.Helper()
	if err := g.rg.hook.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (g *garminDB) count(t *testing.T, q string) int {
	t.Helper()
	var n int
	if err := g.pool.QueryRow(context.Background(), q, g.user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (g *garminDB) ingested() int {
	n := 0
	for _, e := range g.rg.events {
		if e.Key == events.KeyIngested {
			n++
		}
	}
	return n
}

const (
	nightRows = `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor='garmin'`
	hrvRows   = `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct' AND vendor='garmin' AND type='hrv_rmssd'`
	heldRows  = `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='held' AND payload IS NOT NULL`
	pending   = `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='pending'`
)

// F1, F2, F3 and D: off holds and drains nothing; on drains each held row once (one night, one HRV record, one
// event per row, nothing pending ever), a redelivered event does nothing, a provisional copy of the night under
// another summary id is stale, a later HRV copy replaces the earlier; off again leaves what was applied.
func TestGarminSwitchDrainAndRankOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	sleep, hrv := g.deliver(t, connect.KindSleep, shape(t, "sleep")), g.deliver(t, connect.KindHRV, shape(t, "hrv"))
	g.consume(t, sleep)
	g.consume(t, hrv)
	g.tick(t)
	if g.count(t, heldRows) != 2 || g.count(t, nightRows)+g.count(t, hrvRows) != 0 || g.ingested() != 0 {
		t.Fatal("off: not held, or applied")
	}
	g.rg.hook.apply = true
	for range 2 {
		g.tick(t)
		if g.count(t, pending) != 0 {
			t.Fatal("a held row went back to pending")
		}
	}
	if g.count(t, heldRows) != 0 || g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='processed' AND payload IS NULL`) != 2 {
		t.Fatal("held rows not processed")
	}
	if g.count(t, nightRows) != 5 || g.count(t, hrvRows) != 3 || g.ingested() != 2 {
		t.Fatalf("night %d hrv %d events %d", g.count(t, nightRows), g.count(t, hrvRows), g.ingested())
	}
	// The original events again: nothing.
	g.consume(t, sleep)
	g.consume(t, hrv)
	if g.ingested() != 2 || g.count(t, nightRows) != 5 {
		t.Fatal("a redelivered event applied again")
	}
	// A provisional copy of the same night under another summary id: stale, nothing written, no event.
	tentative := strings.NewReplacer(`"summary-2"`, `"summary-9"`, "ENHANCED_FINAL", "ENHANCED_TENTATIVE").Replace(string(shape(t, "sleep")))
	g.consume(t, g.deliver(t, connect.KindSleep, []byte(tentative)))
	if g.ingested() != 2 || g.count(t, nightRows) != 5 || g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='dropped' AND error='stale'`) != 1 ||
		g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_state='final'`) != 5 {
		t.Fatal("a provisional copy replaced the final night")
	}
	// A later HRV copy under another summary id replaces the earlier: one average and the later points.
	later := strings.NewReplacer(`"summary-1"`, `"summary-8"`, `"lastNightAvg":33.5`, `"lastNightAvg":44.5`).Replace(string(shape(t, "hrv")))
	g.consume(t, g.deliver(t, connect.KindHRV, []byte(later)))
	if g.ingested() != 3 || g.count(t, hrvRows) != 3 || g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND value=44.5 AND end_at > start_at`) != 1 {
		t.Fatalf("hrv %d events %d", g.count(t, hrvRows), g.ingested())
	}
	// Off again: new deliveries are held, the drain stops, what was applied stays.
	g.rg.hook.apply = false
	again := strings.NewReplacer(`"summary-2"`, `"summary-7"`).Replace(string(shape(t, "sleep")))
	g.consume(t, g.deliver(t, connect.KindSleep, []byte(again)))
	g.tick(t)
	if g.count(t, heldRows) != 1 || g.count(t, nightRows) != 5 || g.count(t, hrvRows) != 3 || g.ingested() != 3 {
		t.Fatal("off again changed applied data or drained")
	}
}

// Review 2: a copy held while off and drained after a newer copy was applied by the consumer is stale; the newer
// stays (sleep: two finals; hrv: the newer average).
func TestGarminOlderHeldCopyDrainedLateIsStaleOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.consume(t, g.deliver(t, connect.KindSleep, shape(t, "sleep")))
	g.consume(t, g.deliver(t, connect.KindHRV, shape(t, "hrv")))
	if g.count(t, heldRows) != 2 {
		t.Fatal("not held")
	}
	g.rg.hook.apply = true
	newerNight := strings.NewReplacer(`"summary-2"`, `"summary-6"`).Replace(string(shape(t, "sleep")))
	newerHRV := strings.NewReplacer(`"summary-1"`, `"summary-5"`, `"lastNightAvg":33.5`, `"lastNightAvg":44.5`).Replace(string(shape(t, "hrv")))
	g.consume(t, g.deliver(t, connect.KindSleep, []byte(newerNight)))
	g.consume(t, g.deliver(t, connect.KindHRV, []byte(newerHRV)))
	g.tick(t) // drains the two older held copies
	if g.count(t, heldRows) != 0 || g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='dropped' AND error='stale'`) != 2 {
		t.Fatal("the older copies are not dropped stale")
	}
	if g.count(t, nightRows) != 5 || g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id LIKE '%summary-6'`) != 5 ||
		g.count(t, hrvRows) != 3 || g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND value=44.5 AND end_at > start_at`) != 1 || g.ingested() != 2 {
		t.Fatalf("night %d hrv %d events %d", g.count(t, nightRows), g.count(t, hrvRows), g.ingested())
	}
}

// The owner's replay (cmd/garmin-replay): two rows an older adapter failed with parse move back to pending, the
// tick's RepublishInbox sends their events, and with the switch on the consumer applies them once: one night, one
// HRV record, one ingested event for the batch. Redelivered events and a second replay change nothing.
func TestGarminReplayRepublishesAndAppliesOnceOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.deliver(t, connect.KindSleep, shape(t, "sleep"))
	g.deliver(t, connect.KindHRV, shape(t, "hrv"))
	// As production has them: received two days ago, failed by the consumer with parse.
	if _, err := g.pool.Exec(t.Context(), `UPDATE provider_inbox SET received_at=now()-interval '2 days', state='failed', error='parse',
		processed_at=now()-interval '2 days', attempts=1 WHERE user_id=$1`, g.user); err != nil {
		t.Fatal(err)
	}
	if st, moved, err := g.st.GarminReplayApply(t.Context(), g.user); err != nil || !moved || !st.Ready() {
		t.Fatalf("replay: %v %v %v", st.Counts, moved, err)
	}
	g.rg.hook.apply = true
	g.rg.events = nil
	g.tick(t)
	var evs []model.InboxReceivedEvent
	for _, m := range g.rg.events {
		if m.Key != events.KeyInboxReceived {
			continue
		}
		var ev model.InboxReceivedEvent
		if err := json.Unmarshal(m.Body, &ev); err != nil {
			t.Fatal(err)
		}
		evs = append(evs, ev)
	}
	if len(evs) != 2 || evs[0].Revision != 2 || evs[1].Revision != 2 {
		t.Fatalf("republished %d events, want 2 at revision 2", len(evs))
	}
	for range 2 {
		for _, ev := range evs {
			g.consume(t, ev)
		}
	}
	// The first event's consume applies both rows in one transaction (alsoPending: the other pending Garmin row of the
	// account, another kind), so one ingested event (P2-3). One night: its 5 stage segments under one record; one HRV
	// record: one average over the night (33.5) and its 2 points.
	applied := func() bool {
		return g.count(t, `SELECT count(DISTINCT record_id) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`) == 1 && g.count(t, nightRows) == 5 &&
			g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct' AND type='hrv_rmssd' AND end_at > start_at AND value=33.5`) == 1 &&
			g.count(t, `SELECT count(DISTINCT record_id) FROM samples WHERE user_id=$1 AND origin='direct'`) == 1 && g.count(t, hrvRows) == 3 &&
			g.ingested() == 1 && g.count(t, pending) == 0
	}
	if !applied() || g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='processed' AND payload IS NULL`) != 2 {
		t.Fatalf("night %d hrv %d events %d", g.count(t, nightRows), g.count(t, hrvRows), g.ingested())
	}
	if _, moved, err := g.st.GarminReplayApply(t.Context(), g.user); err != nil || moved {
		t.Fatalf("a second replay moved rows: %v", err)
	}
	g.tick(t)
	if !applied() {
		t.Fatal("a second replay changed something")
	}
}

// G: a held row whose consent was withdrawn or whose link was revoked since is dropped by the lock at drain time,
// never applied. (A withdrawal through the api deletes held rows outright; this is the lock's own check.)
func TestGarminDrainDropsWithoutConsentOrLinkOnPostgres(t *testing.T) {
	for _, tc := range []struct{ change, code string }{
		{`UPDATE consents SET revoked_at=now() WHERE user_id=$1`, "no_consent"},
		{`UPDATE connections SET status='revoked', status_reason='provider_revoked', provider_user_id=NULL, permissions='{}' WHERE user_id=$1`, "no_connection"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			g := newGarminDB(t)
			g.consume(t, g.deliver(t, connect.KindSleep, shape(t, "sleep")))
			if g.count(t, heldRows) != 1 {
				t.Fatal("not held")
			}
			if _, err := g.pool.Exec(t.Context(), tc.change, g.user); err != nil {
				t.Fatal(err)
			}
			g.rg.hook.apply = true
			g.tick(t)
			if g.count(t, nightRows) != 0 || g.ingested() != 0 ||
				g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='dropped' AND error='`+tc.code+`' AND payload IS NULL`) != 1 {
				t.Fatal("applied, or not dropped with its code")
			}
		})
	}
}

// B (D471, D472) through the consumer: on, the series are stored; a duplicate delivery of the night adds no point
// (D100); off, a redelivery and a correction under another summary id keep the stored points and read nothing new;
// on again, a correction that omits the series removes the old points.
func TestOvernightSeriesFollowTheSwitchOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	switches := func(on bool) {
		t.Helper()
		reg, err := pushRegistry(config.Connect{Providers: []string{"garmin"}, GarminApply: true, GarminSleepRespiration: on, GarminSleepOxygen: on})
		if err != nil {
			t.Fatal(err)
		}
		g.rg.hook.reg = reg
	}
	night := func(summary, resp, spo2 string) []byte {
		return []byte(strings.NewReplacer(`"summary-2"`, `"`+summary+`"`, `"timeOffsetSleepRespiration":{}`, `"timeOffsetSleepRespiration":`+resp,
			`"timeOffsetSleepSpo2":{}`, `"timeOffsetSleepSpo2":`+spo2).Replace(string(shape(t, "sleep"))))
	}
	const (
		series   = `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct' AND type IN ('respiratory_rate','spo2')`
		original = `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct' AND value IN (12,18,97)`
	)
	check := func(step string, points, originals, segments int) {
		t.Helper()
		if g.count(t, series) != points || g.count(t, original) != originals || g.count(t, nightRows) != segments || g.count(t, pending) != 0 {
			t.Fatalf("%s: %d points, %d original, %d segments", step, g.count(t, series), g.count(t, original), g.count(t, nightRows))
		}
	}
	switches(true)
	g.consume(t, g.deliver(t, connect.KindSleep, night("summary-2", `{"0":12,"60":18}`, `{"120":97}`)))
	check("on", 3, 3, 5)
	// The same night again (an identical payload is the hook's duplicate; this one differs in a duration sum only),
	// each event consumed twice.
	again := strings.Replace(string(night("summary-2", `{"0":12,"60":18}`, `{"120":97}`)), `"awakeDurationInSeconds":600`, `"awakeDurationInSeconds":601`, 1)
	g.consume(t, g.deliver(t, connect.KindSleep, []byte(again)))
	check("duplicate delivery", 3, 3, 5)

	switches(false)
	g.consume(t, g.deliver(t, connect.KindSleep, night("summary-2", `{"0":13,"60":19}`, `{"120":95}`)))
	check("off, redelivered", 3, 3, 5)
	g.consume(t, g.deliver(t, connect.KindSleep, night("summary-9", `{"0":13,"60":19}`, `{"120":95}`)))
	check("off, corrected under another id", 3, 3, 5)
	if g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id LIKE '%summary-9'`) != 5 {
		t.Fatal("the correction did not replace the night")
	}

	switches(true)
	g.consume(t, g.deliver(t, connect.KindSleep, night("summary-9", `{}`, `{}`)))
	check("on, corrected without the series", 0, 0, 5)
	if g.ingested() != 5 {
		t.Fatalf("%d ingested events, want one per applied delivery", g.ingested())
	}
}

func TestSleepSignalsReachScoresOnce(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	reg, err := pushRegistry(config.Connect{Providers: []string{"garmin"}, GarminApply: true, GarminSleepRespiration: true, GarminSleepOxygen: true})
	if err != nil {
		t.Fatal(err)
	}
	g.rg.hook.reg = reg
	raw := strings.NewReplacer(`"timeOffsetSleepRespiration":{}`, `"timeOffsetSleepRespiration":{"0":12,"60":18}`, `"timeOffsetSleepSpo2":{}`, `"timeOffsetSleepSpo2":{"120":97}`).Replace(string(shape(t, "sleep")))
	ev := g.deliver(t, connect.KindSleep, []byte(raw))
	g.consume(t, ev)
	g.consume(t, ev)
	if g.ingested() != 1 || g.count(t, nightRows) != 5 || g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct'`) != 3 {
		t.Fatal("delivery did not apply exactly once")
	}
	const day = "2023-11-15"
	e := scoring.NewEngine(g.st, g.rg.hook.log)
	if err := e.ComputeDay(t.Context(), g.user, day); err != nil {
		t.Fatal(err)
	}
	days, err := g.st.DailyScores(t.Context(), g.user, day, day)
	if err != nil || len(days) != 1 || days[0].RespRate == nil || *days[0].RespRate != 15 || days[0].SpO2 == nil || *days[0].SpO2 != 97 {
		t.Fatal("expected the two distinct overnight means", err)
	}
}
