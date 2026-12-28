package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
)

// D468 step 3. The rank of a night in two layers: the inbox (a Garmin sleep summary without changeTimeInSeconds is
// version 1 provisional or 2 final), and the store (DirectRecord.ReplaceOverlap: one night per real night, whole
// records, a provisional never over a final). The store tests use the fake provider's link: the store's rank is
// provider-blind, the consumer sets the flag for Garmin only (cmd/ingest). They need RYFT_TEST_POSTGRES_URL.

// garminSleepVersion is the version the Garmin hook gives a sleep summary with this validation and no change time.
func garminSleepVersion(t *testing.T, validation string) (int64, []byte) {
	t.Helper()
	body := fmt.Sprintf(`{"sleeps":[{"userId":"u","summaryId":"s","validation":%q}]}`, validation)
	items, err := garmin.SplitPush(connect.KindSleep, []byte(body))
	if err != nil || len(items) != 1 || !items[0].Unversioned {
		t.Fatalf("split: %v %v", items, err)
	}
	return items[0].Version, items[0].Payload
}

func TestInboxKeepsTheFinalNightAgainstALaterProvisionalCopy(t *testing.T) {
	for _, tc := range []struct {
		name        string
		first, then string
		want        HookOutcome
		kept        string // the validation whose payload the row holds afterwards
	}{
		{"final then provisional", "ENHANCED_FINAL", "ENHANCED_TENTATIVE", HookStale, "ENHANCED_FINAL"},
		{"provisional then final", "ENHANCED_TENTATIVE", "ENHANCED_FINAL", HookUpdated, "ENHANCED_FINAL"},
		{"final then a changed final", "ENHANCED_FINAL", "AUTO_FINAL", HookUpdated, "AUTO_FINAL"},
		{"provisional then another provisional", "ENHANCED_TENTATIVE", "", HookUpdated, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, pool := testStore(t)
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			v1, p1 := garminSleepVersion(t, tc.first)
			v2, p2 := garminSleepVersion(t, tc.then)
			if got := store1(t, st, item("sleep", "n1", "p1", v1, string(p1))); got != HookStored {
				t.Fatal(got)
			}
			if got := store1(t, st, item("sleep", "n1", "p1", v2, string(p2))); got != tc.want {
				t.Fatalf("second copy: %s, want %s", got, tc.want)
			}
			var validation string
			if err := pool.QueryRow(context.Background(), `SELECT COALESCE(payload->>'validation','') FROM provider_inbox WHERE record_id='n1'`).Scan(&validation); err != nil || validation != tc.kept {
				t.Fatalf("the row holds %q, want %q (%v)", validation, tc.kept, err)
			}
		})
	}
}

// rankedNight is nightRecord with ReplaceOverlap, record id rec and a fresh inbox row.
func rankedNight(t *testing.T, st *Store, pool *pgxpool.Pool, u uuid.UUID, rec string, night time.Time, state string, stages ...string) DirectRecord {
	t.Helper()
	store1(t, st, item("sleep", rec, "p1", 1, `{"r":"`+rec+`"}`))
	r := nightRecord(u, inboxID(t, pool, "sleep", rec), night, state, stages...)
	r.RecordID, r.ReplaceOverlap = rec, true
	return r
}

