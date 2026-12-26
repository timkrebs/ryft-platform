package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
)

// The Garmin path as it runs once privacy 2026-12-23 is in force with the preview off (D466): the gate names Garmin
// by its own list, no allow-list account is involved. Synthetic link notices and empty payloads only: the decoder's
// field names and what the data becomes in the day reads are not tested here (they wait on the decoder PR).

var goLiveGate = model.ConnectGate{Policy: garminPolicy}

// goLiveItem stores one item for the synthetic Garmin user and returns the record the consumer would hold or apply.
func goLiveItem(t *testing.T, st *Store, account, kind, rec string, want HookOutcome) DirectRecord {
	t.Helper()
	covers := garmin.New(garmin.Config{}).Covers
	it := HookItem{Kind: kind, RecordID: rec, ProviderUserID: account, Payload: []byte("{}"), Covers: covers}
	var ev model.InboxReceivedEvent
	out, err := st.StoreInbox(t.Context(), "garmin", garminPolicy, goLiveGate, []HookItem{it}, func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
	if err != nil || len(out) != 1 || out[0] != want {
		t.Fatalf("store %s/%s: %v %v, want %s", kind, rec, out, err, want)
	}
	if (ev.InboxID != 0) != (want == HookStored || want == HookUpdated) {
		t.Fatalf("store %s/%s: event %+v for outcome %s", kind, rec, ev, want)
	}
	return DirectRecord{Gate: goLiveGate, UserID: ev.UserID, InboxID: ev.InboxID, Revision: ev.Revision, Kind: kind, Provider: "garmin", MinPolicy: garminPolicy, Covers: covers}
}

// goLiveConfirm runs the callback's pending write and the confirm for a Garmin account under cap 100 and the
// policy in force, and returns the confirm's outcome.
func goLiveConfirm(t *testing.T, st *Store, u uuid.UUID, account string) ConfirmOut {
	t.Helper()
	hash := connect.Hash(connect.NewTicket())
	if err := st.PutPendingCapped(t.Context(), Pending{UserID: u, Provider: "garmin", ProviderUserID: account, Permissions: []string{"HEALTH_EXPORT"},
		AccessEnc: []byte("synthetic-a"), RefreshEnc: []byte("synthetic-r"), RefreshDue: time.Now().Add(time.Hour), ConfirmHash: hash,
		Expires: time.Now().Add(StateTTL)}, 100); err != nil {
		t.Fatal(err)
	}
	out, err := st.ConfirmConnection(t.Context(), ConfirmIn{UserID: u, Provider: "garmin", TicketHash: hash, Cap: 100, PolicyVersion: garminPolicy, Reseal: identityReseal})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	return out
}

func directGarminSample(t *testing.T, st *Store, u uuid.UUID) {
	t.Helper()
	if _, err := st.pool.Exec(t.Context(), `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor)
		VALUES ($1,'hrv_rmssd',now()-interval '2 hours',now()-interval '2 hours',50,'ms',$2,'direct','garmin')`, u, connect.SourceName("garmin")); err != nil {
		t.Fatal(err)
	}
}

// Case 3: a permissions notice is stored on the connection; a withdrawn ACTIVITY_EXPORT refuses activities
// (not_shared, at the hook and for one already waiting) while the HEALTH_EXPORT kinds stay accepted.
func TestGarminPermissionWithdrawnForOneKind(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u := newGarminAccount(t, st)
	linkGarmin(t, st, u, "synthetic-owner")
	if _, err := pool.Exec(ctx, `UPDATE connections SET permissions='{ACTIVITY_EXPORT,HEALTH_EXPORT}' WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	waiting := goLiveItem(t, st, "synthetic-owner", connect.KindActivity, "activity-before", HookStored)
	notice := goLiveItem(t, st, "synthetic-owner", connect.KindPermissions, "notice", HookStored)
	if o, err := st.ApplyPermissions(ctx, notice.InboxID, notice.Revision, u, "garmin", garminPolicy, goLiveGate, []string{"HEALTH_EXPORT"}, false, notice.Covers); err != nil || o != DirectApplied {
		t.Fatalf("permissions notice: %v %v", o, err)
	}
	rows, err := st.Connections(ctx, u)
	if err != nil || len(rows) != 1 || rows[0].Status != model.ConnectionConnected || !slices.Equal(rows[0].Permissions, []string{"HEALTH_EXPORT"}) {
		t.Fatalf("the notice is not stored on the connection: %+v %v", rows, err)
	}
	goLiveItem(t, st, "synthetic-owner", connect.KindActivity, "activity-after", HookNotShared)
	if o, err := st.HoldDirect(ctx, waiting); err != nil || o != DirectNotShared {
		t.Fatalf("an activity waiting from before the notice: %v %v, want %s", o, err, DirectNotShared)
	}
	for _, kind := range []string{connect.KindHRV, connect.KindSleep, connect.KindDaily} {
		r := goLiveItem(t, st, "synthetic-owner", kind, kind+"-after", HookStored)
		if o, err := st.HoldDirect(ctx, r); err != nil || o != DirectHeld {
			t.Fatalf("%s after the notice: %v %v, want %s", kind, o, err, DirectHeld)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND kind='activity' AND state IN ('pending','held')`, u); n != 0 {
		t.Fatalf("%d activity rows still waiting or held", n)
	}
}

// Case 5: a deregistration from Garmin revokes the link, deletes the direct data and every inbox row of the account
// (held and pending), queues the days, and passes with the consent withdrawn too.
func TestGarminDeregistrationErasesTheLinkWithOrWithoutConsent(t *testing.T) {
	for _, withdrawn := range []bool{false, true} {
		t.Run(fmt.Sprintf("withdrawn=%t", withdrawn), func(t *testing.T) {
			st, pool := testStore(t)
			ctx := t.Context()
			u := newGarminAccount(t, st)
			linkGarmin(t, st, u, "synthetic-owner")
			held := goLiveItem(t, st, "synthetic-owner", connect.KindHRV, "hrv-held", HookStored)
			if o, err := st.HoldDirect(ctx, held); err != nil || o != DirectHeld {
				t.Fatalf("hold: %v %v", o, err)
			}
			goLiveItem(t, st, "synthetic-owner", connect.KindSleep, "sleep-pending", HookStored)
			directGarminSample(t, st, u)
			if withdrawn {
				if err := st.RevokeConsent(ctx, u); err != nil {
					t.Fatal(err)
				}
			}
			notice := goLiveItem(t, st, "synthetic-owner", connect.KindDeregistration, "deregistration", HookStored)
			var emitted []string
			res, err := st.ApplyDeregistration(ctx, notice.InboxID, notice.Revision, u, "garmin", garminPolicy, goLiveGate, func(_ pgx.Tx, days []string) error {
				emitted = append(emitted, days...)
				return nil
			})
			if err != nil || res.Outcome != DirectApplied {
				t.Fatalf("deregistration: %v %v", res.Outcome, err)
			}
			rows, err := st.Connections(ctx, u)
			if err != nil || len(rows) != 1 || rows[0].Status != model.ConnectionRevoked || rows[0].ProviderUserID != nil || len(rows[0].Permissions) != 0 {
				t.Fatalf("the link is not revoked: %+v %v", rows, err)
			}
			if s, sl, src := directRows(t, pool, u); s+sl+src != 0 {
				t.Fatalf("direct data left: %d samples, %d sleep, %d sources", s, sl, src)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1`, u); n != 0 {
				t.Fatalf("%d inbox rows left", n)
			}
			if len(emitted) == 0 || len(res.Days) == 0 {
				t.Fatal("the days of the deleted data are not queued")
			}
			// A repeat of the notice changes nothing (D100).
			if again, err := st.ApplyDeregistration(ctx, notice.InboxID, notice.Revision, u, "garmin", garminPolicy, goLiveGate, nil); err != nil || again.Outcome != DirectNotPending {
				t.Fatalf("repeat: %v %v", again.Outcome, err)
			}
		})
	}
}

// Case 7: the same Garmin user reconnected on the same account keeps the link and its data; on another account it
// moves there, and the old account lists it revoked until the purge after 90 days.
func TestGarminReconnectAndRelinkUnderTheNamingPolicy(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	a, b := newGarminAccount(t, st), newGarminAccount(t, st)
	if out := goLiveConfirm(t, st, a, "synthetic-shared"); out.Outcome != ConfirmOK {
		t.Fatalf("first link: %+v", out)
	}
	directGarminSample(t, st, a)
	if out := goLiveConfirm(t, st, a, "synthetic-shared"); out.Outcome != ConfirmOK || out.Relinked || len(out.Queued) != 0 {
		t.Fatalf("same Garmin user, same account: %+v", out)
	}
	if s, _, _ := directRows(t, pool, a); s != 1 {
		t.Fatal("a reconnect to the same Garmin user lost the data")
	}
	out := goLiveConfirm(t, st, b, "synthetic-shared")
	if out.Outcome != ConfirmRelinked || !out.Relinked || len(out.Queued) != 0 {
		t.Fatalf("same Garmin user, another account: %+v", out)
	}
	old, err := st.Connections(ctx, a)
	if err != nil || len(old) != 1 || old[0].Status != model.ConnectionRevoked || old[0].ProviderUserID != nil || len(old[0].Permissions) != 0 {
		t.Fatalf("the old account's entry: %+v %v", old, err)
	}
	if s, sl, src := directRows(t, pool, a); s+sl+src != 0 {
		t.Fatal("the old account keeps data")
	}
	if r := goLiveItem(t, st, "synthetic-shared", connect.KindHRV, "after-move", HookStored); r.UserID != b {
		t.Fatal("a delivery after the move went to the old account")
	}
	for _, c := range []struct {
		age  string
		kept int
	}{{"89 days", 1}, {"91 days", 0}} {
		if _, err := pool.Exec(ctx, `UPDATE connections SET status_at = now() - $2::interval WHERE user_id=$1`, a, c.age); err != nil {
			t.Fatal(err)
		}
		if _, err := st.PurgeConnect(ctx); err != nil {
			t.Fatal(err)
		}
		if rows, _ := st.Connections(ctx, a); len(rows) != c.kept {
			t.Fatalf("revoked %s ago: %d entries listed, want %d", c.age, len(rows), c.kept)
		}
	}
	if rows, _ := st.Connections(ctx, b); len(rows) != 1 || rows[0].Status != model.ConnectionConnected {
		t.Fatalf("the new account's link: %+v", rows)
	}
}

// Case 8: a link whose grant to 2026-12-23 was withdrawn is not claimed for a refresh, and the pre-call check
// refuses the old grant; a new 2026-12-23 grant makes it due again.
func TestGarminRefreshSkipsAWithdrawnGrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	u := newGarminAccount(t, st)
	linkGarmin(t, st, u, "synthetic-owner")
	if _, err := pool.Exec(ctx, `UPDATE connection_tokens SET refresh_due_at = now() - interval '1 minute' WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	grant, err := currentConsent(ctx, pool, u)
	if err != nil || grant == nil || grant.PolicyVersion != garminPolicy {
		t.Fatalf("grant: %+v %v", grant, err)
	}
	if err := st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	if due, err := st.ClaimRefreshes(ctx, 10, goLiveGate); err != nil || len(due) != 0 {
		t.Fatalf("a withdrawn grant was claimed: %+v %v", due, err)
	}
	if ok, err := st.RefreshConsentCurrent(ctx, u, grant.ID, "garmin", goLiveGate); err != nil || ok {
		t.Fatalf("pre-call check of a withdrawn grant = %v %v", ok, err)
	}
	if err := st.GrantConsent(ctx, u, garminPolicy, nil); err != nil {
		t.Fatal(err)
	}
	due, err := st.ClaimRefreshes(ctx, 10, goLiveGate)
	if err != nil || len(due) != 1 || due[0].UserID != u || due[0].Provider != "garmin" || due[0].ConsentID == grant.ID {
		t.Fatalf("after a new grant: %+v %v", due, err)
	}
}
