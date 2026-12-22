package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The hook and the consumer on a real database (0042): a signed push stores its rows and their events in one
// transaction and answers 200; the events, delivered three times, leave one processed row per record, the rows of
// one night, one queue entry per day, and one ingested event (D100); a disconnect-by-notice deletes it all.
func TestHookAndConsumerOnPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := store.New(pool)
	log := logx.NewWriter(&strings.Builder{}, "ingest", slog.LevelDebug)
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user, Email: "u@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id, provider, provider_user_id, status, permissions, policy_version)
		VALUES ($1, 'fake', 'puid-1', 'connected', '{read_sleep,read_hrv}', '2026-12-08')`, user); err != nil {
		t.Fatal(err)
	}
	reg, err := pushRegistry(config.Connect{Fake: true, FakePushSecret: fakeSecret, Providers: []string{"fake"}})
	if err != nil {
		t.Fatal(err)
	}
	ob := outbox.New(pool, "ingest", nil, log) // no transport: the rows stay for the test to read
	hook := newConnectHook(st, reg, config.Beta{PrivacyPolicyVersion: "2026-12-08", Consent: config.ModeOn}, "", ob, log)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connect/{provider}/push", hook.push)

	night := time.Now().UTC().Add(-10 * time.Hour).Truncate(time.Second)
	body := `{"items":[{"kind":"sleep","record_id":"n-1","user":"puid-1","version":1,"night":{"state":"final","segments":[
	  {"start":"` + night.Format(time.RFC3339) + `","end":"` + night.Add(4*time.Hour).Format(time.RFC3339) + `","stage":"light"},
	  {"start":"` + night.Add(4*time.Hour).Format(time.RFC3339) + `","end":"` + night.Add(7*time.Hour).Format(time.RFC3339) + `","stage":"deep"}]}},
	 {"kind":"hrv","record_id":"h-1","user":"puid-1","version":1,"hrv":{"start":"` + night.Add(time.Hour).Format(time.RFC3339) + `","end":"` + night.Add(time.Hour+5*time.Minute).Format(time.RFC3339) + `","rmssd_ms":48.5}},
	 {"kind":"sleep","record_id":"n-2","user":"stranger","version":1,"night":{"state":"final","segments":[]}}]}`
	push := func() int {
		r := httptest.NewRequest(http.MethodPost, "/connect/fake/push", strings.NewReader(body))
		r.Header.Set(fake.SignatureHeader, fake.Sign(fakeSecret, []byte(body)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if code := push(); code != 200 {
		t.Fatalf("push: %d", code)
	}
	if code := push(); code != 200 { // the same body again: the same rows
		t.Fatalf("repeat: %d", code)
	}
	var rows, events2 int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM provider_inbox`).Scan(&rows)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE routing_key='inbox.received'`).Scan(&events2)
	if rows != 2 || events2 != 2 {
		t.Fatalf("%d inbox rows and %d events after two identical pushes, want 2 and 2 (a stranger is not stored)", rows, events2)
	}

	// The consumer: each event three times, as Pub/Sub may deliver.
	evs, err := pool.Query(ctx, `SELECT payload FROM outbox WHERE routing_key='inbox.received' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var payloads [][]byte
	for evs.Next() {
		var p []byte
		_ = evs.Scan(&p)
		payloads = append(payloads, p)
	}
	evs.Close()
	for _, p := range payloads {
		var ev model.InboxReceivedEvent
		if err := json.Unmarshal(p, &ev); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			if err := hook.consume(ctx, ev); err != nil {
				t.Fatalf("consume %d: %v", i, err)
			}
		}
	}
	count := func(q string) (n int) { _ = pool.QueryRow(ctx, q).Scan(&n); return }
	if n := count(`SELECT count(*) FROM provider_inbox WHERE state='processed' AND payload IS NULL`); n != 2 {
		t.Fatalf("%d processed rows", n)
	}
	if s, sl := count(`SELECT count(*) FROM samples WHERE origin='direct' AND vendor='fake' AND source='ryft-direct-fake' AND type='hrv_rmssd'`),
		count(`SELECT count(*) FROM sleep_segments WHERE origin='direct' AND record_state='final'`); s != 1 || sl != 2 {
		t.Fatalf("%d direct samples, %d direct sleep segments", s, sl)
	}
	// P2-3: the first delivery stores both pending rows in one transaction and announces them with one event.
	if n := count(`SELECT count(*) FROM outbox WHERE routing_key='ingested' AND reason='connect'`); n != 1 {
		t.Fatalf("%d ingested events for two records delivered three times each, want 1", n)
	}
	if n := count(`SELECT count(*) FROM score_queue WHERE scored_at IS NULL`); n == 0 || n > 3 {
		t.Fatalf("%d queued days", n)
	}
	if n := count(`SELECT count(*) FROM connections WHERE last_data_at IS NOT NULL`); n != 1 {
		t.Fatal("last_data_at not set")
	}

	// A newer, narrower grant on another connection wins between parse and commit.
	body = `{"items":[{"kind":"hrv","record_id":"race","user":"puid-1","version":1,"hrv":{"start":"` + night.Format(time.RFC3339) + `","end":"` + night.Format(time.RFC3339) + `","rmssd_ms":50}}]}`
	if code := push(); code != 200 {
		t.Fatal(code)
	}
	var ev model.InboxReceivedEvent
	if err := pool.QueryRow(ctx, "SELECT id,user_id,provider,kind,revision FROM provider_inbox WHERE record_id='race'").Scan(&ev.InboxID, &ev.UserID, &ev.Provider, &ev.Kind, &ev.Revision); err != nil {
		t.Fatal(err)
	}
	grantPool, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(grantPool.Close)
	grantStore := store.New(grantPool)
	afterDirectParse = func() {
		if err := grantStore.GrantConsent(ctx, user, "2026-12-17", nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { afterDirectParse = nil })
	if err := hook.consume(ctx, ev); err != nil {
		t.Fatal(err)
	}
	afterDirectParse = nil
	if count(`SELECT count(*) FROM provider_inbox WHERE record_id='race' AND state='dropped' AND error='no_consent' AND payload IS NULL`) != 1 || count(`SELECT count(*) FROM samples WHERE origin='direct'`) != 1 {
		t.Fatal("parsed delivery survived cutover")
	}
	hook.beta.PrivacyPolicyVersion = "2026-12-17"
	body = `{"items":[{"kind":"deregistration","record_id":"erase","user":"puid-1","version":1}]}`
	if code := push(); code != 200 {
		t.Fatal(code)
	}
	if err := pool.QueryRow(ctx, "SELECT id,user_id,provider,kind,revision FROM provider_inbox WHERE record_id='erase'").Scan(&ev.InboxID, &ev.UserID, &ev.Provider, &ev.Kind, &ev.Revision); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := hook.consume(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if count(`SELECT count(*) FROM samples WHERE origin='direct'`)+count(`SELECT count(*) FROM sleep_segments WHERE origin='direct'`) != 0 || count(`SELECT count(*) FROM connections WHERE status='revoked'`) != 1 {
		t.Fatal("verified deregistration did not erase the link data")
	}
}

func TestFullInboxStoresAndAppliesDeregistration(t *testing.T) {
	for _, policy := range []string{"2026-12-08", "2026-12-17"} {
		t.Run(policy, func(t *testing.T) {
			pool := testPool(t)
			ctx := t.Context()
			st := store.New(pool)
			rg := newRig(t)
			rg.hook.st = st
			rg.hook.beta.PrivacyPolicyVersion = policy
			rg.hook.minPolicy = policy
			user := uuid.New()
			if _, err := st.EnsureUser(ctx, store.Identity{ID: user, Email: "u@example.com"}); err != nil {
				t.Fatal(err)
			}
			if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id, provider, provider_user_id, status, permissions, policy_version)
				VALUES ($1,'fake','puid-1','connected','{read_hrv}','2026-12-08')`, user); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor)
				VALUES ($1,'hrv_rmssd',now(),now(),50,'ms','ryft-direct-fake','direct','fake')`, user); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO provider_inbox (provider,kind,record_id,user_id,payload,payload_sha256)
				SELECT 'fake','hrv','pending-' || g,$1,'{}',sha256('{}'::bytea) FROM generate_series(1,$2::int) g`, user, store.MaxPendingPerUser); err != nil {
				t.Fatal(err)
			}
			if w := rg.signed(deregistrationPush); w.Code != 200 {
				t.Fatalf("verified deregistration returned %d", w.Code)
			}
			if len(rg.events) != 1 {
				t.Fatalf("published %d inbox events, want 1", len(rg.events))
			}
			ev, err := events.DecodeInboxReceived(rg.events[0].Key, rg.events[0].Body)
			if err != nil {
				t.Fatal(err)
			}
			row, err := st.InboxRow(ctx, ev.InboxID)
			if err != nil || row.State != "pending" || row.Kind != "deregistration" || row.RecordID != "erase" || row.UserID != user {
				t.Fatalf("expected the pending erasure row: %v", err)
			}
			for range 2 {
				if err := rg.hook.consume(ctx, ev); err != nil {
					t.Fatal(err)
				}
			}
			var revoked, samples int
			if err := pool.QueryRow(ctx, `SELECT
				(SELECT count(*) FROM connections WHERE user_id=$1 AND provider='fake' AND status='revoked' AND status_reason='provider_revoked'),
				(SELECT count(*) FROM samples WHERE user_id=$1 AND origin='direct')`, user).Scan(&revoked, &samples); err != nil {
				t.Fatal(err)
			}
			if revoked != 1 || samples != 0 {
				t.Fatalf("revoked links %d, direct samples %d", revoked, samples)
			}
		})
	}
}

func TestGarminPushLatestGrantOnPostgres(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	st := store.New(pool)
	rg := newGarminHookRig(t)
	srv := garminMux(t, rg, true, true)
	rg.hook.st = st
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id, provider, provider_user_id, status, permissions, policy_version)
		VALUES ($1,'garmin','synthetic-user','connected','{HEALTH_EXPORT}','2026-12-23')`, user); err != nil {
		t.Fatal(err)
	}
	push := func(route, body string, status, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, delivery(route, body))
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM provider_inbox WHERE user_id=$1", user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if w.Code != status || n != want || len(rg.events) != want {
			t.Fatalf("status %d, rows %d, events %d, want %d and %d of each", w.Code, n, len(rg.events), status, want)
		}
	}
	grant := func(version string) {
		t.Helper()
		if err := st.GrantConsent(ctx, user, version, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"2026-12-08", "2026-12-17"} {
		grant(version)
		push("hrv", testDelivery, 404, 0)
	}
	grant("2026-12-23")
	for range 2 {
		push("hrv", testDelivery, 200, 1)
	}
	grant("2026-12-17")
	push("hrv", strings.Replace(testDelivery, "synthetic-record", "another", 1), 404, 1)
	push("deregistrations", `{"deregistrations":[{"userId":"synthetic-user"}]}`, 200, 2)
}