// Both orders, and another record id over the same window: one night, never a sum; a provisional never replaces a
// final (the row is dropped stale, nothing written, no day, no event); a final or provisional replaces what ranks
// at most as high. A night outside the span is untouched.
func TestReplaceOverlapKeepsOneNightPerRealNight(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		first, second         string
		firstN, secondN       int
		wantStale             bool
		wantRecord, wantState string
		wantRows              int
	}{
		{"final then provisional", model.RecordFinal, model.RecordProvisional, 3, 1, true, "sleep:a", "final", 3},
		{"provisional then final", model.RecordProvisional, model.RecordFinal, 3, 2, false, "sleep:b", "final", 2},
		{"final then final, another id", model.RecordFinal, model.RecordFinal, 3, 2, false, "sleep:b", "final", 2},
		{"provisional then provisional", model.RecordProvisional, model.RecordProvisional, 3, 2, false, "sleep:b", "provisional", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := context.Background()
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
			stages := []string{"core", "deep", "rem"}
			// The night before: outside the span, kept.
			other := rankedNight(t, st, pool, u, "earlier", night.Add(-48*time.Hour), model.RecordProvisional, "core")
			if res, err := st.ApplyDirect(ctx, other); err != nil || res.Outcome != DirectApplied {
				t.Fatalf("earlier: %+v %v", res, err)
			}
			a := rankedNight(t, st, pool, u, "a", night, tc.first, stages[:tc.firstN]...)
			if res, err := st.ApplyDirect(ctx, a); err != nil || res.Outcome != DirectApplied {
				t.Fatalf("first: %+v %v", res, err)
			}
			queued := queuedDays(t, pool, u)
			// The second copy starts half an hour later: it overlaps, it is not the same rows.
			b := rankedNight(t, st, pool, u, "b", night.Add(30*time.Minute), tc.second, stages[:tc.secondN]...)
			emitted := 0
			b.Emit = func(pgx.Tx, []string) error { emitted++; return nil }
			res, err := st.ApplyDirect(ctx, b)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantStale {
				if res.Outcome != DirectStale || len(res.Days) != 0 || emitted != 0 {
					t.Fatalf("stale copy: %+v, %d events", res, emitted)
				}
				if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='stale' AND payload IS NULL`, b.InboxID); n != 1 {
					t.Fatal("the stale row is not dropped stale")
				}
				if got := queuedDays(t, pool, u); len(got) != len(queued) {
					t.Fatalf("a stale copy queued days: %v -> %v", queued, got)
				}
			} else if res.Outcome != DirectApplied || emitted != 1 || len(res.Days) == 0 {
				t.Fatalf("second: %+v, %d events", res, emitted)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND record_id <> 'sleep:earlier'`, u); n != tc.wantRows {
				t.Fatalf("%d rows over the night, want %d", n, tc.wantRows)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id=$2 AND record_state=$3`, u, tc.wantRecord, tc.wantState); n != tc.wantRows {
				t.Fatalf("the night is not %s %s alone", tc.wantRecord, tc.wantState)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id='sleep:earlier'`, u); n != 1 {
				t.Fatal("a night outside the span was replaced")
			}
		})
	}
}

