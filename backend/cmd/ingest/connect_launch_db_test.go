package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// D469 on Postgres: a pending inbox row older than the 7-day expiry survives the tick while connections is paused,
// while all is paused and while its account is blocked, and once released (the hold never counts toward its age)
// it is republished and processed, not expired. Skips without RYFT_TEST_POSTGRES_URL.
func TestConnectTickHoldsPausedAndBlockedRowsOnPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := store.New(pool)
	log := logx.NewWriter(&strings.Builder{}, "ingest", slog.LevelDebug)
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	puid := "puid-" + user.String()[:8]
	if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id, provider, provider_user_id, status, permissions, policy_version)
		VALUES ($1, 'fake', $2, 'connected', '{read_sleep,read_hrv}', '2026-12-08')`, user, puid); err != nil {
		t.Fatal(err)
	}
	reg, err := pushRegistry(config.Connect{Fake: true, FakePushSecret: fakeSecret, Providers: []string{"fake"}})
	if err != nil {
		t.Fatal(err)
	}
	hook := newConnectHook(st, reg, config.Beta{PrivacyPolicyVersion: "2026-12-08", Consent: config.ModeOn}, config.Connect{},
		outbox.New(pool, "ingest", nil, log), log)
	hook.pauses = st.MaintenancePauses
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connect/{provider}/push", hook.push)
	at := time.Now().UTC().Add(-10 * time.Hour).Truncate(time.Second)
	body := `{"items":[{"kind":"hrv","record_id":"old-` + puid + `","user":"` + puid + `","version":1,"hrv":{"start":"` +
		at.Format(time.RFC3339) + `","end":"` + at.Add(5*time.Minute).Format(time.RFC3339) + `","rmssd_ms":48.5}}]}`
	r := httptest.NewRequest(http.MethodPost, "/connect/fake/push", strings.NewReader(body))
	r.Header.Set(fake.SignatureHeader, fake.Sign(fakeSecret, []byte(body)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("push: %d", w.Code)
	}
	if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET received_at = now() - interval '8 days' WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, `SELECT state FROM provider_inbox WHERE user_id = $1`, user).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	audit := func(action string) store.AuditEntry {
		return store.AuditEntry{KeyFingerprint: "3fa1c2d9", Action: action, TargetUser: &user, Status: 204, RequestID: uuid.NewString()}
	}
	for _, scope := range []string{model.ScopeConnections, model.ScopeAll} {
		if err := st.PauseScope(ctx, scope, 300, "window", audit("POST /v1/admin/maintenance/{scope}")); err != nil {
			t.Fatal(err)
		}
		if err := hook.tick(ctx); err != nil {
			t.Fatalf("%s: tick: %v", scope, err)
		}
		if s := state(); s != "pending" {
			t.Fatalf("%s paused: the 8-day row is %s", scope, s)
		}
		if err := st.ResumeScope(ctx, scope, audit("DELETE /v1/admin/maintenance/{scope}")); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.BlockAccount(ctx, user, audit("POST /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	if err := hook.tick(ctx); err != nil {
		t.Fatalf("blocked: tick: %v", err)
	}
	if s := state(); s != "pending" {
		t.Fatalf("blocked: the 8-day row is %s", s)
	}
	if err := st.UnblockAccount(ctx, user, audit("DELETE /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	// Released: the hold never counts, so the first tick after the unblock republishes the row instead of
	// expiring it, and its event processes it.
	if err := hook.tick(ctx); err != nil {
		t.Fatalf("open: tick: %v", err)
	}
	if s := state(); s != "pending" {
		t.Fatalf("released: the 8-day row is %s on the first tick after the unblock", s)
	}
	var payload []byte
	if err := pool.QueryRow(ctx, `SELECT payload FROM outbox WHERE routing_key='inbox.received' ORDER BY id DESC LIMIT 1`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var ev model.InboxReceivedEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		t.Fatal(err)
	}
	if err := hook.consume(ctx, ev); err != nil {
		t.Fatalf("consume after the unblock: %v", err)
	}
	if s := state(); s != "processed" {
		t.Fatalf("after the unblock the 8-day row is %s, not processed", s)
	}
}
