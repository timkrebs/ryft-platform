package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/model"
)

func inboxID(t *testing.T, pool *pgxpool.Pool, kind, rec string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM provider_inbox WHERE kind=$1 AND record_id=$2`, kind, rec).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func nightRecord(user uuid.UUID, id int64, night time.Time, state string, stages ...string) DirectRecord {
	r := DirectRecord{Gate: model.ConnectGate{Policy: policy}, Covers: fake.New("").Covers, InboxID: id, Revision: 1, UserID: user, Provider: testProvider, Kind: connect.KindSleep, RecordID: "n1", NightState: state, Loc: time.UTC}
	at := night
	for _, st := range stages {
		r.Sleep = append(r.Sleep, model.SleepSegment{Start: at, End: at.Add(2 * time.Hour), Stage: st})
		at = at.Add(2 * time.Hour)
	}
	return r
}

// D100: the same event three times leaves the same rows, one processed row and the queue as after the first; a
// changed re-push replaces the night.
func TestApplyDirectIsIdempotentAndReplacesTheNight(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-12 * time.Hour).UTC().Truncate(time.Second)
	store1(t, st, item("sleep", "n1", "p1", 1, `{"v":1}`))
	id := inboxID(t, pool, "sleep", "n1")
	events := 0
	emit := func(tx pgx.Tx, days []string) error { events++; return nil }
	r := nightRecord(u, id, night, model.RecordProvisional, "core", "deep", "rem")
	r.Emit = emit
	first, err := st.ApplyDirect(ctx, r)
	if err != nil || first.Outcome != DirectApplied || len(first.Days) == 0 {
		t.Fatalf("first: %+v %v", first, err)
	}
	queued := queuedDays(t, pool, u)
	for i := 0; i < 2; i++ {
		again, err := st.ApplyDirect(ctx, r)
		if err != nil || again.Outcome != DirectNotPending {
			t.Fatalf("repeat %d: %+v %v", i, again, err)
		}
	}
	if events != 1 {
		t.Fatalf("%d events for one record delivered three times", events)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor='fake' AND source='ryft-direct-fake' AND record_id='sleep:n1' AND record_state='provisional'`, u); n != 3 {
		t.Fatalf("rows %d", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE state='processed' AND payload IS NULL`); n != 1 {
		t.Fatal("not exactly one processed row")
	}
	if got := queuedDays(t, pool, u); len(got) != len(queued) {
		t.Fatalf("queue changed: %v -> %v", queued, got)
	}
	var lastData *time.Time
	if err := pool.QueryRow(ctx, `SELECT last_data_at FROM connections WHERE user_id=$1`, u).Scan(&lastData); err != nil || lastData == nil {
		t.Fatalf("last_data_at %v %v", lastData, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM user_sources WHERE user_id=$1 AND name='ryft-direct-fake' AND kind='sleep' AND origin='direct'`, u); n != 1 {
		t.Fatal("the direct source is not noted")
	}
	// The same record re-sent final, with other stages: the night is replaced, not added to.
	if got := store1(t, st, item("sleep", "n1", "p1", 2, `{"v":2}`)); got != HookUpdated {
		t.Fatal(got)
	}
	r2 := nightRecord(u, id, night, model.RecordFinal, "core", "deep")
	r2.Revision = 2 // the re-push is the row's second revision
	if res, err := st.ApplyDirect(ctx, r2); err != nil || res.Outcome != DirectApplied {
		t.Fatalf("re-push: %+v %v", res, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`, u); n != 2 {
		t.Fatalf("a replaced night holds %d rows, want 2", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_state='final'`, u); n != 2 {
		t.Fatal("the new state is not on the rows")
	}
}

func TestApplyDirectRechecksConsentAfterParsing(t *testing.T) {
	for _, scenario := range []string{"withdrawn", "older policy", "same policy regranted"} {
		t.Run(scenario, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := context.Background()
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			if got := store1(t, st, item("sleep", "n1", "p1", 1, `{"v":1}`)); got != HookStored {
				t.Fatal(got)
			}
			r := nightRecord(u, inboxID(t, pool, "sleep", "n1"), time.Now().Add(-10*time.Hour).UTC(), model.RecordFinal, "core")
			r.MinPolicy = policy
			emitted := false
			r.Emit = func(pgx.Tx, []string) error { emitted = true; return nil }
			user, _, err := st.GetUser(ctx, u)
			if err != nil || user.Consent == nil || user.Consent.PolicyVersion != policy {
				t.Fatalf("before change: consent=%v err=%v", user.Consent != nil, err)
			}
			if err := st.RevokeConsent(ctx, u); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "older policy":
				if err := st.GrantConsent(ctx, u, "2025-01-01", nil); err != nil {
					t.Fatal(err)
				}
			case "same policy regranted":
				if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := st.ApplyDirect(ctx, r); err != nil || got.Outcome != DirectNoConsent || emitted || len(got.Days) != 0 {
				t.Fatalf("apply: %+v emitted=%v err=%v", got, emitted, err)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`, u); n != 0 {
				t.Fatalf("direct rows: %d", n)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='no_consent' AND payload IS NULL`, r.InboxID); n != 1 {
				t.Fatal("the denied inbox payload was not removed")
			}
		})
	}
}

