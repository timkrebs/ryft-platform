package store

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
)

// garminPolicy is the first text naming Garmin itself; the general list does not cover it (D455).
const garminPolicy = "2026-12-23"

// newGarminAccount is an account whose current grant names Garmin.
func newGarminAccount(t *testing.T, st *Store) uuid.UUID {
	t.Helper()
	u := newAccount(t, st)
	if err := st.GrantConsent(t.Context(), u, garminPolicy, nil); err != nil {
		t.Fatal(err)
	}
	return u
}

func linkGarmin(t *testing.T, st *Store, u uuid.UUID, account string) {
	t.Helper()
	hash := connect.Hash(connect.NewTicket())
	if err := st.PutPendingCapped(t.Context(), Pending{UserID: u, Provider: "garmin", ProviderUserID: account, Permissions: []string{"HEALTH_EXPORT"}, AccessEnc: []byte("synthetic"), RefreshEnc: []byte("synthetic"), RefreshDue: time.Now().Add(time.Hour), ConfirmHash: hash, Expires: time.Now().Add(StateTTL)}, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ConfirmConnection(t.Context(), ConfirmIn{UserID: u, Provider: "garmin", TicketHash: hash, Cap: 100, PolicyVersion: policy, Reseal: identityReseal}); err != nil {
		t.Fatal(err)
	}
}

func garminDelivery(t *testing.T, st *Store, account string, v int, want HookOutcome) DirectRecord {
	t.Helper()
	items, err := garmin.SplitPush("daily", fmt.Appendf(nil, `{"dailies":[{"userId":%q,"summaryId":"shared","changeTimeInSeconds":%d,"steps":%d,"startTimeInSeconds":1700000000}]}`, account, v, v))
	if err != nil || len(items) != 1 {
		t.Fatal("split")
	}
	it := items[0]
	var ev model.InboxReceivedEvent
	covers := garmin.New(garmin.Config{}).Covers
	out, err := st.StoreInbox(t.Context(), "garmin", garminPolicy, model.ConnectGate{Policy: garminPolicy}, []HookItem{{Kind: it.Kind, RecordID: it.RecordID, ProviderUserID: it.ProviderUserID, Version: it.Version, Payload: it.Payload, Covers: covers}}, func(_ pgx.Tx, e model.InboxReceivedEvent) error {
		if ev.InboxID != 0 {
			t.Error("event repeated")
		}
		ev = e
		return nil
	})
	if err != nil || len(out) != 1 || out[0] != want || (ev.InboxID != 0) != (want == HookStored || want == HookUpdated) {
		t.Fatalf("outcome %v want %s, error %v", out, want, err)
	}
	return DirectRecord{Gate: model.ConnectGate{Policy: garminPolicy}, UserID: ev.UserID, InboxID: ev.InboxID, Revision: ev.Revision, Kind: it.Kind, Provider: "garmin", MinPolicy: garminPolicy, Covers: covers}
}

func TestGarminRevisions(t *testing.T) {
	st, _ := testStore(t)
	for i, reverse := range []bool{false, true} {
		u := newGarminAccount(t, st)
		account := fmt.Sprint("synthetic-", i)
		linkGarmin(t, st, u, account)
		first, second, want := 1, 2, HookUpdated
		if reverse {
			first, second, want = 2, 1, HookStale
		}
		r := garminDelivery(t, st, account, first, HookStored)
		if r.UserID != u || r.Revision != 1 {
			t.Fatal("wrong owner or revision")
		}
		garminDelivery(t, st, account, first, HookDuplicate)
		next := garminDelivery(t, st, account, second, want)
		if !reverse {
			if next.InboxID != r.InboxID || next.Revision != 2 {
				t.Fatal("new row for update")
			}
			if o, err := st.HoldDirect(t.Context(), r); err != nil || o != DirectNotPending {
				t.Fatal("held obsolete revision")
			}
			r = next
		}
		garminDelivery(t, st, account, 2, HookDuplicate)
		if row, err := st.InboxRow(t.Context(), r.InboxID); err != nil || row.Version != 2 {
			t.Fatal("wrong version")
		}
	}
}

func TestGarminHoldLifecycle(t *testing.T) {
	for _, op := range []string{"withdraw", "permission", "disconnect", "delete", "move", "replace", "purge"} {
		t.Run(op, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := t.Context()
			u := newGarminAccount(t, st)
			linkGarmin(t, st, u, "owner")
			r := garminDelivery(t, st, "owner", 1, HookStored)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			exec := func(sql string) { t.Helper(); _, err := pool.Exec(ctx, sql); must(err) }
			hold := func(want DirectOutcome) {
				t.Helper()
				o, err := st.HoldDirect(ctx, r)
				must(err)
				if o != want {
					t.Fatalf("got %s want %s", o, want)
				}
			}
			switch op {
			case "withdraw":
				must(st.RevokeConsent(ctx, u))
				garminDelivery(t, st, "owner", 2, HookNoConsent)
				must(st.GrantConsent(ctx, u, garminPolicy, nil))
				hold(DirectNoConsent)
			case "permission":
				exec("UPDATE connections SET permissions='{}'")
				garminDelivery(t, st, "owner", 2, HookNotShared)
				hold(DirectNotShared)
			default:
				hold(DirectHeld)
			}
			hold(DirectNotPending)
			row, err := st.InboxRow(ctx, r.InboxID)
			must(err)
			if op == "withdraw" || op == "permission" {
				if row.State != "dropped" || len(row.Payload) > 0 {
					t.Error("payload retained")
				}
				return
			}
			if row.State != "held" || len(row.Payload) == 0 {
				t.Fatal("missing held payload")
			}
			switch op {
			case "disconnect":
				_, err := st.Disconnect(ctx, u, "garmin", nil)
				must(err)
			case "delete":
				must(st.DeleteUser(ctx, u))
				// The grant is queued for the provider's sign-off (api's tick attempts it, D257).
				if q, err := st.UserDeregistrations(ctx, u); err != nil || len(q) != 1 || q[0].Provider != "garmin" || q[0].Reason != "account_deleted" || len(q[0].AccessEnc) == 0 {
					t.Fatalf("deregistration after the account deletion: %+v %v", q, err)
				}
			case "move":
				other := newGarminAccount(t, st)
				linkGarmin(t, st, other, "owner")
				if garminDelivery(t, st, "owner", 1, HookStored).UserID != other {
					t.Error("misdirected")
				}
			case "replace":
				linkGarmin(t, st, u, "replacement")
				garminDelivery(t, st, "owner", 2, HookUnknownUser)
			case "purge":
				exec("UPDATE provider_inbox SET received_at=now()-interval '13 days'")
				ages, err := st.InboxAges(ctx)
				must(err)
				if ages.Pending != 0 || ages.FailedRows != 0 || ages.Held < 12*86400 {
					t.Error("age")
				}
				n, err := st.RepublishInbox(ctx, 10, func(pgx.Tx, model.InboxReceivedEvent) error { t.Error("republished"); return nil })
				must(err)
				if n != 0 {
					t.Error("republished")
				}
				expired, err := st.ExpireInbox(ctx, 10)
				must(err)
				if expired != 0 {
					t.Error("expired")
				}
				purged, err := st.PurgeInbox(ctx, 10)
				must(err)
				if purged["held"] != 0 {
					t.Error("purged early")
				}
				exec("UPDATE provider_inbox SET received_at=now()-interval '15 days'")
				purged, err = st.PurgeInbox(ctx, 10)
				must(err)
				if purged["held"] != 1 {
					t.Error("not purged")
				}
			}
			hold(DirectNotPending)
			if _, err := st.InboxRow(ctx, r.InboxID); !errors.Is(err, ErrNotFound) {
				t.Error("old row survived")
			}
		})
	}
}