// Deliver through the store so the tests exercise the inbox version and revision guards.
func TestPermissionNoticeOrderAndErasure(t *testing.T) {
	for _, provider := range []string{"fake", "garmin"} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%t", provider, reverse), func(t *testing.T) {
				pool := testPool(t)
				ctx := t.Context()
				st := store.New(pool)
				rg := newRig(t)
				rg.hook.st = st
				reg, err := pushRegistry(config.Connect{Providers: []string{provider}})
				if err != nil {
					t.Fatal(err)
				}
				rg.hook.reg = reg
				user := uuid.New()
				if _, err := st.EnsureUser(ctx, store.Identity{ID: user, Email: "u@example.com"}); err != nil {
					t.Fatal(err)
				}
				if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id,provider,provider_user_id,status,permissions,policy_version)
					VALUES ($1,$2,'one','connected','{}','2026-12-08')`, user, provider); err != nil {
					t.Fatal(err)
				}
				deliver := func(item connect.PushItem) model.InboxReceivedEvent {
					t.Helper()
					var ev model.InboxReceivedEvent
					outs, err := st.StoreInbox(ctx, provider, rg.hook.minPolicy, []store.HookItem{{Kind: item.Kind, RecordID: item.RecordID, ProviderUserID: item.ProviderUserID, Version: item.Version, Payload: item.Payload}}, func(_ pgx.Tx, e model.InboxReceivedEvent) error { ev = e; return nil })
					if err != nil || len(outs) != 1 || (outs[0] != store.HookStored && outs[0] != store.HookUpdated && outs[0] != store.HookStale) {
						t.Fatalf("delivery: %v %v", outs, err)
					}
					return ev
				}
				consume := func(ev model.InboxReceivedEvent) {
					t.Helper()
					for range 2 {
						if err := rg.hook.consume(ctx, ev); err != nil {
							t.Fatal(err)
						}
					}
				}
				ps, _ := reg.Get(provider)
				notice := func(version int, permissions []string) connect.PushItem {
					t.Helper()
					list, _ := json.Marshal(permissions)
					if provider == "garmin" {
						it, err := garmin.PermissionsItem(fmt.Appendf(nil, `{"userId":"one","summaryId":"item","changeTimeInSeconds":%d,"permissions":%s}`, version, list))
						if err != nil {
							t.Fatal(err)
						}
						return it
					}
					items, err := ps.SplitPush(fmt.Appendf(nil, `{"items":[{"kind":"permissions","record_id":"notice-%d","user":"one","version":%d,"permissions":%s}]}`, version, version, list))
					if err != nil {
						t.Fatal(err)
					}
					return items[0]
				}
				older, newer := notice(1, ps.Required()), notice(2, []string{"z", "read_hrv", "z"})
				if reverse {
					older, newer = newer, older
				}
				consume(deliver(older))
				ev := deliver(newer)
				if reverse && ev.InboxID != 0 {
					t.Fatal("old notice reopened the row")
				}
				if !reverse {
					consume(ev)
				}
				var status, reason string
				var list []string
				if err := pool.QueryRow(ctx, `SELECT status,status_reason,permissions FROM connections WHERE user_id=$1`, user).Scan(&status, &reason, &list); err != nil || status != "needs_reauth" || reason != "permissions" || !slices.Equal(list, []string{"read_hrv", "z"}) {
					t.Fatal("latest normalized permissions missing")
				}
				if provider == "fake" {
					data, err := ps.SplitPush([]byte(goodPush))
					if err != nil {
						t.Fatal(err)
					}
					sleep, hrv := data[0], data[1]
					sleep.ProviderUserID, hrv.ProviderUserID = "one", "one"
					refused := deliver(sleep)
					if reverse {
						consume(deliver(hrv))
					} else {
						consume(refused)
					}
					var dropped bool
					if err := pool.QueryRow(ctx, `SELECT state='dropped' AND error='not_shared' AND payload IS NULL FROM provider_inbox WHERE id=$1`, refused.InboxID).Scan(&dropped); err != nil || !dropped {
						t.Fatal("unshared sleep not dropped")
					}
					consume(deliver(notice(3, ps.Required())))
					consume(refused)
					sleep.RecordID = "fresh"
					consume(deliver(sleep))
					var fresh, old int
					if err := pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE record_id='sleep:fresh'),count(*) FILTER(WHERE record_id<>'sleep:fresh') FROM sleep_segments WHERE user_id=$1`, user).Scan(&fresh, &old); err != nil || fresh != 1 || old != 0 {
						t.Fatal("restoration must admit only new data")
					}
				}
				if _, err := pool.Exec(ctx, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor) VALUES ($1,'hrv_rmssd',now(),now(),50,'ms',$2,'direct',$3)`, user, connect.SourceName(provider), provider); err != nil {
					t.Fatal(err)
				}
				if err := st.RevokeConsent(ctx, user); err != nil {
					t.Fatal(err)
				}
				consume(deliver(connect.PushItem{Kind: connect.KindDeregistration, RecordID: "erase", ProviderUserID: "one", Payload: []byte("{}")}))
				var clean bool
				if err := pool.QueryRow(ctx, `SELECT status='revoked' AND provider_user_id IS NULL AND cardinality(permissions)=0 AND NOT EXISTS(SELECT FROM samples WHERE user_id=$1) AND NOT EXISTS(SELECT FROM sleep_segments WHERE user_id=$1) FROM connections WHERE user_id=$1`, user).Scan(&clean); err != nil || !clean {
					t.Fatal("erasure incomplete")
				}
			})
		}
	}
}
