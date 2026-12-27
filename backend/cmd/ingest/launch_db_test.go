package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The launch controls on ingest's whole mux with the user row from Postgres (D469): a block or a pause the operator
// sets reaches the next upload of a signed-in token, a paused upload writes nothing, and a lost answer's repeat
// says the page is stored. Skips without RYFT_TEST_POSTGRES_URL.
func TestIngestLaunchControlsOnPostgres(t *testing.T) {
	pool := testPool(t)
	st := store.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &handler{st: st, outbox: outbox.New(pool, "ingest", nil, log), log: log,
		beta: config.Beta{Gate: config.ModeOff, Consent: config.ModeOff, PrivacyPolicyVersion: nutritionPilotPolicy}}
	mux := newMux(h, log, auth.NewAPIKey(ingestControlsKey, uuid.New()), http.NotFoundHandler())
	id := uuid.New()
	if _, err := st.EnsureUser(context.Background(), store.Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	audit := func(action string) store.AuditEntry {
		return store.AuditEntry{KeyFingerprint: "3fa1c2d9", Action: action, TargetUser: &id, Status: 204, RequestID: uuid.NewString()}
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	steps := uuid.New()
	page := part{
		samples: []map[string]any{
			recSample("resting_hr", at, 52, "watch", ptr(uuid.New())),
			recSample("hrv_sdnn", at.Add(time.Minute), 61, "watch", ptr(uuid.New())),
			recSample("steps", at.Add(2*time.Minute), 120, "watch", &steps),
		},
		workouts: []map[string]any{recWorkout(uuid.New(), at, "watch")},
	}.body()
	postBody := func(body string) (*httptest.ResponseRecorder, delOut) {
		req := httptest.NewRequest(http.MethodPost, "/v1/sync", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+ingestControlsKey+":"+id.String())
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out delOut
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}
	post := func() (*httptest.ResponseRecorder, delOut) { return postBody(page) }
	code := func(rec *httptest.ResponseRecorder) string {
		var e model.APIError
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return ingestCode(e)
	}
	written := func() int {
		return count(`SELECT count(*) FROM samples WHERE user_id=$1`) + count(`SELECT count(*) FROM workouts WHERE user_id=$1`) +
			count(`SELECT count(*) FROM outbox WHERE user_id=$1`)
	}

	if err := st.BlockAccount(ctx, id, audit("POST /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	if rec, _ := post(); rec.Code != 403 || code(rec) != model.CodeAccountBlocked {
		t.Fatalf("blocked: %d %s", rec.Code, rec.Body)
	}
	if err := st.UnblockAccount(ctx, id, audit("DELETE /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	if err := st.PauseScope(ctx, model.ScopeSync, 90, "window", audit("POST /v1/admin/maintenance/{scope}")); err != nil {
		t.Fatal(err)
	}
	if rec, _ := post(); rec.Code != 503 || code(rec) != model.CodeMaintenance || rec.Header().Get("Retry-After") != "90" {
		t.Fatalf("paused: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if n := written(); n != 0 {
		t.Fatalf("a paused or blocked upload wrote %d rows", n)
	}
	if err := st.ResumeScope(ctx, model.ScopeSync, audit("DELETE /v1/admin/maintenance/{scope}")); err != nil {
		t.Fatal(err)
	}

	first, out := post()
	if first.Code != 200 || first.Header().Get(model.HeaderAlreadyStored) != "" || out.Accepted.Samples != 3 || out.Accepted.Workouts != 1 {
		t.Fatalf("resumed: %d %v %s", first.Code, first.Header(), first.Body)
	}
	again, rep := post() // the answer was lost: the same page again
	if again.Code != 200 || again.Header().Get(model.HeaderAlreadyStored) != "true" ||
		rep.Ignored.Workouts.Duplicate != 1 || rep.Ignored.Samples.Duplicate != 3 || rep.Accepted.Samples+rep.Accepted.Workouts != 0 {
		t.Fatalf("repeat: %d %v %s", again.Code, again.Header(), again.Body)
	}
	if n := count(`SELECT count(*) FROM workouts WHERE user_id=$1`); n != 1 {
		t.Errorf("workouts: %d", n)
	}
	if n := count(`SELECT count(*) FROM samples WHERE user_id=$1`); n != 3 {
		t.Errorf("samples: %d", n)
	}

	// Blocked again (SEC3): a page of deletions only is applied; a page with a deletion and a sample is refused
	// whole, the deletion included, and stores nothing.
	if err := st.BlockAccount(ctx, id, audit("POST /v1/admin/users/{id}/block")); err != nil {
		t.Fatal(err)
	}
	fresh := uuid.New()
	mixed := part{samples: []map[string]any{recSample("resting_hr", at.Add(5*time.Minute), 50, "watch", &fresh)},
		deleted: []map[string]any{del("sample", steps)}}.body()
	if rec, _ := postBody(mixed); rec.Code != 403 || code(rec) != model.CodeAccountBlocked {
		t.Fatalf("blocked, a sample and a deletion: %d %s", rec.Code, rec.Body)
	}
	if n := count(`SELECT count(*) FROM samples WHERE user_id=$1`); n != 3 {
		t.Fatalf("a refused page changed the samples: %d", n)
	}
	rec, gone := postBody(part{deleted: []map[string]any{del("sample", steps)}}.body())
	if rec.Code != 200 || gone.Deleted.Samples != 1 {
		t.Fatalf("blocked, deletions only: %d %s", rec.Code, rec.Body)
	}
	if n := count(`SELECT count(*) FROM samples WHERE user_id=$1`); n != 2 {
		t.Errorf("samples after the deletion: %d", n)
	}
}

// Both upload paths must attribute the same synthetic sample to the bearer, even
// when another account has already uploaded the same device-local identifier.
func TestEveryIngestRouteIsolatesAccounts(t *testing.T) {
	pool := testPool(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &handler{st: store.New(pool), outbox: outbox.New(pool, "ingest", nil, log), log: log,
		beta: config.Beta{Gate: config.ModeOff, Consent: config.ModeOff, PrivacyPolicyVersion: nutritionPilotPolicy}}
	mux := newMux(h, log, auth.NewAPIKey(ingestControlsKey, uuid.New()), http.NotFoundHandler())
	for _, pattern := range h.userRoutes().Patterns() {
		if pattern == "/v1/" {
			continue
		}
		t.Run(pattern, func(t *testing.T) {
			method, path, _ := strings.Cut(pattern, " ")
			a, b, hk := uuid.New(), uuid.New(), uuid.New()
			at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
			for i, actor := range []uuid.UUID{uuid.Nil, a, b} {
				body := part{samples: []map[string]any{recSample("steps", at, float64(100+i), "watch", &hk)}}.body()
				req := httptest.NewRequest(method, path+"?user_id="+a.String(), strings.NewReader(body))
				req.Header.Set("X-User-ID", a.String())
				if actor != uuid.Nil {
					req.Header.Set("Authorization", "Bearer "+ingestControlsKey+":"+actor.String())
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				want := http.StatusOK
				if actor == uuid.Nil {
					want = http.StatusUnauthorized
				}
				if rec.Code != want {
					t.Fatalf("request %d: status %d, want %d", i, rec.Code, want)
				}
			}
			var ok bool
			err := pool.QueryRow(t.Context(), `SELECT count(*)=2 AND
				count(*) FILTER (WHERE user_id=$1 AND value=101)=1 AND
				count(*) FILTER (WHERE user_id=$2 AND value=102)=1 FROM samples WHERE hk_id=$3`, a, b, hk).Scan(&ok)
			if err != nil || !ok {
				t.Fatalf("expected one independent sample per account: %v", err)
			}
		})
	}
}