func TestGarminShapesOnlyRequestedAccount(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u, other := newGarminAccount(t, st), newGarminAccount(t, st)
	linkGarmin(t, st, u, "synthetic-one")
	linkGarmin(t, st, other, "synthetic-two")
	rec := garminDelivery(t, st, "synthetic-one", 1, HookStored)
	garminDelivery(t, st, "synthetic-two", 1, HookStored)
	checkFailed := func(want int, parseFailures bool) {
		t.Helper()
		n := 0
		err := st.ReadGarminShapes(ctx, u, parseFailures, func(k string, payload []byte) error {
			n++
			if k != "daily" || !bytes.Contains(payload, []byte("synthetic-one")) {
				t.Error("wrong row")
			}
			return nil
		})
		if err != nil || n != want {
			t.Fatal("selection")
		}
	}
	check := func(want int) { t.Helper(); checkFailed(want, false) }
	check(1)
	checkFailed(0, true)
	if o, err := st.HoldDirect(ctx, rec); err != nil || o != DirectHeld {
		t.Fatal("hold")
	}
	check(1)
	checkFailed(0, true)
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='failed', error='expired' WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	check(1)
	checkFailed(0, true)
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET error='parse' WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	check(1)
	checkFailed(1, true)
	if err := st.DeleteUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	check(0)
	checkFailed(0, true)
}

