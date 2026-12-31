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

// purgeInbox removes the account's inbox rows of a kind, as PurgeInbox does once they are past their keep.
func (g *garminDB) purgeInbox(t *testing.T, kind string) {
	t.Helper()
	if _, err := g.pool.Exec(t.Context(), `DELETE FROM provider_inbox WHERE user_id=$1 AND provider='garmin' AND kind=$2`, g.user, kind); err != nil {
		t.Fatal(err)
	}
}

// apply offers one copy, expects the inbox to store it, and consumes its event (twice, D100); it says whether the
// copy was applied (an event) or dropped stale by the store's rank (no event, the row dropped stale).
func (g *garminDB) apply(t *testing.T, kind string, payload []byte) (applied bool, ev model.InboxReceivedEvent) {
	t.Helper()
	out, e := g.offer(t, kind, payload)
	if out != store.HookStored || e == nil {
		t.Fatalf("not stored in the inbox: %s", out)
	}
	before := g.ingested()
	g.consume(t, *e)
	switch {
	case g.ingested() == before+1:
		return true, *e
	case g.ingested() == before && g.count(t, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='dropped' AND error='stale'`) > 0:
		return false, *e
	}
	t.Fatalf("events %d -> %d", before, g.ingested())
	return false, *e
}

// F3: the rank is what the applied rows carry (0132), not the inbox row, so a purge changes nothing of it. After the
// stored night's inbox row is purged: an older final copy is stale and the newer night stays; a provisional copy is
// stale (with and without the purge); the same bytes again replace the night in place (one record, never summed, the
// day queued again); a newer final copy replaces it. A repeat of an applied event changes nothing.
func TestGarminRedeliveredSleepAfterTheInboxPurgeOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	const night = "2023-11-15"
	const records = `SELECT count(DISTINCT record_id) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`
	endsAt := func(sec int) int {
		return g.count(t, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND end_at = to_timestamp(`+strconv.Itoa(sec)+`)`)
	}
	// A copy is told apart in the rows by where one segment ends.
	copyOf := func(validation string, at int64, end int, summary string) []byte {
		raw := strings.NewReplacer(`"endTimeInSeconds":1700018000`, `"endTimeInSeconds":`+strconv.Itoa(end),
			"ENHANCED_FINAL", validation, `"summary-2"`, `"`+summary+`"`).Replace(string(shape(t, "sleep")))
		return changed([]byte(raw), "validation", at)
	}
	stays := func(what string, end, events, days int) {
		t.Helper()
		if g.count(t, nightRows) != 5 || g.count(t, records) != 1 || endsAt(end) != 1 || g.ingested() != events || countOf(g.rescored(t), night) != days {
			t.Fatalf("%s: night %d, records %d, ends %d, events %d, days %v", what, g.count(t, nightRows), g.count(t, records), endsAt(end), g.ingested(), g.rescored(t))
		}
	}
	stored := copyOf("ENHANCED_FINAL", 1700300000, 1700017000, "summary-2")
	if ok, ev := g.apply(t, connect.KindSleep, stored); !ok {
		t.Fatal("first copy not applied")
	} else if err := g.rg.hook.consume(t.Context(), ev); err != nil {
		t.Fatal(err) // a third repeat of the event: still nothing
	}
	stays("first copy", 1700017000, 1, 1)

	g.purgeInbox(t, connect.KindSleep)
	if ok, _ := g.apply(t, connect.KindSleep, copyOf("ENHANCED_FINAL", 1700050000, 1700018000, "summary-2")); ok {
		t.Fatal("an older final copy replaced the newer night after the purge")
	}
	stays("older final after the purge", 1700017000, 1, 1)

	// A provisional copy under another id with the inbox row there (the inbox cannot rank it: another record).
	if ok, _ := g.apply(t, connect.KindSleep, copyOf("ENHANCED_TENTATIVE", 1700400000, 1700016000, "summary-9")); ok {
		t.Fatal("a provisional copy replaced the final night")
	}
	g.purgeInbox(t, connect.KindSleep)
	if ok, _ := g.apply(t, connect.KindSleep, copyOf("ENHANCED_TENTATIVE", 1700400000, 1700016000, "summary-2")); ok {
		t.Fatal("a provisional copy replaced the final night after the purge")
	}
	stays("provisional copies", 1700017000, 1, 1)

	g.purgeInbox(t, connect.KindSleep)
	if ok, _ := g.apply(t, connect.KindSleep, stored); !ok {
		t.Fatal("the same bytes after the purge were not applied")
	}
	stays("same bytes after the purge", 1700017000, 2, 2)

	g.purgeInbox(t, connect.KindSleep)
	if ok, _ := g.apply(t, connect.KindSleep, copyOf("ENHANCED_FINAL", 1700500000, 1700016000, "summary-2")); !ok {
		t.Fatal("a newer final copy after the purge was not applied")
	}
	stays("newer final after the purge", 1700016000, 3, 3)
}

// F3 for HRV (version = change time, 0 without one): after the purge an older copy and a copy without a change time
// are stale and the stored value stays; the same bytes replace it in place; a newer copy replaces it.
func TestGarminRedeliveredHRVAfterTheInboxPurgeOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	at := func(changeTime int64, avg string) []byte {
		raw := strings.Replace(string(shape(t, "hrv")), `"lastNightAvg":33.5`, `"lastNightAvg":`+avg, 1)
		if changeTime == 0 {
			return []byte(raw)
		}
		return changed([]byte(raw), "lastNightAvg", changeTime)
	}
	holds := func(what string, avg float64, events int) {
		t.Helper()
		if g.count(t, hrvRows) != 3 || g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1 AND end_at > start_at AND value=`+strconv.FormatFloat(avg, 'f', 1, 64)) != 1 ||
			g.count(t, `SELECT count(DISTINCT record_id) FROM samples WHERE user_id=$1 AND origin='direct'`) != 1 || g.ingested() != events {
			t.Fatalf("%s: hrv %d, events %d", what, g.count(t, hrvRows), g.ingested())
		}
	}
	stored := at(1700200000, "44.5")
	if ok, _ := g.apply(t, connect.KindHRV, stored); !ok {
		t.Fatal("first copy not applied")
	}
	holds("first copy", 44.5, 1)
	for _, c := range []struct {
		name string
		raw  []byte
	}{{"older copy", at(1700100000, "21.5")}, {"copy without a change time", at(0, "30.5")}} {
		g.purgeInbox(t, connect.KindHRV)
		if ok, _ := g.apply(t, connect.KindHRV, c.raw); ok {
			t.Fatalf("%s replaced the stored value after the purge", c.name)
		}
		holds(c.name, 44.5, 1)
	}
	g.purgeInbox(t, connect.KindHRV)
	if ok, _ := g.apply(t, connect.KindHRV, stored); !ok {
		t.Fatal("the same bytes after the purge were not applied")
	}
	holds("same bytes", 44.5, 2)
	g.purgeInbox(t, connect.KindHRV)
	ok, ev := g.apply(t, connect.KindHRV, at(1700300000, "50.5"))
	if !ok {
		t.Fatal("a newer copy after the purge was not applied")
	}
	if err := g.rg.hook.consume(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	holds("newer copy", 50.5, 3)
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