func TestApplyDirectAcceptsNewDeliveryAfterRegrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	store1(t, st, item("sleep", "before", "p1", 1, `{"v":1}`))
	now := time.Now().UTC()
	before := nightRecord(u, inboxID(t, pool, "sleep", "before"), now.Add(-36*time.Hour), model.RecordFinal, "core")
	before.RecordID = "before"
	if err := st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
		t.Fatal(err)
	}
	if got := store1(t, st, item("sleep", "after", "p1", 1, `{"v":1}`)); got != HookStored {
		t.Fatal(got)
	}
	after := nightRecord(u, inboxID(t, pool, "sleep", "after"), now.Add(-12*time.Hour), model.RecordFinal, "core")
	after.RecordID = "after"
	after.MinPolicy = policy
	after.Also = []DirectRecord{before}
	var emitted []string
	after.Emit = func(_ pgx.Tx, days []string) error { emitted = days; return nil }
	if got, err := st.ApplyDirect(ctx, after); err != nil || got.Outcome != DirectApplied || len(got.Also) != 0 || len(emitted) == 0 {
		t.Fatalf("fresh apply: %+v, emitted=%v, err=%v", got, emitted, err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND record_id='sleep:after'`, u); n != 1 {
		t.Fatalf("fresh direct rows: %d", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND record_id='sleep:before'`, u); n != 0 {
		t.Fatalf("direct rows from the withdrawn grant: %d", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='no_consent' AND payload IS NULL`, before.InboxID); n != 1 {
		t.Fatal("the old batch payload was not removed")
	}
}

// P2-3: records given as Also are stored in the same transaction under one Emit with the union of the days; a row
// handled meanwhile is skipped, and the others' own deliveries find them processed.
func TestApplyDirectStoresAlsoRecordsInOneEvent(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	now := time.Now().UTC().Truncate(time.Second)
	var recs []DirectRecord
	for i, rec := range []string{"a", "b", "c"} {
		store1(t, st, item("sleep", rec, "p1", 1, `{"v":1}`))
		r := nightRecord(u, inboxID(t, pool, "sleep", rec), now.Add(-time.Duration(12+24*i)*time.Hour), model.RecordFinal, "core", "deep")
		r.RecordID = rec
		recs = append(recs, r)
	}
	// "b" is handled by another delivery before the batch's lock.
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='processed', payload=NULL WHERE id=$1`, recs[1].InboxID); err != nil {
		t.Fatal(err)
	}
	var emitted [][]string
	main := recs[0]
	main.Emit = func(tx pgx.Tx, days []string) error { emitted = append(emitted, days); return nil }
	main.Also = []DirectRecord{recs[1], recs[2]}
	res, err := st.ApplyDirect(ctx, main)
	if err != nil || res.Outcome != DirectApplied {
		t.Fatalf("%+v %v", res, err)
	}
	if len(res.Also) != 1 || res.Also[0] != recs[2].InboxID {
		t.Fatalf("Also %v, want only the pending record %d", res.Also, recs[2].InboxID)
	}
	if len(emitted) != 1 || len(emitted[0]) < 2 {
		t.Fatalf("emitted %v: want one event with the days of both records", emitted)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND record_id IN ('sleep:a','sleep:c')`, u); n != 4 {
		t.Fatalf("%d rows of the two stored records", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id='sleep:b'`, u); n != 0 {
		t.Fatal("the record handled meanwhile was stored")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE state='processed' AND payload IS NULL`); n != 3 {
		t.Fatalf("%d processed rows, want 3 (a, b by the other delivery, c)", n)
	}
	// Their own deliveries find them handled, and another account's record in Also is never stored.
	again, err := st.ApplyDirect(ctx, recs[2])
	if err != nil || again.Outcome != DirectNotPending {
		t.Fatalf("own delivery: %+v %v", again, err)
	}
	other := newAccount(t, st)
	foreign := recs[2]
	foreign.UserID = other
	store1(t, st, item("sleep", "d", "p1", 1, `{"v":1}`))
	mine := nightRecord(u, inboxID(t, pool, "sleep", "d"), now.Add(-100*time.Hour), model.RecordFinal, "core")
	mine.RecordID = "d"
	mine.Also = []DirectRecord{foreign}
	if res, err := st.ApplyDirect(ctx, mine); err != nil || len(res.Also) != 0 {
		t.Fatalf("a foreign record was batched: %+v %v", res, err)
	}
}

func TestApplyDirectDropsARowWhoseLinkEnded(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	store1(t, st, item("sleep", "n1", "p1", 1, `{}`))
	id := inboxID(t, pool, "sleep", "n1")
	if _, err := pool.Exec(ctx, `DELETE FROM connections WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	res, err := st.ApplyDirect(ctx, nightRecord(u, id, time.Now().Add(-9*time.Hour).UTC(), model.RecordFinal, "core"))
	if err != nil || res.Outcome != DirectNoConnection {
		t.Fatalf("%+v %v", res, err)
	}
	var state, code string
	if err := pool.QueryRow(ctx, `SELECT state, error FROM provider_inbox WHERE id=$1`, id).Scan(&state, &code); err != nil || state != "dropped" || code != "no_connection" {
		t.Fatalf("%s %s %v", state, code, err)
	}
	if s, sl, _ := directRows(t, pool, u); s+sl != 0 {
		t.Fatal("rows stored for an ended link")
	}
}

func TestApplyDeregistrationRevokesAndDeletes(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	pushNight(t, st, pool, u, "p1", "n", time.Now().Add(-10*time.Hour).UTC().Truncate(time.Second))
	store1(t, st, item("sleep", "late", "p1", 1, `{}`)) // another waiting row: deleted
	store1(t, st, item("deregistration", "d1", "p1", 1, `{"kind":"deregistration"}`))
	id := inboxID(t, pool, "deregistration", "d1")
	var days []string
	res, err := st.ApplyDeregistration(ctx, id, 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, func(tx pgx.Tx, d []string) error { days = d; return nil })
	if err != nil || res.Outcome != DirectApplied || len(days) == 0 {
		t.Fatalf("%+v %v %v", res, err, days)
	}
	rows, _ := st.Connections(ctx, u)
	if len(rows) != 1 || rows[0].Status != model.ConnectionRevoked || rows[0].ProviderUserID != nil || len(rows[0].Permissions) != 0 {
		t.Fatalf("connection %+v", rows)
	}
	if s, sl, src := directRows(t, pool, u); s+sl+src != 0 {
		t.Fatal("direct data left")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1`, u); n != 0 {
		t.Fatalf("inbox rows %d, want none", n)
	}
	// The tokens stay for api's purge; a repeat does nothing.
	if n := countRows(t, pool, `SELECT count(*) FROM connection_tokens WHERE user_id=$1`, u); n != 1 {
		t.Fatal("ingest touched the tokens")
	}
	if again, err := st.ApplyDeregistration(ctx, id, 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, nil); err != nil || again.Outcome != DirectNotPending {
		t.Fatalf("repeat %+v %v", again, err)
	}
	// No record of a revoked link is applied afterwards.
	if got := store1(t, st, item("sleep", "after", "p1", 1, `{}`)); got != HookUnknownUser {
		t.Fatalf("push after revocation: %s", got)
	}
}

func TestApplyPermissions(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	status := func() (string, *string) {
		var s string
		var reason *string
		if err := pool.QueryRow(ctx, `SELECT status, status_reason FROM connections WHERE user_id=$1`, u).Scan(&s, &reason); err != nil {
			t.Fatal(err)
		}
		return s, reason
	}
	apply := func(rec string, missing bool) {
		store1(t, st, item("permissions", rec, "p1", 0, `{"r":"`+rec+`"}`))
		permissions := fake.New("").Required()
		if missing {
			permissions = []string{"read_hrv"}
		}
		if o, err := st.ApplyPermissions(ctx, inboxID(t, pool, "permissions", rec), 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, permissions, missing, nil); err != nil || o != DirectApplied {
			t.Fatalf("%s %v", o, err)
		}
	}
	apply("a", true)
	if s, r := status(); s != "needs_reauth" || r == nil || *r != "permissions" {
		t.Fatalf("after a missing permission: %s %v", s, r)
	}
	apply("b", false)
	if s, r := status(); s != "connected" || r != nil {
		t.Fatalf("after it is back: %s %v", s, r)
	}
	// needs_reauth for a failed refresh is not undone by a permissions notice.
	d := RefreshDue{UserID: u, Provider: testProvider}
	if err := pool.QueryRow(ctx, `SELECT refresh_enc FROM connection_tokens WHERE user_id=$1`, u).Scan(&d.RefreshEnc); err != nil {
		t.Fatal(err)
	}
	if err := st.NeedsReauth(ctx, d, "invalid_grant"); err != nil {
		t.Fatal(err)
	}
	apply("c", false)
	if s, r := status(); s != "needs_reauth" || r == nil || *r != "refresh_failed" {
		t.Fatalf("a refresh failure was undone: %s %v", s, r)
	}
}

// S2: after each of the four paths that end a connection, no direct row of that vendor is left in the three
// tables.
func TestEveryEndOfAConnectionDeletesTheSameDirectData(t *testing.T) {
	night := time.Now().Add(-10 * time.Hour).UTC().Truncate(time.Second)
	left := func(t *testing.T, pool *pgxpool.Pool, u uuid.UUID) {
		t.Helper()
		if s, sl, src := directRows(t, pool, u); s+sl+src != 0 {
			t.Errorf("direct rows left: %d samples, %d sleep, %d sources", s, sl, src)
		}
	}
	t.Run("disconnect", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		if _, err := st.Disconnect(context.Background(), u, testProvider, nil); err != nil {
			t.Fatal(err)
		}
		left(t, pool, u)
	})
	t.Run("replace", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		connectAs(t, st, u, "p2")
		left(t, pool, u)
	})
	t.Run("relink", func(t *testing.T) {
		st, pool := testStore(t)
		u, v := newAccount(t, st), newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		connectAs(t, st, v, "p1")
		left(t, pool, u)
	})
	t.Run("deregistration notice", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		store1(t, st, item("deregistration", "d", "p1", 1, `{}`))
		if _, err := st.ApplyDeregistration(context.Background(), inboxID(t, pool, "deregistration", "d"), 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, nil); err != nil {
			t.Fatal(err)
		}
		left(t, pool, u)
	})
}

// A sync record cannot touch a direct row: the reserved source is dropped at ingest, and a HealthKit copy of the
// same vendor lives beside the direct one.
func TestHealthKitUpsertsNameTheVendor(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	bundle := "com.garmin.connect.mobile"
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := st.UpsertSleep(ctx, u, []model.SleepSegment{{Start: now.Add(-8 * time.Hour), End: now, Stage: "core", Source: "Garmin Connect", SourceBundleID: &bundle}}); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	if _, err := st.UpsertSamples(ctx, u, []model.Sample{
		{Type: "hrv_sdnn", Start: now, End: now, Value: 40, Unit: "ms", Source: "Garmin Connect", SourceBundleID: &bundle, ID: &id},
		{Type: "steps", Start: now, End: now, Value: 40, Unit: "count", Source: "iPhone"}}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND vendor='garmin' AND origin='healthkit'`, u); n != 1 {
		t.Fatal("sleep vendor")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND vendor='garmin' AND origin='healthkit'`, u); n != 1 {
		t.Fatal("sample vendor")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND vendor IS NULL`, u); n != 1 {
		t.Fatal("an unknown bundle must leave the vendor NULL")
	}
}

func TestUserSourcesShowOrigin(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	pushNight(t, st, pool, u, "p1", "n", time.Now().Add(-10*time.Hour).UTC().Truncate(time.Second))
	if err := st.UpsertSources(context.Background(), u, []SourceSeen{{Name: "Garmin Connect", Kind: model.KindSleep, LastSeen: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	got, err := st.UserSources(context.Background(), u, time.Now().Add(-48*time.Hour))
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	seen := map[string]string{}
	for _, s := range got {
		seen[s.Name] = s.Origin
	}
	if seen["Garmin Connect"] != "healthkit" || seen["ryft-direct-fake"] != "direct" {
		t.Fatalf("origins %v", seen)
	}
}

// A parsed notice belongs to the account and consent that admitted its inbox revision.
func TestPermissionsAfterWithdrawalOrRelink(t *testing.T) {
	for _, move := range []bool{false, true} {
		st, pool := testStore(t)
		ctx := t.Context()
		u := newAccount(t, st)
		connectAs(t, st, u, "one")
		store1(t, st, item("permissions", "change", "one", 0, `{"permissions":[]}`))
		id := inboxID(t, pool, "permissions", "change")
		holder, want := u, DirectNoConsent
		if move {
			holder = newAccount(t, st)
			connectAs(t, st, holder, "one")
			want = DirectNotPending
		} else {
			if err := st.RevokeConsent(ctx, u); err != nil {
				t.Fatal(err)
			}
			if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := st.ApplyPermissions(ctx, id, 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, []string{}, true, nil); err != nil || got != want {
			t.Fatalf("old notice: %s %v", got, err)
		}
		rows, err := st.Connections(ctx, holder)
		if err != nil || len(rows) != 1 || rows[0].Status != model.ConnectionConnected || len(rows[0].Permissions) != 2 {
			t.Fatal("old notice changed the current grant")
		}
	}
}

func TestPermissionNoticeOrderAcrossReconnect(t *testing.T) {
	for _, order := range []string{"old first", "new first"} {
		t.Run(order, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := t.Context()
			u := newAccount(t, st)
			connectAs(t, st, u, "one")
			store1(t, st, item("permissions", "account", "one", 0, `{"permissions":[]}`))
			oldID := inboxID(t, pool, "permissions", "account")
			if _, err := st.Disconnect(ctx, u, testProvider, nil); err != nil {
				t.Fatal(err)
			}
			ticket := callback(t, st, u, "one", 100)
			// Leave room for a change after the exchange but before confirm.
			exchange := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
			if _, err := pool.Exec(ctx, `UPDATE connection_pending SET created_at=$2 WHERE user_id=$1`, u, exchange); err != nil {
				t.Fatal(err)
			}
			if _, err := confirm(st, u, ticket, 100); err != nil {
				t.Fatal(err)
			}
			if got, err := st.ApplyPermissions(ctx, oldID, 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, nil, true, nil); err != nil || got != DirectNotPending {
				t.Fatal("an old inbox event survived disconnect")
			}
			check := func(at time.Time, status string, n int) {
				t.Helper()
				if countRows(t, pool, `SELECT count(*) FROM connections WHERE user_id=$1 AND permissions_at=$2 AND status=$3 AND cardinality(permissions)=$4`, u, at, status, n) != 1 {
					t.Fatal("unexpected permission timestamp, status or list")
				}
			}
			check(exchange, "connected", 2)
			notice := func(version int64, payload string, missing bool, want DirectOutcome) {
				t.Helper()
				if got := store1(t, st, item("permissions", "account", "one", version, payload)); got != HookStored && got != HookUpdated {
					t.Fatalf("notice intake: %s", got)
				}
				id := inboxID(t, pool, "permissions", "account")
				row, err := st.InboxRow(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				perms := fake.New("").Required()
				if missing {
					perms = nil
				}
				apply := func() DirectOutcome {
					t.Helper()
					got, err := st.ApplyPermissions(ctx, id, row.Revision, u, testProvider, policy, model.ConnectGate{Policy: policy}, perms, missing, nil)
					if err != nil {
						t.Fatal(err)
					}
					return got
				}
				if got := apply(); got != want || apply() != DirectNotPending {
					t.Fatalf("notice got %s, want %s and a no-op replay", got, want)
				}
				if want == "stale" && countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE id=$1 AND state='dropped' AND error='stale' AND payload IS NULL`, id) != 1 {
					t.Fatal("stale payload was retained")
				}
			}
			older := exchange.Unix() - 1
			newer := exchange.Add(time.Second)
			if order == "old first" {
				notice(older, `{"v":1}`, true, "stale")
				notice(exchange.Unix(), `{"v":2}`, true, "stale")
				check(exchange, "connected", 2)
			}
			notice(newer.Unix(), `{"v":3}`, true, DirectApplied)
			if order == "new first" {
				if got := store1(t, st, item("permissions", "account", "one", older, `{"v":1}`)); got != HookStale {
					t.Fatal("old notice replaced a newer revision")
				}
			}
			notice(newer.Unix(), `{"v":4}`, false, "stale")
			check(newer, "needs_reauth", 0)
			// A zero version follows arrival order even after a versioned notice.
			notice(0, `{"v":5}`, false, DirectApplied)
			notice(0, `{"v":6}`, true, DirectApplied)
			if countRows(t, pool, `SELECT count(*) FROM connections WHERE user_id=$1 AND status='needs_reauth' AND permissions_at>$2`, u, newer) != 1 {
				t.Fatal("unversioned notices did not follow arrival order")
			}
		})
	}
}

// A reconnect of the same provider account while the link is live: a notice between the exchange and the confirm is
// newer than the exchange's list, so the confirm keeps it and its suspension (review of #463, A4).
func TestConfirmKeepsNewerNoticeOfSameAccount(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u := newAccount(t, st)
	connectAs(t, st, u, "one")
	exchange := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	if _, err := pool.Exec(ctx, `UPDATE connections SET permissions_at=$2 WHERE user_id=$1`, u, exchange.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	ticket := callback(t, st, u, "one", 100)
	if _, err := pool.Exec(ctx, `UPDATE connection_pending SET created_at=$2 WHERE user_id=$1`, u, exchange); err != nil {
		t.Fatal(err)
	}
	newer := exchange.Add(time.Second)
	if got := store1(t, st, item("permissions", "account", "one", newer.Unix(), `{"v":1}`)); got != HookStored {
		t.Fatalf("notice intake: %s", got)
	}
	id := inboxID(t, pool, "permissions", "account")
	row, err := st.InboxRow(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.ApplyPermissions(ctx, id, row.Revision, u, testProvider, policy, model.ConnectGate{Policy: policy}, nil, true, nil); err != nil || got != DirectApplied {
		t.Fatalf("notice got %s, %v", got, err)
	}
	if _, err := confirm(st, u, ticket, 100); err != nil {
		t.Fatal(err)
	}
	if countRows(t, pool, `SELECT count(*) FROM connections WHERE user_id=$1 AND permissions_at=$2 AND status='needs_reauth'
		AND status_reason='permissions' AND cardinality(permissions)=0`, u, newer) != 1 {
		t.Fatal("the confirm overwrote a newer permissions notice of the same provider account")
	}
}