// The shapes read runs only in a READ ONLY transaction (D468): a writable one is refused before any read, and a
// write in the same transaction fails with read_only_sql_transaction (25006).
func TestGarminShapesReadOnlyTransaction(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u := newGarminAccount(t, st)
	linkGarmin(t, st, u, "synthetic-one")
	garminDelivery(t, st, "synthetic-one", 1, HookStored)
	visits := 0
	visit := func(string, []byte) error { visits++; return nil }

	rw, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := GarminShapes(ctx, rw, u, false, visit); !errors.Is(err, ErrNotReadOnly) || visits != 0 {
		t.Fatalf("writable transaction: %v, %d visits", err, visits)
	}
	_ = rw.Rollback(ctx)

	ro, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Rollback(ctx) }()
	if err := GarminShapes(ctx, ro, u, false, visit); err != nil || visits != 1 {
		t.Fatalf("read-only transaction: %v, %d visits", err, visits)
	}
	_, err = ro.Exec(ctx, `UPDATE provider_inbox SET error='parse' WHERE user_id=$1`, u)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("write in the shapes transaction: %v", err)
	}
}

func garminInboxItem(t *testing.T, st *Store, kind string) DirectRecord {
	t.Helper()
	covers := garmin.New(garmin.Config{}).Covers
	it := HookItem{Kind: kind, ProviderUserID: "synthetic-owner", RecordID: "synthetic-key", Payload: []byte("{}"), Covers: covers}
	var ev model.InboxReceivedEvent
	outs, err := st.StoreInbox(t.Context(), "garmin", garminPolicy, model.ConnectGate{Policy: garminPolicy}, []HookItem{it}, func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
	if err != nil || len(outs) != 1 || outs[0] != HookStored || ev.InboxID == 0 {
		t.Fatalf("store %s: %v %v", kind, outs, err)
	}
	return DirectRecord{Gate: model.ConnectGate{Policy: garminPolicy}, UserID: ev.UserID, InboxID: ev.InboxID, Revision: ev.Revision, Kind: kind, Provider: "garmin", MinPolicy: garminPolicy, Covers: covers}
}

func TestGarminHeldWithdrawal(t *testing.T) {
	for _, op := range []string{"consent", "permissions", "stale"} {
		t.Run(op, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := t.Context()
			u := newGarminAccount(t, st)
			linkGarmin(t, st, u, "synthetic-owner")
			if _, err := pool.Exec(ctx, `UPDATE connections SET permissions='{HEALTH_EXPORT,ACTIVITY_EXPORT}' WHERE user_id=$1`, u); err != nil {
				t.Fatal(err)
			}
			// Seed both permission groups directly, including a kind currently disabled at the receiver.
			for _, kind := range []string{"hrv", "activity"} {
				r := garminInboxItem(t, st, kind)
				if o, err := st.HoldDirect(ctx, r); err != nil || o != DirectHeld {
					t.Fatalf("hold %s: %v %v", kind, o, err)
				}
			}
			notice := garminInboxItem(t, st, "permissions")
			garminInboxItem(t, st, "deregistration")
			want, activity := 0, 0
			switch op {
			case "stale":
				if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET version=1 WHERE id=$1`, notice.InboxID); err != nil {
					t.Fatal(err)
				}
				if o, err := st.ApplyPermissions(ctx, notice.InboxID, notice.Revision, u, "garmin", policy, notice.Gate, nil, true, notice.Covers); err != nil || o != DirectStale {
					t.Fatalf("stale notice: %v %v", o, err)
				}
				want, activity = 1, 1
			case "consent":
				if err := st.RevokeConsent(ctx, u); err != nil {
					t.Fatal(err)
				}
			case "permissions":
				if o, err := st.ApplyPermissions(ctx, notice.InboxID, notice.Revision, u, "garmin", policy, notice.Gate, []string{"HEALTH_EXPORT"}, false, notice.Covers); err != nil || o != DirectApplied {
					t.Fatalf("permissions: %v %v", o, err)
				}
				want = 1
			}
			if countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND state='held' AND kind='hrv'`, u) != want ||
				countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND kind='activity'`, u) != activity ||
				countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND kind IN ('permissions','deregistration')`, u) != 2 {
				t.Fatal("withdrawal deleted the wrong rows")
			}
		})
	}
}

