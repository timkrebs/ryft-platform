package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The owner's re-delivery of older nights (cmd/garmin-backfill) changes nothing on arrival: the copies come by the
// normal push into the inbox, and D468's ranking decides. On a real database (skips without RYFT_TEST_POSTGRES_URL):
// a hash-equal copy is a duplicate, a provisional copy never replaces a stored final night, an older copy never
// replaces a newer one, two copies of one night are never summed, and the days of an applied copy are queued for
// rescore.

// offer stores one item as the receiver does and returns the inbox's outcome, and the event when it wrote one.
func (g *garminDB) offer(t *testing.T, kind string, payload []byte) (store.HookOutcome, *model.InboxReceivedEvent) {
	t.Helper()
	key := map[string]string{connect.KindSleep: "sleeps", connect.KindHRV: "hrv"}[kind]
	items, err := garmin.SplitPush(kind, []byte(`{"`+key+`":[`+string(payload)+`]}`))
	if err != nil || len(items) != 1 {
		t.Fatalf("split: %v", err)
	}
	ps, _ := g.rg.hook.reg.Get("garmin")
	it := items[0]
	var ev *model.InboxReceivedEvent
	outs, err := g.st.StoreInbox(t.Context(), "garmin", max(g.rg.hook.minPolicy, garminRoutes[kind].minPolicy), g.rg.hook.gate,
		[]store.HookItem{{Kind: kind, RecordID: it.RecordID, ProviderUserID: it.ProviderUserID, Version: it.Version, Payload: it.Payload, Covers: ps.Covers}},
		func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = &e; return nil })
	if err != nil || len(outs) != 1 {
		t.Fatalf("store: %v %v", outs, err)
	}
	return outs[0], ev
}

// rescored is every day the ingested events so far queued for rescore.
func (g *garminDB) rescored(t *testing.T) []string {
	t.Helper()
	var days []string
	for _, m := range g.rg.events {
		if m.Key != events.KeyIngested {
			continue
		}
		var ev model.IngestedEvent
		if err := json.Unmarshal(m.Body, &ev); err != nil {
			t.Fatal(err)
		}
		days = append(days, ev.Days...)
	}
	return days
}

// changed puts a change time into a fixture, before the given field.
func changed(raw []byte, before string, at int64) []byte {
	return []byte(strings.Replace(string(raw), `"`+before+`"`, `"changeTimeInSeconds":`+strconv.FormatInt(at, 10)+`, "`+before+`"`, 1))
}

func TestGarminRedeliveredSleepThroughTheInboxOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	const night = "2023-11-15"
	finalAt := func(at int64) []byte { return changed(shape(t, "sleep"), "validation", at) }
	stored := finalAt(1700100000)

	out, ev := g.offer(t, connect.KindSleep, stored)
	if out != store.HookStored || ev == nil {
		t.Fatalf("first copy: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, nightRows) != 5 || g.ingested() != 1 || !slices.Contains(g.rescored(t), night) {
		t.Fatalf("first copy: night %d events %d days %v", g.count(t, nightRows), g.ingested(), g.rescored(t))
	}

	// The same bytes again (the provider re-sends what it sent): duplicate, no revision, no event.
	if out, ev := g.offer(t, connect.KindSleep, stored); out != store.HookDuplicate || ev != nil {
		t.Fatalf("hash-equal copy: %s", out)
	}
	// A provisional copy of the stored final night under the same summary id: stale in the inbox, whatever its change time.
	provisional := strings.Replace(string(changed(shape(t, "sleep"), "validation", 1700200000)), "ENHANCED_FINAL", "ENHANCED_TENTATIVE", 1)
	if out, ev := g.offer(t, connect.KindSleep, []byte(provisional)); out != store.HookStale || ev != nil {
		t.Fatalf("provisional copy: %s", out)
	}
	// An older final copy (an earlier change time): stale.
	if out, ev := g.offer(t, connect.KindSleep, finalAt(1700050000)); out != store.HookStale || ev != nil {
		t.Fatalf("older copy: %s", out)
	}
	// A provisional copy under another summary id: stored, then dropped stale by the store's rank; nothing written.
	other := strings.NewReplacer(`"summary-2"`, `"summary-9"`, "ENHANCED_FINAL", "ENHANCED_TENTATIVE").Replace(string(stored))
	out, ev = g.offer(t, connect.KindSleep, []byte(other))
	if out != store.HookStored || ev == nil {
		t.Fatalf("provisional under another id: %s", out)
	}
	g.consume(t, *ev)
	if g.ingested() != 1 || g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_state='final'`) != 5 ||
		g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='dropped' AND error='stale'`) != 1 {
		t.Fatal("a provisional copy replaced the stored final night")
	}
	if g.count(t, nightRows) != 5 || g.ingested() != 1 {
		t.Fatal("the refused copies changed the night or queued a rescore")
	}

	// A newer final copy under the same id (a different body: the change time): updated, applied in place of the
	// stored night, never added to it, and the night's day queued again.
	out, ev = g.offer(t, connect.KindSleep, finalAt(1700300000))
	if out != store.HookUpdated || ev == nil {
		t.Fatalf("newer copy: %s", out)
	}
	g.consume(t, *ev)
	// A final copy of the same night under another summary id (the row purged, or the provider's own new id): the later
	// arrival replaces the overlapping records.
	renamed := strings.Replace(string(finalAt(1700400000)), `"summary-2"`, `"summary-7"`, 1)
	out, ev = g.offer(t, connect.KindSleep, []byte(renamed))
	if out != store.HookStored || ev == nil {
		t.Fatalf("copy under another id: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, nightRows) != 5 || g.count(t, `SELECT count(DISTINCT record_id) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`) != 1 ||
		g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id LIKE '%summary-7'`) != 5 {
		t.Fatalf("two copies of one night summed or kept side by side: %d rows", g.count(t, nightRows))
	}
	if g.ingested() != 3 {
		t.Fatalf("events %d, want one per applied copy", g.ingested())
	}
	if n := countOf(g.rescored(t), night); n != 3 {
		t.Fatalf("the night's day queued %d times for rescore, want once per applied copy: %v", n, g.rescored(t))
	}
}

// The inbox row of a stored night purged (as PurgeInbox does once it is past its keep): the same final bytes again
// are stored (nothing in the inbox to be a duplicate of) and replace the night in place, one record, never summed,
// the day queued again. Pinned as the code ranks it: with the newer copy's inbox row gone, nothing outranks an older
// final copy either, so it replaces the newer night (docs/OPERATIONS.md → Garmin → re-deliver older nights).
func TestGarminRedeliveredSleepAfterTheInboxPurgeOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	const night = "2023-11-15"
	purge := func() {
		t.Helper()
		if _, err := g.pool.Exec(t.Context(), `DELETE FROM provider_inbox WHERE user_id=$1 AND provider='garmin' AND kind='sleep'`, g.user); err != nil {
			t.Fatal(err)
		}
	}
	const records = `SELECT count(DISTINCT record_id) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`
	endsAt := func(sec int) int {
		return g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND end_at = to_timestamp(`+strconv.Itoa(sec)+`)`)
	}
	// The newer final copy: one segment ends earlier, so the two copies are told apart in the rows.
	newer := changed([]byte(strings.Replace(string(shape(t, "sleep")), `"endTimeInSeconds":1700018000`, `"endTimeInSeconds":1700017000`, 1)),
		"validation", 1700300000)
	out, ev := g.offer(t, connect.KindSleep, newer)
	if out != store.HookStored || ev == nil {
		t.Fatalf("first copy: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, nightRows) != 5 || endsAt(1700017000) != 1 || g.ingested() != 1 {
		t.Fatalf("first copy: night %d", g.count(t, nightRows))
	}

	purge()
	out, ev = g.offer(t, connect.KindSleep, newer)
	if out != store.HookStored || ev == nil {
		t.Fatalf("same bytes after the purge: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, nightRows) != 5 || g.count(t, records) != 1 || endsAt(1700017000) != 1 || g.ingested() != 2 || countOf(g.rescored(t), night) != 2 {
		t.Fatalf("same bytes after the purge: night %d, records %d, events %d, days %v", g.count(t, nightRows), g.count(t, records), g.ingested(), g.rescored(t))
	}

	purge()
	older := changed(shape(t, "sleep"), "validation", 1700050000)
	out, ev = g.offer(t, connect.KindSleep, older)
	if out != store.HookStored || ev == nil {
		t.Fatalf("older final after the purge: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, nightRows) != 5 || g.count(t, records) != 1 || endsAt(1700017000) != 0 || endsAt(1700018000) != 1 ||
		g.ingested() != 3 || countOf(g.rescored(t), night) != 3 {
		t.Fatalf("older final after the purge: night %d, records %d, events %d", g.count(t, nightRows), g.count(t, records), g.ingested())
	}
}

// Consent withdrawn, or the type no longer shared, after the provider accepted a re-delivery: the copies that then
// arrive are refused at the inbox, nothing stored, applied or queued.
func TestGarminRedeliveryAfterConsentOrPermissionGoneOnPostgres(t *testing.T) {
	for _, tc := range []struct {
		name string
		gone func(*testing.T, *garminDB)
		want store.HookOutcome
	}{
		{"consent withdrawn", func(t *testing.T, g *garminDB) {
			if err := g.st.RevokeConsent(t.Context(), g.user); err != nil {
				t.Fatal(err)
			}
		}, store.HookNoConsent},
		{"permission removed", func(t *testing.T, g *garminDB) {
			if _, err := g.pool.Exec(t.Context(), `UPDATE connections SET permissions='{}' WHERE user_id=$1`, g.user); err != nil {
				t.Fatal(err)
			}
		}, store.HookNotShared},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGarminDB(t)
			g.rg.hook.apply = true
			tc.gone(t, g)
			for _, kind := range []string{connect.KindSleep, connect.KindHRV} {
				if out, ev := g.offer(t, kind, shape(t, kind)); out != tc.want || ev != nil {
					t.Fatalf("%s: %s", kind, out)
				}
			}
			if g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1`) != 0 || g.count(t, nightRows)+g.count(t, hrvRows) != 0 ||
				g.ingested() != 0 {
				t.Fatal("a copy arriving without consent or permission was kept or applied")
			}
		})
	}
}

func countOf(days []string, day string) int {
	n := 0
	for _, d := range days {
		if d == day {
			n++
		}
	}
	return n
}

func TestGarminRedeliveredHRVThroughTheInboxOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	at := func(changeTime int64, avg string) []byte {
		raw := strings.Replace(string(shape(t, "hrv")), `"lastNightAvg":33.5`, `"lastNightAvg":`+avg, 1)
		return changed([]byte(raw), "lastNightAvg", changeTime)
	}
	stored := at(1700100000, "33.5")
	out, ev := g.offer(t, connect.KindHRV, stored)
	if out != store.HookStored || ev == nil {
		t.Fatalf("first copy: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, hrvRows) != 3 || g.ingested() != 1 || !slices.Contains(g.rescored(t), "2023-11-15") {
		t.Fatalf("first copy: hrv %d events %d days %v", g.count(t, hrvRows), g.ingested(), g.rescored(t))
	}
	if out, ev := g.offer(t, connect.KindHRV, stored); out != store.HookDuplicate || ev != nil {
		t.Fatalf("hash-equal copy: %s", out)
	}
	// An older copy (earlier change time, another value): stale, the stored value stays.
	if out, ev := g.offer(t, connect.KindHRV, at(1700050000, "21.5")); out != store.HookStale || ev != nil {
		t.Fatalf("older copy: %s", out)
	}
	// A newer copy: replaces the stored record, one average and its points, never a sum.
	out, ev = g.offer(t, connect.KindHRV, at(1700200000, "44.5"))
	if out != store.HookUpdated || ev == nil {
		t.Fatalf("newer copy: %s", out)
	}
	g.consume(t, *ev)
	if g.count(t, hrvRows) != 3 || g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND value=44.5 AND end_at > start_at`) != 1 ||
		g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND value IN (33.5, 21.5)`) != 0 || g.ingested() != 2 {
		t.Fatalf("hrv %d events %d", g.count(t, hrvRows), g.ingested())
	}
	// Per applied copy, the samples' start day (the evening of 2023-11-14) and the next day: an overnight HRV sample
	// spills into the morning it scores (model.SampleSpillsToNextDay, store's direct apply, as on main). Nothing else.
	if days := g.rescored(t); countOf(days, "2023-11-14") != 2 || countOf(days, "2023-11-15") != 2 || len(days) != 4 {
		t.Fatalf("queued days %v, want 2023-11-14 and 2023-11-15 once per applied copy", days)
	}
}
