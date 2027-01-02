package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
)

// The erasure after a withdrawal (D442) and the data a Garmin connection delivers: the direct rows, the inbox in every
// state (held included, D452), deliveries during and after the erasure, and the link that stays. Postgres-backed like
// the rest of the package; every fixture is synthetic.

// eraseGarminAccount is the synthetic provider account of these tests.
const eraseGarminAccount = "synthetic-erase"

// garminRecord stores one Garmin delivery through the hook as the receiver does and answers the record the consumer
// would apply (no rows yet). want is the hook's outcome.
func garminRecord(t *testing.T, st *Store, kind, rec string, version int64, want HookOutcome) DirectRecord {
	t.Helper()
	covers := garmin.New(garmin.Config{}).Covers
	gate := model.ConnectGate{Policy: policy}
	it := HookItem{Kind: kind, ProviderUserID: eraseGarminAccount, RecordID: rec, Version: version, Payload: []byte(`{}`), Covers: covers}
	var ev model.InboxReceivedEvent
	outs, err := st.StoreInbox(context.Background(), "garmin", policy, gate, []HookItem{it}, func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
	if err != nil || len(outs) != 1 || outs[0] != want {
		t.Fatalf("store %s %s: %v %v, want %s", kind, rec, outs, err, want)
	}
	return DirectRecord{Gate: gate, Covers: covers, UserID: ev.UserID, InboxID: ev.InboxID, Revision: ev.Revision, Provider: "garmin",
		Kind: kind, RecordID: rec, MinPolicy: policy, Loc: time.UTC}
}

// garminLinked is an account with a consent and a Garmin link that shares health and activity data.
func garminLinked(t *testing.T, st *Store, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	u := newAccount(t, st)
	linkGarmin(t, st, u, eraseGarminAccount)
	if _, err := pool.Exec(context.Background(), `UPDATE connections SET permissions='{HEALTH_EXPORT,ACTIVITY_EXPORT}' WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	return u
}

// applyGarmin stores the record's rows as the consumer's apply does and wants outcome.
func applyGarmin(t *testing.T, st *Store, r DirectRecord, want DirectOutcome) {
	t.Helper()
	got, err := st.ApplyDirect(context.Background(), r)
	if err != nil || got.Outcome != want {
		t.Fatalf("apply %s %s: %+v %v, want %s", r.Kind, r.RecordID, got, err, want)
	}
}

// inboxStates counts the account's inbox rows per state.
func inboxStates(t *testing.T, pool *pgxpool.Pool, u uuid.UUID) map[string]int {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT state, count(*)::int FROM provider_inbox WHERE user_id=$1 GROUP BY state`, u)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	var state string
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&state, &n}, func() error { out[state] = n; return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

// garminLink is the link row as one comparable text, without last_data_at.
func garminLink(t *testing.T, pool *pgxpool.Pool, u uuid.UUID) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `SELECT concat_ws('|', c.status, c.provider_user_id, array_to_string(c.permissions, ','),
		c.policy_version, c.connected_at, (SELECT count(*) FROM connection_tokens k WHERE k.user_id=c.user_id AND k.provider=c.provider))
		FROM connections c WHERE c.user_id=$1 AND c.provider='garmin'`, u).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func lastDataSet(t *testing.T, pool *pgxpool.Pool, u uuid.UUID) bool {
	t.Helper()
	return count(t, pool, `SELECT count(*) FROM connections WHERE user_id=$1 AND provider='garmin' AND last_data_at IS NOT NULL`, u) == 1
}

// A withdrawal with Garmin data in samples, sleep and the sources and inbox rows held, pending, failed, dropped and
// processed: the erasure removes all of it and keeps the link, with last_data_at cleared. A delivery after the
// withdrawal, one that arrives while the erasure runs and a consumer apply in flight store nothing, and neither does a
// redelivery after the erasure, also once the user consents again (classes 1 and 4).
func TestErasureCoversGarminDeliveries(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	u := garminLinked(t, root, pool)
	night := time.Now().Add(-10 * time.Hour).UTC().Truncate(time.Second)

	hrv := garminRecord(t, root, "hrv", "r-hrv", 1, HookStored)
	hrv.Samples = []model.Sample{{Type: "hrv_rmssd", Start: night, End: night, Value: 41, Unit: "ms"}}
	applyGarmin(t, root, hrv, DirectApplied)
	sleep := garminRecord(t, root, "sleep", "r-sleep", 1, HookStored)
	sleep.NightState = model.RecordFinal
	sleep.Sleep = []model.SleepSegment{{Start: night, End: night.Add(2 * time.Hour), Stage: "core"}}
	applyGarmin(t, root, sleep, DirectApplied)
	if o, err := root.HoldDirect(ctx, garminRecord(t, root, "hrv", "r-held", 1, HookStored)); err != nil || o != DirectHeld {
		t.Fatalf("hold: %s %v", o, err)
	}
	pending := garminRecord(t, root, "daily", "r-pending", 1, HookStored)
	pending.Samples = []model.Sample{{Type: "steps", Start: night, End: night.Add(time.Hour), Value: 900, Unit: "count"}}
	failed := garminRecord(t, root, "activity", "r-failed", 1, HookStored)
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='failed' WHERE id=$1`, failed.InboxID); err != nil {
		t.Fatal(err)
	}
	refused := garminRecord(t, root, "sleep", "r-refused", 1, HookStored)
	refused.Sleep = []model.SleepSegment{{Start: night.Add(3 * time.Hour), End: night.Add(4 * time.Hour), Stage: "deep"}}
	leftover := garminRecord(t, root, "sleep", "r-leftover", 1, HookStored)
	if !lastDataSet(t, pool, u) {
		t.Fatal("the fixture has no last_data_at")
	}
	link := garminLink(t, pool, u)

	if err := api.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='held'`, u); n != 0 {
		t.Fatalf("the withdrawal left %d held rows (D452)", n)
	}
	// A held row an earlier version left behind (the withdrawal deletes the held rows it finds): the erasure removes it too.
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='held', processed_at=now() WHERE id=$1`, leftover.InboxID); err != nil {
		t.Fatal(err)
	}
	// Class 1: a delivery after the withdrawal is not stored, and a record admitted before it is not applied.
	garminRecord(t, root, "hrv", "r-after", 1, HookNoConsent)
	applyGarmin(t, root, refused, DirectNoConsent)

	states := inboxStates(t, pool, u)
	for _, s := range []string{"held", "pending", "failed", "processed", "dropped"} {
		if states[s] == 0 {
			t.Fatalf("the fixture holds no %s inbox row: %v", s, states)
		}
	}
	if s, sl, src := directRows(t, pool, u); s == 0 || sl == 0 || src == 0 {
		t.Fatalf("the fixture holds no direct rows: samples %d sleep %d sources %d", s, sl, src)
	}

	// While the erasure holds the account's lock, a new delivery and the consumer's apply of the pending row both wait;
	// afterwards they find no consent and no row.
	type hookOut struct {
		out []HookOutcome
		err error
	}
	type applyOut struct {
		out DirectResult
		err error
	}
	during, inflight := make(chan hookOut, 1), make(chan applyOut, 1)
	var once sync.Once
	var early error
	afterHealthErasureRows = func() error {
		once.Do(func() {
			go func() {
				it := HookItem{Kind: "sleep", ProviderUserID: eraseGarminAccount, RecordID: "r-during", Version: 1, Payload: []byte(`{}`),
					Covers: garmin.New(garmin.Config{}).Covers}
				out, err := root.StoreInbox(ctx, "garmin", policy, model.ConnectGate{Policy: policy}, []HookItem{it}, nil)
				during <- hookOut{out, err}
			}()
			go func() {
				out, err := root.ApplyDirect(ctx, pending)
				inflight <- applyOut{out, err}
			}()
			select {
			case <-during:
				early = errors.New("a delivery did not wait for the erasure")
			case <-inflight:
				early = errors.New("an apply did not wait for the erasure")
			case <-time.After(300 * time.Millisecond):
			}
		})
		return early
	}
	t.Cleanup(func() { afterHealthErasureRows = nil })
	got, ran, err := api.RunDueHealthErasure(ctx, u, erasureRules)
	afterHealthErasureRows = nil
	if err != nil || !ran {
		t.Fatalf("erasure: ran %v err %v", ran, err)
	}
	if want := int64(len(states)); got["provider_inbox"] < want {
		t.Errorf("provider_inbox counted %d, want at least %d", got["provider_inbox"], want)
	}
	if d := <-during; d.err != nil || len(d.out) != 1 || d.out[0] != HookNoConsent {
		t.Errorf("a delivery during the erasure: %v %v, want no_consent", d.out, d.err)
	}
	if a := <-inflight; a.err != nil || a.out.Outcome != DirectNotPending {
		t.Errorf("an apply in flight during the erasure: %+v %v, want not_pending", a.out, a.err)
	}

	erased := func(when string) {
		t.Helper()
		if n := count(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1`, u); n != 0 {
			t.Errorf("%s: %d inbox rows left: %v", when, n, inboxStates(t, pool, u))
		}
		if s, sl, src := directRows(t, pool, u); s+sl+src != 0 {
			t.Errorf("%s: direct rows left: samples %d sleep %d sources %d", when, s, sl, src)
		}
		if n := count(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1`, u) + count(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1`, u); n != 0 {
			t.Errorf("%s: %d samples or sleep rows left", when, n)
		}
		if lastDataSet(t, pool, u) {
			t.Errorf("%s: last_data_at is set", when)
		}
		if now := garminLink(t, pool, u); now != link {
			t.Errorf("%s: the link changed: %s, was %s", when, now, link)
		}
	}
	erased("after the erasure")

	// Class 4: a redelivery of an applied record, a repeat of the consumer's events and a second run change nothing.
	garminRecord(t, root, "hrv", "r-hrv", 2, HookNoConsent)
	for _, r := range []DirectRecord{hrv, sleep, pending, refused} {
		applyGarmin(t, root, r, DirectNotPending)
	}
	if _, ran, err := api.RunDueHealthErasure(ctx, u, erasureRules); err != nil || ran {
		t.Fatalf("a second run: ran %v err %v", ran, err)
	}
	erased("after redeliveries")
	// A new consent does not replay what was refused or erased: the old events find nothing to apply.
	if err := root.GrantConsent(ctx, u, policy, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []DirectRecord{hrv, sleep, pending, refused} {
		applyGarmin(t, root, r, DirectNotPending)
	}
	erased("after a new consent")
}