func TestGarminDeregistrationMove(t *testing.T) {
	st, _ := testStore(t)
	ctx := t.Context()
	first, second := newGarminAccount(t, st), newGarminAccount(t, st)
	linkGarmin(t, st, first, "synthetic-owner")
	n := garminInboxItem(t, st, "deregistration")
	apply := func(want DirectOutcome) {
		t.Helper()
		if r, err := st.ApplyDeregistration(ctx, n.InboxID, n.Revision, first, "garmin", policy, n.Gate, nil); err != nil || r.Outcome != want {
			t.Fatalf("deregistration: %v %v", r.Outcome, err)
		}
	}
	apply(DirectApplied)
	linkGarmin(t, st, second, "synthetic-owner")
	next := garminInboxItem(t, st, "deregistration")
	apply(DirectNotPending)
	if next.UserID != second || next.InboxID == n.InboxID {
		t.Fatal("notice reused after move")
	}
}

func TestGarminHoldUpdatesLastData(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u := newGarminAccount(t, st)
	linkGarmin(t, st, u, "synthetic-owner")
	r := garminInboxItem(t, st, "hrv")
	if o, err := st.HoldDirect(ctx, r); err != nil || o != DirectHeld {
		t.Fatal("hold")
	}
	if countRows(t, pool, `SELECT count(*) FROM connections c JOIN provider_inbox p USING (user_id,provider)
		WHERE c.user_id=$1 AND c.last_data_at=p.processed_at AND p.state='held'`, u) != 1 {
		t.Fatal("held row did not advance last data")
	}
}