// Without the flag (every provider but Garmin) two records over one window both stay, as before.
func TestReplaceOverlapIsOptIn(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	// b starts half an hour later: overlapping, not the same rows (identical rows are one row by the table's unique
	// key, whatever the flag).
	for i, rec := range []string{"a", "b"} {
		r := rankedNight(t, st, pool, u, rec, night.Add(time.Duration(i)*30*time.Minute), model.RecordFinal, "core")
		r.ReplaceOverlap = false
		if res, err := st.ApplyDirect(ctx, r); err != nil || res.Outcome != DirectApplied {
			t.Fatalf("%s: %+v %v", rec, res, err)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`, u); n != 2 {
		t.Fatalf("%d rows", n)
	}
}

// hrvRecord is one night's HRV: the average over the night and two points, under record rec.
func hrvRecord(t *testing.T, st *Store, pool *pgxpool.Pool, u uuid.UUID, rec string, night time.Time, avg float64) DirectRecord {
	t.Helper()
	store1(t, st, item("hrv", rec, "p1", 0, `{"r":"`+rec+`"}`))
	r := DirectRecord{Gate: model.ConnectGate{Policy: policy}, Covers: fake.New("").Covers, InboxID: inboxID(t, pool, "hrv", rec), Revision: 1,
		UserID: u, Provider: testProvider, Kind: connect.KindHRV, RecordID: rec, Loc: time.UTC, ReplaceOverlap: true}
	r.Samples = []model.Sample{
		{Type: model.SampleHRVRMSSD, Start: night, End: night.Add(7 * time.Hour), Value: avg, Unit: "ms"},
		{Type: model.SampleHRVRMSSD, Start: night.Add(time.Hour), End: night.Add(time.Hour), Value: avg - 1, Unit: "ms"},
		{Type: model.SampleHRVRMSSD, Start: night.Add(2 * time.Hour), End: night.Add(2 * time.Hour), Value: avg + 1, Unit: "ms"},
	}
	return r
}

// Two copies of one night's HRV under different summary ids: one average sample and the points of the later only.
func TestReplaceOverlapHRVKeepsTheLaterCopy(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	for _, c := range []struct {
		rec   string
		start time.Time
		avg   float64
	}{{"h1", night, 40}, {"h2", night.Add(5 * time.Minute), 50}} {
		if res, err := st.ApplyDirect(ctx, hrvRecord(t, st, pool, u, c.rec, c.start, c.avg)); err != nil || res.Outcome != DirectApplied {
			t.Fatalf("%s: %+v %v", c.rec, res, err)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct'`, u); n != 3 {
		t.Fatalf("%d samples, want the later copy's 3", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct' AND record_id='hrv:h2' AND end_at > start_at AND value=50`, u); n != 1 {
		t.Fatal("not one average sample of the later copy")
	}
}

// In a batch a stale member is skipped like a not-shared one: dropped stale, listed, not stored; the rest is stored
// under one event.
func TestApplyDirectDropsAStaleBatchMember(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	main := rankedNight(t, st, pool, u, "final", night, model.RecordFinal, "core", "deep")
	copyOf := rankedNight(t, st, pool, u, "tentative", night.Add(10*time.Minute), model.RecordProvisional, "core")
	elsewhere := rankedNight(t, st, pool, u, "elsewhere", night.Add(-72*time.Hour), model.RecordProvisional, "core")
	emitted := 0
	main.Emit = func(pgx.Tx, []string) error { emitted++; return nil }
	main.Also = []DirectRecord{copyOf, elsewhere}
	res, err := st.ApplyDirect(ctx, main)
	if err != nil || res.Outcome != DirectApplied || emitted != 1 {
		t.Fatalf("%+v %v, %d events", res, err, emitted)
	}
	if len(res.Stale) != 1 || res.Stale[0] != copyOf.InboxID || len(res.Also) != 1 || res.Also[0] != elsewhere.InboxID {
		t.Fatalf("stale %v also %v", res.Stale, res.Also)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='stale' AND payload IS NULL`, copyOf.InboxID); n != 1 {
		t.Fatal("the stale member is not dropped stale")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id='sleep:tentative'`, u); n != 0 {
		t.Fatal("the stale member was stored")
	}
}

// heldRow stores a row and holds it, as the consumer does while Garmin is held.
func heldRow(t *testing.T, st *Store, pool *pgxpool.Pool, u uuid.UUID, rec string, night time.Time) DirectRecord {
	t.Helper()
	r := rankedNight(t, st, pool, u, rec, night, model.RecordFinal, "core", "deep")
	if o, err := st.HoldDirect(context.Background(), r); err != nil || o != DirectHeld {
		t.Fatalf("hold: %s %v", o, err)
	}
	return r
}

// Review 2: arrival orders two copies, not apply time. An older held copy drained after a newer one was applied is
// stale (dropped stale, nothing written) and the newer stays; once the newer's inbox row is purged, the older wins
// as before. Sleep (two finals) and HRV.
func TestReplaceOverlapOrdersByArrival(t *testing.T) {
	for _, kind := range []string{"sleep", "hrv"} {
		for _, purged := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s purged=%v", kind, purged), func(t *testing.T) {
				st, pool := testStore(t)
				ctx := context.Background()
				u := newAccount(t, st)
				connectAs(t, st, u, "p1")
				night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
				var older, newer DirectRecord
				if kind == "sleep" {
					older = heldRow(t, st, pool, u, "older", night)
					newer = rankedNight(t, st, pool, u, "newer", night.Add(10*time.Minute), model.RecordFinal, "core")
				} else {
					older = hrvRecord(t, st, pool, u, "older", night, 40)
					if o, err := st.HoldDirect(ctx, older); err != nil || o != DirectHeld {
						t.Fatalf("hold: %s %v", o, err)
					}
					newer = hrvRecord(t, st, pool, u, "newer", night.Add(5*time.Minute), 50)
				}
				if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET received_at=received_at+interval '1 minute' WHERE id=$1`, newer.InboxID); err != nil {
					t.Fatal(err)
				}
				if res, err := st.ApplyDirect(ctx, newer); err != nil || res.Outcome != DirectApplied {
					t.Fatalf("newer: %+v %v", res, err)
				}
				if purged {
					if _, err := pool.Exec(ctx, `DELETE FROM provider_inbox WHERE id=$1`, newer.InboxID); err != nil {
						t.Fatal(err)
					}
				}
				res, err := st.ApplyHeld(ctx, older)
				if err != nil {
					t.Fatal(err)
				}
				keyOlder, keyNewer := kind+":older", kind+":newer"
				rowsOf := func(key string) int {
					return countRows(t, pool, `SELECT (SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id=$2)
						+ (SELECT count(*) FROM samples WHERE user_id=$1 AND record_id=$2)`, u, key)
				}
				if purged {
					if res.Outcome != DirectApplied || rowsOf(keyOlder) == 0 || rowsOf(keyNewer) != 0 {
						t.Fatalf("purged: %+v older %d newer %d", res, rowsOf(keyOlder), rowsOf(keyNewer))
					}
					return
				}
				if res.Outcome != DirectStale || rowsOf(keyOlder) != 0 || rowsOf(keyNewer) == 0 {
					t.Fatalf("%+v older %d newer %d", res, rowsOf(keyOlder), rowsOf(keyNewer))
				}
				if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='stale' AND payload IS NULL`, older.InboxID); n != 1 {
					t.Fatal("the older copy is not dropped stale")
				}
			})
		}
	}
}