// Class 6: an erasure that fails leaves the Garmin data and the link's last_data_at as they were (one transaction) and
// the job pending; the retry erases it.
func TestAFailedErasureKeepsGarminDataUntilTheRetry(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	u := garminLinked(t, root, pool)
	night := time.Now().Add(-10 * time.Hour).UTC().Truncate(time.Second)
	hrv := garminRecord(t, root, "hrv", "r-hrv", 1, HookStored)
	hrv.Samples = []model.Sample{{Type: "hrv_rmssd", Start: night, End: night, Value: 41, Unit: "ms"}}
	applyGarmin(t, root, hrv, DirectApplied)
	garminRecord(t, root, "daily", "r-pending", 1, HookStored)
	failed := garminRecord(t, root, "activity", "r-failed", 1, HookStored)
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='failed' WHERE id=$1`, failed.InboxID); err != nil {
		t.Fatal(err)
	}
	if err := api.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	states := inboxStates(t, pool, u)
	samples, sleep, sources := directRows(t, pool, u)
	link := garminLink(t, pool, u)
	if !lastDataSet(t, pool, u) || samples == 0 || states["pending"] == 0 || states["failed"] == 0 {
		t.Fatalf("fixture: last_data_at %v, samples %d, inbox %v", lastDataSet(t, pool, u), samples, states)
	}

	afterHealthErasureRows = func() error { return errors.New("injected failure") }
	t.Cleanup(func() { afterHealthErasureRows = nil })
	if _, ran, err := api.RunDueHealthErasure(ctx, u, erasureRules); err == nil || ran {
		t.Fatalf("a failing run: ran %v err %v", ran, err)
	}
	afterHealthErasureRows = nil
	if now := inboxStates(t, pool, u); len(now) != len(states) || now["pending"] != states["pending"] || now["failed"] != states["failed"] ||
		now["processed"] != states["processed"] {
		t.Errorf("a failed erasure changed the inbox: %v, was %v", now, states)
	}
	if s, sl, src := directRows(t, pool, u); s != samples || sl != sleep || src != sources {
		t.Errorf("a failed erasure changed the direct rows: %d %d %d, was %d %d %d", s, sl, src, samples, sleep, sources)
	}
	if !lastDataSet(t, pool, u) || garminLink(t, pool, u) != link {
		t.Error("a failed erasure changed the link")
	}
	if list, err := api.DueHealthErasures(ctx, 10); err != nil || len(list) != 1 || list[0].User != u {
		t.Fatalf("due after the failure: %v %v", list, err)
	}

	if _, ran, err := api.RunDueHealthErasure(ctx, u, erasureRules); err != nil || !ran {
		t.Fatalf("retry: ran %v err %v", ran, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1`, u); n != 0 {
		t.Errorf("inbox rows left after the retry: %d", n)
	}
	if s, sl, src := directRows(t, pool, u); s+sl+src != 0 || lastDataSet(t, pool, u) || garminLink(t, pool, u) != link {
		t.Errorf("after the retry: direct rows %d %d %d, last_data_at %v", s, sl, src, lastDataSet(t, pool, u))
	}
}