func TestGarminCannotHoldLinkNotices(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u := newGarminAccount(t, st)
	linkGarmin(t, st, u, "synthetic-owner")
	for _, kind := range []string{"permissions", "deregistration"} {
		r := garminInboxItem(t, st, kind)
		if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='held' WHERE id=$1`, r.InboxID); err == nil {
			t.Errorf("allowed held %s", kind)
		}
	}
}

func TestConnectPreviewPermissions(t *testing.T) {
	st, _ := testStore(t)
	ctx := t.Context()
	owner, other := newAccount(t, st), newAccount(t, st)
	gate := model.ConnectGate{Policy: "2026-12-17", Preview: true}
	const minPolicy = "2026-12-08"
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagConnectGarmin, Enabled: true, AllowUserIDs: []uuid.UUID{owner}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		account string
		user    uuid.UUID
		want    DirectOutcome
	}{{"synthetic-owner", owner, DirectApplied}, {"synthetic-other", other, DirectNoConsent}} {
		t.Run(tc.account, func(t *testing.T) {
			linkGarmin(t, st, tc.user, tc.account)
			if err := st.GrantConsent(ctx, tc.user, gate.Policy, nil); err != nil {
				t.Fatal(err)
			}
			it := item(connect.KindPermissions, tc.account, tc.account, 0, `{}`)
			var ev model.InboxReceivedEvent
			out, err := st.StoreInbox(ctx, "garmin", minPolicy, gate, []HookItem{it}, func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
			if err != nil || len(out) != 1 || out[0] != HookStored || ev.UserID != tc.user {
				t.Fatalf("store permissions: %v %v", out, err)
			}
			got, err := st.ApplyPermissions(ctx, ev.InboxID, ev.Revision, tc.user, "garmin", minPolicy, gate, nil, true, garmin.New(garmin.Config{}).Covers)
			if err != nil || got != tc.want {
				t.Fatalf("permissions: %v %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestConnectPreviewWriteAndRefresh(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	owner, other := newAccount(t, st), newAccount(t, st)
	const account = "synthetic-owner"
	linkGarmin(t, st, owner, account)
	g := model.ConnectGate{Policy: "2026-12-17", Preview: true}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	flag := func(enabled bool, pct int, users ...uuid.UUID) {
		t.Helper()
		_, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagConnectGarmin, Enabled: enabled, RolloutPct: pct, AllowUserIDs: users})
		must(err)
	}
	delivery := func(kind, key string, want HookOutcome) DirectRecord {
		t.Helper()
		it := item(kind, key, account, 1, `{}`)
		it.Covers = garmin.New(garmin.Config{}).Covers
		var ev model.InboxReceivedEvent
		out, err := st.StoreInbox(ctx, "garmin", "2026-12-08", g, []HookItem{it}, func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
		must(err)
		if len(out) != 1 || out[0] != want || (ev.InboxID != 0) != (want == HookStored) {
			t.Fatalf("%s: %v, want %s", key, out, want)
		}
		return DirectRecord{Gate: g, UserID: ev.UserID, InboxID: ev.InboxID, Revision: ev.Revision, Provider: "garmin", Kind: kind, MinPolicy: "2026-12-08", Covers: it.Covers}
	}
	hold := func(r DirectRecord, want DirectOutcome) {
		t.Helper()
		out, err := st.HoldDirect(ctx, r)
		must(err)
		if out != want {
			t.Fatalf("hold: %s, want %s", out, want)
		}
	}
	claim := func(n int) []RefreshDue {
		t.Helper()
		_, err := pool.Exec(ctx, "UPDATE connection_tokens SET refresh_due_at=now()")
		must(err)
		due, err := st.ClaimRefreshes(ctx, 10, g)
		must(err)
		if len(due) != n || n == 1 && (due[0].UserID != owner || due[0].Provider != "garmin") {
			t.Fatalf("unexpected refresh claim, got %d links", len(due))
		}
		return due
	}
	flag(true, 0, owner)
	delivery(connect.KindHRV, "old", HookNoConsent)
	for _, u := range []uuid.UUID{owner, other} {
		must(st.GrantConsent(ctx, u, g.Policy, nil))
	}
	// Another provider for the very same user cannot use the preview in a mixed claim.
	connectAs(t, st, owner, "synthetic-other-provider")
	for _, tc := range []struct {
		enabled bool
		pct     int
		users   []uuid.UUID
	}{
		{false, 0, []uuid.UUID{owner}}, {true, 0, nil}, {true, 1, []uuid.UUID{owner}},
		{true, 0, []uuid.UUID{owner, other}}, {true, 0, []uuid.UUID{other}},
	} {
		flag(tc.enabled, tc.pct, tc.users...)
		ok, err := st.ConnectPreviewAccount(ctx, owner)
		must(err)
		if ok {
			t.Fatal("admitted an invalid cohort")
		}
		delivery(connect.KindSleep, "invalid", HookNoConsent)
		claim(0)
	}
	must(st.DeleteFlag(ctx, model.FlagConnectGarmin))
	delivery(connect.KindSleep, "absent", HookNoConsent)
	flag(true, 0, owner)
	if ok, err := st.ConnectPreviewAccount(ctx, owner); err != nil || !ok {
		t.Fatal("sole account not recognized")
	}
	delivery(connect.KindDaily, "daily", HookNoConsent)
	for _, kind := range []string{connect.KindSleep, connect.KindHRV} {
		r := delivery(kind, kind, HookStored)
		hold(r, DirectHeld)
		hold(r, DirectNotPending)
	}
	stale := delivery(connect.KindSleep, "queued", HookStored)
	d := claim(1)[0]
	check := func(want bool) {
		t.Helper()
		ok, err := st.RefreshConsentCurrent(ctx, owner, d.ConsentID, d.Provider, g)
		must(err)
		if ok != want {
			t.Fatalf("pre-call check = %v", ok)
		}
	}
	check(true)
	flag(true, 0, other)
	hold(stale, DirectNoConsent)
	check(false)
	delivery(connect.KindSleep, "removed", HookNoConsent)
	claim(0)
	flag(true, 0, owner)
	g.Preview = false
	delivery(connect.KindSleep, "off", HookNoConsent)
	claim(0)
	check(false)
	if countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE state='held'`) != 2 {
		t.Fatal("turning off the preview erased holds")
	}
	g.Preview = true
	changed := delivery(connect.KindSleep, "changed", HookStored)
	must(st.GrantConsent(ctx, owner, "2026-12-08", nil))
	hold(changed, DirectNoConsent) // Latest grant changed without revoking the admitting grant.
	check(false)
	must(st.GrantConsent(ctx, owner, g.Policy, nil))
	pending := delivery(connect.KindHRV, "withdraw", HookStored)
	must(st.RevokeConsent(ctx, owner))
	delivery(connect.KindSleep, "withdrawn", HookNoConsent)
	claim(0)
	if countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE state='held'`) != 0 {
		t.Fatal("withdrawal retained holds")
	}
	must(st.GrantConsent(ctx, owner, g.Policy, nil))
	hold(pending, DirectNoConsent)
	before := delivery(connect.KindHRV, "before", HookStored)
	g.Policy = garminPolicy // the text naming Garmin is published (D455)
	delivery(connect.KindHRV, "published", HookNoConsent)
	claim(0)
	must(st.GrantConsent(ctx, owner, g.Policy, nil))
	before.Gate = g
	hold(before, DirectNoConsent) // The original grant is still a preview grant.
	flag(false, 0, owner)         // Normal-path data and refresh eligibility no longer depend on the preview.
	hold(delivery(connect.KindHRV, "named", HookStored), DirectHeld)
	claim(1) // The Garmin text names Garmin only: the other provider's link is not refreshed under it.
	flag(true, 0, owner)
	g.Policy = "2026-12-17"
	linkGarmin(t, st, other, account)
	delivery(connect.KindHRV, "moved", HookNoConsent)
	claim(0)
}