// Security 1: an account blocked between the read and the write changes nothing under the apply lock: ApplyDirect
// leaves the pending row pending, ApplyHeld the held row held (no attempt, no drop, no data, no day, no event), and
// DropHeldStale leaves a blocked account's held row alone. After the unblock both apply.
func TestApplyLeavesABlockedAccountsRowsAlone(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	held := heldRow(t, st, pool, u, "h1", night)
	pending := rankedNight(t, st, pool, u, "p", night.Add(-72*time.Hour), model.RecordFinal, "core")
	emitted := 0
	emit := func(pgx.Tx, []string) error { emitted++; return nil }
	held.Emit, pending.Emit = emit, emit
	state := func() string {
		var s string
		if err := pool.QueryRow(ctx, `SELECT string_agg(concat_ws(':', state, coalesce(error,''), attempts, (payload IS NOT NULL)::text), ',' ORDER BY id)
			FROM provider_inbox WHERE user_id=$1`, u).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := state()
	queued := queuedDays(t, pool, u)
	if _, err := pool.Exec(ctx, `UPDATE users SET blocked_at=now() WHERE id=$1`, u); err != nil {
		t.Fatal(err)
	}
	if res, err := st.ApplyDirect(ctx, pending); err != nil || res.Outcome != DirectBlocked {
		t.Fatalf("ApplyDirect: %+v %v", res, err)
	}
	if res, err := st.ApplyHeld(ctx, held); err != nil || res.Outcome != DirectBlocked {
		t.Fatalf("ApplyHeld: %+v %v", res, err)
	}
	if moved, err := st.DropHeldStale(ctx, held.InboxID, held.Revision); err != nil || moved {
		t.Fatalf("DropHeldStale: %v %v", moved, err)
	}
	if s, sl, _ := directRows(t, pool, u); s+sl != 0 || emitted != 0 || state() != before || len(queuedDays(t, pool, u)) != len(queued) {
		t.Fatalf("a blocked account changed: rows %d events %d %s -> %s", s+sl, emitted, before, state())
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET blocked_at=NULL WHERE id=$1`, u); err != nil {
		t.Fatal(err)
	}
	for _, r := range []DirectRecord{pending} {
		if res, err := st.ApplyDirect(ctx, r); err != nil || res.Outcome != DirectApplied {
			t.Fatalf("after the unblock: %+v %v", res, err)
		}
	}
	if res, err := st.ApplyHeld(ctx, held); err != nil || res.Outcome != DirectApplied || emitted != 2 {
		t.Fatalf("held after the unblock: %+v %v, %d events", res, err, emitted)
	}
}

// SRE R1: while another transaction holds the account's apply lock (a long sync), ApplyHeld gives up after its
// lock_timeout with ErrHeldBusy and changes nothing; ApplyDirect (the consumer) keeps waiting as before.
func TestApplyHeldGivesUpOnABusyApplyLock(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	held := heldRow(t, st, pool, u, "h1", time.Now().Add(-30*time.Hour).UTC().Truncate(time.Second))
	emitted := 0
	held.Emit = func(pgx.Tx, []string) error { emitted++; return nil }
	sync, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sync.Exec(ctx, lockApply, u); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = st.ApplyHeld(ctx, held)
	waited := time.Since(start)
	_ = sync.Rollback(ctx)
	if !errors.Is(err, ErrHeldBusy) || waited < heldLockWait/2 || waited > heldLockWait+5*time.Second {
		t.Fatalf("%v after %v", err, waited)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='held' AND payload IS NOT NULL`, held.InboxID); n != 1 || emitted != 0 {
		t.Fatal("a busy apply changed the row")
	}
	if s, sl, _ := directRows(t, pool, u); s+sl != 0 {
		t.Fatal("a busy apply wrote data")
	}
	// The lock free again: it applies.
	if res, err := st.ApplyHeld(ctx, held); err != nil || res.Outcome != DirectApplied || emitted != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

// DropHeldStale moves a held row at its revision to dropped/stale, payload gone, once; never a pending row or
// another revision.
func TestDropHeldStaleOnlyHeldAtTheRevision(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	held := heldRow(t, st, pool, u, "h1", night)
	pending := rankedNight(t, st, pool, u, "p1", night.Add(-72*time.Hour), model.RecordFinal, "core")
	for _, tc := range []struct {
		name     string
		id       int64
		revision int
		want     bool
	}{
		{"another revision", held.InboxID, held.Revision + 1, false},
		{"a pending row", pending.InboxID, pending.Revision, false},
		{"held at its revision", held.InboxID, held.Revision, true},
		{"again", held.InboxID, held.Revision, false},
	} {
		if moved, err := st.DropHeldStale(ctx, tc.id, tc.revision); err != nil || moved != tc.want {
			t.Fatalf("%s: %v %v", tc.name, moved, err)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='stale' AND payload IS NULL AND processed_at IS NOT NULL`, held.InboxID); n != 1 {
		t.Fatal("not dropped stale")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='pending' AND payload IS NOT NULL`, pending.InboxID); n != 1 {
		t.Fatal("the pending row changed")
	}
}

// The drain's list: held sleep and hrv rows with a payload, of the kinds asked, oldest first, after the cursor,
// never a blocked account's.
func TestHeldDirectListsHeldRowsOfUnblockedAccounts(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	first := heldRow(t, st, pool, u, "h1", night)
	second := heldRow(t, st, pool, u, "h2", night.Add(-48*time.Hour))
	store1(t, st, item("sleep", "pending", "p1", 1, `{}`)) // pending: not listed
	rows, err := st.HeldDirect(ctx, testProvider, []string{"sleep", "hrv"}, InboxItem{}, 10)
	if err != nil || len(rows) != 2 || rows[0].ID != first.InboxID || rows[1].ID != second.InboxID || len(rows[0].Payload) == 0 || rows[0].State != "held" || rows[0].ReceivedAt.IsZero() {
		t.Fatalf("%+v %v", rows, err)
	}
	if next, err := st.HeldDirect(ctx, testProvider, []string{"sleep"}, rows[0], 10); err != nil || len(next) != 1 || next[0].ID != second.InboxID {
		t.Fatalf("after the cursor: %+v %v", next, err)
	}
	if none, err := st.HeldDirect(ctx, testProvider, []string{"hrv"}, InboxItem{}, 10); err != nil || len(none) != 0 {
		t.Fatalf("kind filter: %+v %v", none, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET blocked_at=now() WHERE id=$1`, u); err != nil {
		t.Fatal(err)
	}
	if none, err := st.HeldDirect(ctx, testProvider, []string{"sleep", "hrv"}, InboxItem{}, 10); err != nil || len(none) != 0 {
		t.Fatalf("a blocked account's rows listed: %+v %v", none, err)
	}
}

// ApplyHeld applies a held row once (D100): processed, payload gone, one event; a repeat, and ApplyDirect on a held
// row, do nothing; ApplyHeld on a pending row does nothing (lockInbox's callers keep their pending rule).
func TestApplyHeldOnceAndOnlyHeld(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	r := heldRow(t, st, pool, u, "h1", night)
	if res, err := st.ApplyDirect(ctx, r); err != nil || res.Outcome != DirectNotPending {
		t.Fatalf("ApplyDirect on a held row: %+v %v", res, err)
	}
	emitted := 0
	r.Emit = func(pgx.Tx, []string) error { emitted++; return nil }
	for i := range 2 {
		res, err := st.ApplyHeld(ctx, r)
		want := DirectApplied
		if i > 0 {
			want = DirectNotPending
		}
		if err != nil || res.Outcome != want {
			t.Fatalf("drain %d: %+v %v", i, res, err)
		}
	}
	if emitted != 1 {
		t.Fatalf("%d events", emitted)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='processed' AND payload IS NULL`, r.InboxID); n != 1 {
		t.Fatal("not processed")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`, u); n != 2 {
		t.Fatalf("%d rows, want one night of 2", n)
	}
	pending := rankedNight(t, st, pool, u, "p", night.Add(-72*time.Hour), model.RecordFinal, "core")
	if res, err := st.ApplyHeld(ctx, pending); err != nil || res.Outcome != DirectNotPending {
		t.Fatalf("ApplyHeld on a pending row: %+v %v", res, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='pending'`, pending.InboxID); n != 1 {
		t.Fatal("the pending row changed")
	}
}

// G: a held row whose consent was withdrawn, or whose link was revoked, is dropped under the lock at drain time,
// never applied.
func TestApplyHeldDropsWithoutConsentOrLink(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		want         DirectOutcome
		code         string
	}{
		{"consent withdrawn", `UPDATE consents SET revoked_at=now() WHERE user_id=$1`, DirectNoConsent, "no_consent"},
		{"link revoked", `UPDATE connections SET status='revoked', status_reason='provider_revoked', provider_user_id=NULL, permissions='{}' WHERE user_id=$1`, DirectNoConnection, "no_connection"},
		{"permission gone", `UPDATE connections SET permissions='{read_hrv}' WHERE user_id=$1`, DirectNotShared, "not_shared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := context.Background()
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			r := heldRow(t, st, pool, u, "h1", time.Now().Add(-30*time.Hour).UTC().Truncate(time.Second))
			r.MinPolicy = policy
			if _, err := pool.Exec(ctx, tc.change, u); err != nil {
				t.Fatal(err)
			}
			emitted := false
			r.Emit = func(pgx.Tx, []string) error { emitted = true; return nil }
			res, err := st.ApplyHeld(ctx, r)
			if err != nil || res.Outcome != tc.want || emitted || len(res.Days) != 0 {
				t.Fatalf("%+v %v emitted=%v", res, err, emitted)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error=$2 AND payload IS NULL`, r.InboxID, tc.code); n != 1 {
				t.Fatal("not dropped with its code")
			}
			if s, sl, _ := directRows(t, pool, u); s+sl != 0 {
				t.Fatal("applied")
			}
		})
	}
}

// B (D471, D472): a correction under another record id removes the old points of a series the parser read (its
// switch on), even when the correction omits it; a series whose switch is off (not in Series) keeps its points.
func TestSleepCorrectionRemovesOldSignalSeries(t *testing.T) {
	for _, tc := range []struct {
		name       string
		series     []string
		resp, spo2 int
	}{
		{"both read", []string{model.SampleRespiratoryRate, model.SampleSpO2}, 0, 0},
		{"respiration read", []string{model.SampleRespiratoryRate}, 0, 1},
		{"none read (switches off)", nil, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, pool := testStore(t)
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			ctx := context.Background()
			d := time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)
			a := rankedNight(t, st, pool, u, "a", d, model.RecordProvisional, model.SleepCore, model.SleepDeep)
			a.Series = []string{model.SampleRespiratoryRate, model.SampleSpO2}
			a.Samples = []model.Sample{{Type: model.SampleRespiratoryRate, Start: d, End: d, Value: 16, Unit: "breaths/min"},
				{Type: model.SampleSpO2, Start: d.Add(time.Minute), End: d.Add(time.Minute), Value: 96, Unit: "%"}}
			if res, err := st.ApplyDirect(ctx, a); err != nil || res.Outcome != DirectApplied {
				t.Fatal(res.Outcome, err)
			}
			assertCount := func(typ string, n int) {
				t.Helper()
				rows, err := st.SamplesBetween(ctx, u, typ, d, d.Add(8*time.Hour))
				if err != nil || len(rows) != n {
					t.Fatal("wrong number of samples", typ, len(rows), err)
				}
			}
			assertCount(model.SampleRespiratoryRate, 1)
			assertCount(model.SampleSpO2, 1)
			b := rankedNight(t, st, pool, u, "b", d.Add(time.Hour), model.RecordFinal, model.SleepCore, model.SleepREM)
			b.Series = tc.series
			if res, err := st.ApplyDirect(ctx, b); err != nil || res.Outcome != DirectApplied {
				t.Fatal(res.Outcome, err)
			}
			assertCount(model.SampleRespiratoryRate, tc.resp)
			assertCount(model.SampleSpO2, tc.spo2)
		})
	}
}

// Off → on with differing spans: A (on) stores points; B (off) replaces A's segments and keeps the points, now
// under B's record id; C (on, starting later than A's points, without the series) removes them. Before the relabel
// they stayed under A's id and outlived every correction.
func TestUnreadSeriesFollowsTheNightAcrossCorrections(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	ctx := context.Background()
	both := []string{model.SampleRespiratoryRate, model.SampleSpO2}
	d := time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)
	a := rankedNight(t, st, pool, u, "a", d, model.RecordFinal, model.SleepCore, model.SleepDeep)
	a.Series = both
	a.Samples = []model.Sample{{Type: model.SampleRespiratoryRate, Start: d.Add(10 * time.Minute), End: d.Add(10 * time.Minute), Value: 16, Unit: "breaths/min"},
		{Type: model.SampleSpO2, Start: d.Add(20 * time.Minute), End: d.Add(20 * time.Minute), Value: 96, Unit: "%"}}
	b := rankedNight(t, st, pool, u, "b", d.Add(time.Hour), model.RecordFinal, model.SleepCore, model.SleepREM)
	c := rankedNight(t, st, pool, u, "c", d.Add(3*time.Hour), model.RecordFinal, model.SleepCore)
	c.Series = both
	points := `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct'`
	for i, step := range []struct {
		r       DirectRecord
		n       int
		record  string
		segment string
	}{{a, 2, "sleep:a", "sleep:a"}, {b, 2, "sleep:b", "sleep:b"}, {c, 0, "", "sleep:c"}} {
		if res, err := st.ApplyDirect(ctx, step.r); err != nil || res.Outcome != DirectApplied {
			t.Fatal(i, res.Outcome, err)
		}
		if n := countRows(t, pool, points, u); n != step.n {
			t.Fatalf("step %d: %d points, want %d", i, n, step.n)
		}
		if step.n > 0 && countRows(t, pool, points+` AND record_id=$2`, u, step.record) != step.n {
			t.Fatalf("step %d: the points are not under %s", i, step.record)
		}
		if countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id<>$2`, u, step.segment) != 0 {
			t.Fatalf("step %d: segments of another record left", i)
		}
	}
}

// B on the same record id (replaceRecord): a re-push with the series' switch off keeps the stored points and adds
// none; with it on and the series omitted, the old points go.
func TestSleepRepushKeepsAnUnreadSeries(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	ctx := context.Background()
	d := time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)
	store1(t, st, item("sleep", "n1", "p1", 1, `{"v":1}`))
	id := inboxID(t, pool, "sleep", "n1")
	r := nightRecord(u, id, d, model.RecordFinal, model.SleepCore)
	r.Series = []string{model.SampleRespiratoryRate}
	r.Samples = []model.Sample{{Type: model.SampleRespiratoryRate, Start: d, End: d, Value: 16, Unit: "breaths/min"}}
	if res, err := st.ApplyDirect(ctx, r); err != nil || res.Outcome != DirectApplied {
		t.Fatal(res.Outcome, err)
	}
	resp := `SELECT count(*) FROM samples WHERE user_id=$1 AND type='respiratory_rate' AND value=16`
	for rev, series := range [][]string{nil, {model.SampleRespiratoryRate}} {
		// A re-push is a new revision only with another payload (the inbox drops an identical one as duplicate).
		if got := store1(t, st, item("sleep", "n1", "p1", int64(rev+2), fmt.Sprintf(`{"v":%d}`, rev+2))); got != HookUpdated {
			t.Fatal(got)
		}
		again := nightRecord(u, id, d, model.RecordFinal, model.SleepCore, model.SleepDeep)
		again.Revision, again.Series = rev+2, series
		if res, err := st.ApplyDirect(ctx, again); err != nil || res.Outcome != DirectApplied {
			t.Fatal(res.Outcome, err)
		}
		if n, want := countRows(t, pool, resp, u), map[bool]int{true: 1, false: 0}[series == nil]; n != want {
			t.Fatalf("series %v: %d points, want %d", series, n, want)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1`, u); n != 2 {
			t.Fatalf("%d segments", n)
		}
	}
}

// A: a long night (segments at MaxRows, both series at MaxSeriesRows) goes in one transaction; the same record again
// (a duplicate delivery, D100) leaves the same rows, never twice.
func TestApplyDirectStoresALongNightOnce(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	ctx := context.Background()
	d := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store1(t, st, item("sleep", "n1", "p1", 1, `{"v":1}`))
	id := inboxID(t, pool, "sleep", "n1")
	r := nightRecord(u, id, d, model.RecordFinal)
	for i := range connect.MaxRows {
		s := d.Add(time.Duration(i) * time.Minute)
		r.Sleep = append(r.Sleep, model.SleepSegment{Start: s, End: s.Add(time.Minute), Stage: model.SleepDeep})
	}
	r.Series = []string{model.SampleRespiratoryRate, model.SampleSpO2}
	for i := range connect.MaxSeriesRows {
		at := d.Add(time.Duration(i) * time.Minute)
		r.Samples = append(r.Samples, model.Sample{Type: model.SampleRespiratoryRate, Start: at, End: at, Value: 15, Unit: "breaths/min"},
			model.Sample{Type: model.SampleSpO2, Start: at, End: at, Value: 96, Unit: "%"})
	}
	all := `SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct'`
	segs := `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`
	for rev := 1; rev <= 2; rev++ {
		if rev == 2 {
			// The same night re-pushed: another payload, or the inbox drops it as duplicate before any apply.
			if got := store1(t, st, item("sleep", "n1", "p1", 2, `{"v":1,"again":true}`)); got != HookUpdated {
				t.Fatal(got)
			}
		}
		r.Revision = rev
		if res, err := st.ApplyDirect(ctx, r); err != nil || res.Outcome != DirectApplied {
			t.Fatal(res.Outcome, err)
		}
		if res, err := st.ApplyDirect(ctx, r); err != nil || res.Outcome != DirectNotPending {
			t.Fatal("a repeat of the event", res.Outcome, err)
		}
		if n := countRows(t, pool, all, u); n != 2*connect.MaxSeriesRows {
			t.Fatalf("revision %d: %d samples", rev, n)
		}
		if n := countRows(t, pool, segs, u); n != connect.MaxRows {
			t.Fatalf("revision %d: %d segments", rev, n)
		}
	}
}
