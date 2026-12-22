package store

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
)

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
	out, err := st.StoreInbox(t.Context(), "garmin", policy, []HookItem{{Kind: it.Kind, RecordID: it.RecordID, ProviderUserID: it.ProviderUserID, Version: it.Version, Payload: it.Payload, Covers: covers}}, func(_ pgx.Tx, e model.InboxReceivedEvent) error {
		if ev.InboxID != 0 {
			t.Error("event repeated")
		}
		ev = e
		return nil
	})
	if err != nil || len(out) != 1 || out[0] != want || (ev.InboxID != 0) != (want == HookStored || want == HookUpdated) {
		t.Fatalf("outcome %v want %s, error %v", out, want, err)
	}
	return DirectRecord{UserID: ev.UserID, InboxID: ev.InboxID, Revision: ev.Revision, Kind: it.Kind, Provider: "garmin", MinPolicy: policy, Covers: covers}
}

func TestGarminRevisions(t *testing.T) {
	st, _ := testStore(t)
	for i, reverse := range []bool{false, true} {
		u := newAccount(t, st)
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
			u := newAccount(t, st)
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
				must(st.GrantConsent(ctx, u, policy, nil))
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
			case "move":
				other := newAccount(t, st)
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
	u, other := newAccount(t, st), newAccount(t, st)
	linkGarmin(t, st, u, "synthetic-one")
	linkGarmin(t, st, other, "synthetic-two")
	rec := garminDelivery(t, st, "synthetic-one", 1, HookStored)
	garminDelivery(t, st, "synthetic-two", 1, HookStored)
	check := func(want int) {
		t.Helper()
		n := 0
		err := st.GarminShapes(ctx, u, func(k string, payload []byte) error {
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
	check(1)
	if o, err := st.HoldDirect(ctx, rec); err != nil || o != DirectHeld {
		t.Fatal("hold")
	}
	check(1)
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET state='failed' WHERE user_id=$1`, u); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := st.DeleteUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	check(0)
}
