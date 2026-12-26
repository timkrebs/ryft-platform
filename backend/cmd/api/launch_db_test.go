package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/train"
)

// The launch controls end to end on a migrated, seeded Postgres (D469): the api's whole mux as main builds it
// (newMux with the user row from the database, the admin routes on the key), so a block or a pause the operator
// sets reaches the next request of a token that is already signed in.

// The bench's api key, built at runtime so no key-shaped literal sits in the tree.
var launchKey = "launch-" + strings.Repeat("l", 24)

type launchDB struct {
	t    *testing.T
	pool *pgxpool.Pool
	st   *store.Store
	srv  http.Handler
}

// newLaunchDB is the bench; pauses replaces the store's pause state (nil: the store's), builds the minimums.
func newLaunchDB(t *testing.T, builds config.AppMinBuild, pauses controls.Pauses) *launchDB {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := db.Seed(ctx, pool, log); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool).WithImportRules(importRules())
	h := &handler{st: st, bus: &benchBus{}, log: log, cache: newInsightCache(), engine: scoring.NewEngine(st, log), beta: defaultBeta()}
	mux := newMux(h, muxOptions{log: log, verifier: auth.NewAPIKey(launchKey, uuid.New()), ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: config.ModeOff, authMode: config.AuthAPIKey, admin: config.Admin{Key: testAdminKey},
		clients: httpx.NewClientKeys(1), builds: builds, pauses: pauses})
	return &launchDB{t: t, pool: pool, st: st, srv: httpx.Instrument(log, nil, httpx.Recover(httpx.SecurityHeaders(mux)))}
}

// user is a new account with consent to the current policy, and its bearer.
func (d *launchDB) user() (uuid.UUID, string) {
	d.t.Helper()
	id := uuid.New()
	if _, err := d.st.EnsureUser(context.Background(), store.Identity{ID: id}); err != nil {
		d.t.Fatal(err)
	}
	if err := d.st.GrantConsent(context.Background(), id, benchPolicy, nil); err != nil {
		d.t.Fatal(err)
	}
	return id, launchKey + ":" + id.String()
}

func (d *launchDB) call(bearer, method, path string, body any, headers ...string) *httptest.ResponseRecorder {
	d.t.Helper()
	var rd io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			d.t.Fatal(err)
		}
		rd = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Bearer "+bearer)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	d.srv.ServeHTTP(rec, req)
	return rec
}

func (d *launchDB) admin(method, path, body string) {
	d.t.Helper()
	if rec := d.call(testAdminKey, method, path, body); rec.Code != http.StatusNoContent {
		d.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
}

func (d *launchDB) count(q string, args ...any) int {
	d.t.Helper()
	var n int
	if err := d.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		d.t.Fatalf("%s: %v", q, err)
	}
	return n
}

func launchError(t *testing.T, rec *httptest.ResponseRecorder) model.APIError {
	t.Helper()
	var e model.APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return e
}

// sessionBody is an in-progress pull-up session with two completed sets.
func sessionBody(id uuid.UUID) map[string]any {
	start := daysAgo(1)
	var sets []any
	for k := range 2 {
		at := start.Add(time.Duration(5+3*k) * time.Minute)
		sets = append(sets, map[string]any{"id": uuid.NewString(), "set_index": k, "reps": 8, "weight_kg": nil,
			"completed_at": at, "updated_at": at})
	}
	return map[string]any{"id": id, "title": "Pull", "started_at": start, "status": "in_progress", "bodyweight_kg": 80,
		"exercises": []any{map[string]any{"id": uuid.NewString(), "exercise_id": pullUpID, "position": 0, "notes": "", "sets": sets}}}
}

// Block → the next request of the signed-in token is 403 account_blocked on the api (GET /v1/config included);
// the narrow path answers (GET /v1/me, the session reads, the export, a declined AI choice, the withdrawal); a
// granted AI choice is refused; unblock → served again; nothing was deleted; each call has one audit row with the
// actor and the reason.
func TestBlockAndUnblockThroughTheAPI(t *testing.T) {
	d := newLaunchDB(t, config.AppMinBuild{}, nil)
	id, bearer := d.user()
	sid := uuid.New()
	if rec := d.call(bearer, "PUT", "/v1/sessions/"+sid.String(), sessionBody(sid)); rec.Code != http.StatusCreated {
		t.Fatalf("a session before the block: %d %s", rec.Code, rec.Body)
	}
	if rec := d.call(bearer, "GET", "/v1/me", nil); rec.Code != 200 {
		t.Fatalf("open: %d", rec.Code)
	}
	path := "/v1/admin/users/" + id.String()[:8] + "/block"
	d.admin("POST", path, `{"reason":"  ticket 2026-118  "}`)
	d.admin("POST", path, `{"reason":"ticket 2026-118, again"}`) // idempotent, audited again
	for _, r := range []struct{ method, path string }{{"GET", "/v1/insights"}, {"GET", "/v1/config"}, {"PUT", "/v1/sessions/" + sid.String()},
		{"PUT", "/v1/journal/2026-12-20"}, {"POST", "/v1/train/import"}} {
		rec := d.call(bearer, r.method, r.path, `{}`)
		if e := launchError(t, rec); rec.Code != 403 || launchCode(e) != model.CodeAccountBlocked || e.RequestID == "" {
			t.Errorf("blocked %s %s: %d %s", r.method, r.path, rec.Code, rec.Body)
		}
	}
	if rec := d.call(bearer, "GET", "/v1/me/hydration-export", nil); rec.Code == 403 {
		t.Errorf("the export: %d %s", rec.Code, rec.Body)
	}
	// The block screen's account read and the training export's reads answer (review SEC2).
	for _, p := range []string{"/v1/me", "/v1/sessions", "/v1/sessions/" + sid.String()} {
		if rec := d.call(bearer, "GET", p, nil); rec.Code != 200 {
			t.Errorf("GET %s while blocked: %d %s", p, rec.Code, rec.Body)
		}
	}
	granted := `{"purpose":"meal_photo","choice":"granted","policy_version":"` + benchPolicy + `","app_version":"1.0","revision":"r"}`
	if rec := d.call(bearer, "POST", "/v1/me/ai-consent", granted); rec.Code != 403 || launchCode(launchError(t, rec)) != model.CodeAccountBlocked {
		t.Errorf("a granted AI choice: %d %s", rec.Code, rec.Body)
	}
	declined := `{"purpose":"meal_photo","choice":"declined","policy_version":"` + benchPolicy + `","app_version":"1.0"}`
	if rec := d.call(bearer, "POST", "/v1/me/ai-consent", declined); rec.Code != http.StatusNoContent {
		t.Errorf("a declined AI choice: %d %s", rec.Code, rec.Body)
	}
	if n := d.count(`SELECT count(*) FROM sessions WHERE user_id=$1`, id); n != 1 {
		t.Errorf("sessions while blocked: %d", n)
	}
	d.admin("DELETE", path, `{"reason":"resolved"}`)
	if rec := d.call(bearer, "GET", "/v1/config", nil); rec.Code != 200 {
		t.Errorf("unblocked: %d %s", rec.Code, rec.Body)
	}
	if rec := d.call(bearer, "DELETE", "/v1/me/consent", nil); rec.Code != http.StatusNoContent {
		t.Errorf("the withdrawal: %d", rec.Code)
	}

	rows, err := d.st.AuditSince(context.Background(), time.Now().Add(-time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"POST /v1/admin/users/{id}/block": {"ticket 2026-118, again", "ticket 2026-118"},
		"DELETE /v1/admin/users/{id}/block": {"resolved"}}
	got := map[string][]string{}
	for _, r := range rows {
		if !strings.HasSuffix(r.Action, "/block") {
			continue
		}
		var det struct{ Reason string }
		_ = json.Unmarshal(r.Details, &det)
		got[r.Action] = append(got[r.Action], det.Reason)
		if r.Status != 204 || r.TargetUser == nil || *r.TargetUser != id || r.Actor.Kind != model.ActorKey ||
			r.Actor.ID == nil || *r.Actor.ID != keyFingerprint(testAdminKey) || r.RequestID == "" {
			t.Errorf("audit row: %+v", r)
		}
	}
	for action, reasons := range want {
		if strings.Join(got[action], "|") != strings.Join(reasons, "|") {
			t.Errorf("%s: reasons %v, want %v (one row per call, newest first)", action, got[action], reasons)
		}
	}
}

// The admin routes' answers for bad input: a reason missing, empty or too long is 422, another field 400, an
// unknown scope 422, a Retry-After out of range 422, an unknown account 404.
func TestLaunchAdminValidation(t *testing.T) {
	d := newLaunchDB(t, config.AppMinBuild{}, nil)
	id, _ := d.user()
	path := "/v1/admin/users/" + id.String() + "/block"
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", path, ``, 422},
		{"POST", path, `{}`, 422},
		{"POST", path, `{"reason":"   "}`, 422},
		{"POST", path, `{"reason":"` + strings.Repeat("é", 201) + `"}`, 422},
		{"POST", path, `{"reason":"` + strings.Repeat("é", 200) + `"}`, 204},
		{"POST", path, `{"reason":"x","extra":1}`, 400},
		{"DELETE", path, `{}`, 422},
		{"POST", "/v1/admin/users/" + uuid.NewString() + "/block", `{"reason":"x"}`, 404},
		{"POST", "/v1/admin/maintenance/everything", `{"reason":"x"}`, 422},
		{"DELETE", "/v1/admin/maintenance/everything", `{"reason":"x"}`, 422},
		{"POST", "/v1/admin/maintenance/sync", `{"reason":"x","retry_after_sec":29}`, 422},
		{"POST", "/v1/admin/maintenance/sync", `{"reason":"x","retry_after_sec":3601}`, 422},
		{"POST", "/v1/admin/maintenance/sync", `{"retry_after_sec":60}`, 422},
		{"DELETE", "/v1/admin/maintenance/sync", `{}`, 422},
		{"DELETE", "/v1/admin/maintenance/sync", `{"reason":"not paused"}`, 204},
		{"POST", "/v1/admin/maintenance/sync", `{"reason":"x","retry_after_sec":null}`, 204},
	} {
		if rec := d.call(testAdminKey, c.method, c.path, c.body); rec.Code != c.want {
			t.Errorf("%s %s %s: %d %s, want %d", c.method, c.path, c.body, rec.Code, rec.Body, c.want)
		}
	}
	rec := d.call(testAdminKey, "GET", "/v1/admin/maintenance", nil)
	var got model.AdminMaintenance
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Paused) != 1 || got.Paused[0].RetryAfterSec != 300 ||
		got.Paused[0].Reason != "x" || got.Paused[0].PausedBy.Kind != model.ActorKey {
		t.Fatalf("GET /v1/admin/maintenance: %d %s", rec.Code, rec.Body)
	}
}

// Pause training → PUT and complete answer 503 maintenance with Retry-After, scope and state, and store nothing;
// GET /v1/config lists the pause; resume → the same PUT stores the session once; the lost answer's repeat answers
// 200 with X-RYFT-Already-Stored and one row; the completion's repeat likewise, with the same workout.
func TestTrainingPauseAndLostAnswers(t *testing.T) {
	d := newLaunchDB(t, config.AppMinBuild{}, nil)
	id, bearer := d.user()
	sid := uuid.New()
	body := sessionBody(sid)
	put := func() *httptest.ResponseRecorder { return d.call(bearer, "PUT", "/v1/sessions/"+sid.String(), body) }
	complete := func() *httptest.ResponseRecorder {
		return d.call(bearer, "POST", "/v1/sessions/"+sid.String()+"/complete", `{}`)
	}

	d.admin("POST", "/v1/admin/maintenance/training", `{"reason":"window OPS-31","retry_after_sec":120}`)
	for _, rec := range []*httptest.ResponseRecorder{put(), complete()} {
		e := launchError(t, rec)
		if rec.Code != 503 || launchCode(e) != model.CodeMaintenance || e.Scope == nil || *e.Scope != model.ScopeTraining ||
			e.State == nil || *e.State != model.MaintenancePaused || rec.Header().Get("Retry-After") != "120" || e.RequestID == "" {
			t.Fatalf("paused: %d %v %s", rec.Code, rec.Header(), rec.Body)
		}
	}
	if n := d.count(`SELECT count(*) FROM sessions WHERE user_id=$1`, id); n != 0 {
		t.Fatalf("a paused PUT stored %d sessions", n)
	}
	var cfg model.RemoteConfig
	rec := d.call(bearer, "GET", "/v1/config", nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &cfg) != nil || cfg.Maintenance == nil || cfg.Maintenance.State != model.MaintenanceKnown ||
		len(cfg.Maintenance.Paused) != 1 || cfg.Maintenance.Paused[0].Scope != model.ScopeTraining || cfg.Maintenance.Paused[0].RetryAfterSec != 120 ||
		strings.Contains(rec.Body.String(), "OPS-31") {
		t.Fatalf("config while paused: %d %s", rec.Code, rec.Body)
	}
	if rec := d.call(bearer, "GET", "/v1/me", nil); rec.Code != 200 {
		t.Errorf("a route outside the scope: %d", rec.Code)
	}
	d.admin("DELETE", "/v1/admin/maintenance/training", `{"reason":"done OPS-31"}`)

	first := put()
	if first.Code != http.StatusCreated || first.Header().Get(model.HeaderAlreadyStored) != "" {
		t.Fatalf("resumed: %d %v %s", first.Code, first.Header(), first.Body)
	}
	again := put() // the answer was lost: the same request again
	if again.Code != http.StatusOK || again.Header().Get(model.HeaderAlreadyStored) != "true" {
		t.Fatalf("repeat: %d %v %s", again.Code, again.Header(), again.Body)
	}
	if n := d.count(`SELECT count(*) FROM sessions WHERE user_id=$1`, id); n != 1 {
		t.Errorf("sessions: %d", n)
	}
	if n := d.count(`SELECT count(*) FROM session_sets WHERE user_id=$1`, id); n != 2 {
		t.Errorf("sets: %d", n)
	}
	// A save that changes something is no repeat.
	edited := sessionBody(sid)
	edited["exercises"], edited["title"] = body["exercises"], "Pull, edited"
	if rec := d.call(bearer, "PUT", "/v1/sessions/"+sid.String(), edited); rec.Code != 200 || rec.Header().Get(model.HeaderAlreadyStored) != "" {
		t.Errorf("an edit: %d %v", rec.Code, rec.Header())
	}

	var done, repeat model.Session
	c1 := complete()
	if c1.Code != 200 || c1.Header().Get(model.HeaderAlreadyStored) != "" || json.Unmarshal(c1.Body.Bytes(), &done) != nil || done.WorkoutID == nil {
		t.Fatalf("complete: %d %v %s", c1.Code, c1.Header(), c1.Body)
	}
	c2 := complete()
	if c2.Code != 200 || c2.Header().Get(model.HeaderAlreadyStored) != "true" || json.Unmarshal(c2.Body.Bytes(), &repeat) != nil {
		t.Fatalf("complete again: %d %v %s", c2.Code, c2.Header(), c2.Body)
	}
	if *repeat.WorkoutID != *done.WorkoutID || *repeat.MuscularTRIMP != *done.MuscularTRIMP || len(repeat.PRs) != len(done.PRs) {
		t.Errorf("the repeat's session differs: %+v vs %+v", repeat, done)
	}
	// A completion that changes ended_at or the bodyweight is no repeat (review CR3); the same values again are.
	c3 := d.call(bearer, "POST", "/v1/sessions/"+sid.String()+"/complete", `{"bodyweight_kg":81}`)
	if c3.Code != 200 || c3.Header().Get(model.HeaderAlreadyStored) != "" {
		t.Errorf("complete with a new bodyweight: %d %v", c3.Code, c3.Header())
	}
	c4 := d.call(bearer, "POST", "/v1/sessions/"+sid.String()+"/complete", `{"bodyweight_kg":81}`)
	if c4.Code != 200 || c4.Header().Get(model.HeaderAlreadyStored) != "true" {
		t.Errorf("the same bodyweight again: %d %v", c4.Code, c4.Header())
	}
	later := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	if c5 := d.call(bearer, "POST", "/v1/sessions/"+sid.String()+"/complete", `{"ended_at":"`+later+`"}`); c5.Code != 200 ||
		c5.Header().Get(model.HeaderAlreadyStored) != "" {
		t.Errorf("complete with a new ended_at: %d %v", c5.Code, c5.Header())
	}
	// The api stores the session's workout as its workout_id (the one scoring owns for it, no HealthKit match); the
	// workouts row itself is scoring's session pass's on session.completed. Exactly one session carries exactly
	// that workout. The sync's stored workout and its lost answer are ingest's (cmd/ingest launch_db_test.go).
	if *done.WorkoutID != train.SessionWorkoutID(id, sid) {
		t.Errorf("workout %s, want the session's own %s", *done.WorkoutID, train.SessionWorkoutID(id, sid))
	}
	if n := d.count(`SELECT count(*) FROM sessions WHERE user_id=$1 AND workout_id=$2`, id, *done.WorkoutID); n != 1 {
		t.Errorf("sessions with the workout: %d", n)
	}
	if n := d.count(`SELECT count(DISTINCT workout_id) FROM sessions WHERE user_id=$1`, id); n != 1 {
		t.Errorf("workouts: %d", n)
	}
	rows, err := d.st.AuditSince(context.Background(), time.Now().Add(-time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, r := range rows {
		var det struct {
			Scope, Reason string
		}
		_ = json.Unmarshal(r.Details, &det)
		if det.Scope == model.ScopeTraining {
			reasons[r.Action] = det.Reason
		}
	}
	if reasons["POST /v1/admin/maintenance/{scope}"] != "window OPS-31" || reasons["DELETE /v1/admin/maintenance/{scope}"] != "done OPS-31" {
		t.Errorf("audit reasons: %v", reasons)
	}
}

// GET /v1/config always carries the three launch fields: the invite flag, the pauses (state unknown when they
// cannot be read, and the config still answers) and app_update for the request's build; below the hard minimum
// it still answers while the other routes are 403 update_required.
func TestConfigLaunchFields(t *testing.T) {
	failing := func(context.Context) ([]model.AdminMaintenancePause, error) { return nil, context.DeadlineExceeded }
	d := newLaunchDB(t, config.AppMinBuild{Soft: "20261220.000000", Hard: "20261210.000000"}, failing)
	_, bearer := d.user()
	read := func(build string) (int, map[string]json.RawMessage) {
		rec := d.call(bearer, "GET", "/v1/config", nil, model.HeaderAppBuild, build)
		var m map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	status, m := read("20261201.080000")
	if status != 200 || string(m["invite_required"]) != "false" || string(m["maintenance"]) != `{"state":"unknown","paused":[]}` ||
		string(m["app_update"]) != `{"state":"hard","soft_min_build":"20261220.000000","hard_min_build":"20261210.000000"}` {
		t.Fatalf("below hard, pauses unknown: %d %v", status, m)
	}
	for build, state := range map[string]string{"20261218.120000": "soft", "20261230": "none", "": "unknown", "junk": "unknown"} {
		if _, m := read(build); !strings.Contains(string(m["app_update"]), `"state":"`+state+`"`) {
			t.Errorf("%q: %s", build, m["app_update"])
		}
	}
	if rec := d.call(bearer, "GET", "/v1/insights", nil, model.HeaderAppBuild, "20261201.080000"); rec.Code != 403 ||
		launchCode(launchError(t, rec)) != model.CodeUpdateRequired {
		t.Errorf("GET /v1/insights below hard: %d %s", rec.Code, rec.Body)
	}
	if rec := d.call(bearer, "GET", "/v1/me", nil, model.HeaderAppBuild, "20261201.080000"); rec.Code != 200 {
		t.Errorf("GET /v1/me (narrow) below hard: %d %s", rec.Code, rec.Body)
	}
	sid := uuid.New()
	if rec := d.call(bearer, "PUT", "/v1/sessions/"+sid.String(), sessionBody(sid)); rec.Code != 503 ||
		!strings.Contains(rec.Body.String(), `"state":"unknown"`) || rec.Header().Get("Retry-After") != "30" {
		t.Errorf("a training write with the state unknown: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := d.call(bearer, "GET", "/v1/me", nil); rec.Code != 200 {
		t.Errorf("GET /v1/me without a build, the state unknown: %d", rec.Code)
	}
}

// A block between the start and the provider's callback (review CR7): the callback answers the failure redirect,
// exchanges nothing and stores no pending grant; unblocked, a new flow completes.
func TestCallbackRefusesABlockedAccount(t *testing.T) {
	rg := newConnRig(t)
	u := rg.account()
	flow := func() string {
		st := decode[model.ConnectStart](t, rg.do(u, "POST", "/v1/me/connections/fake/start", nil), 200)
		x, _ := url.Parse(st.AuthorizeURL)
		return "/v1/connect/fake/callback?state=" + x.Query().Get("state") + "&code=" + url.QueryEscape(x.Query().Get("code"))
	}
	audit := store.AuditEntry{KeyFingerprint: "3fa1c2d9", Action: "POST /v1/admin/users/{id}/block", TargetUser: &u, Status: 204,
		RequestID: uuid.NewString()}
	path := flow()
	if err := rg.st.BlockAccount(context.Background(), u, audit); err != nil {
		t.Fatal(err)
	}
	w := rg.do(uuid.Nil, "GET", path, nil)
	if w.Code != 302 || w.Header().Get("Location") != "ryft://connect/fake?status=error" {
		t.Fatalf("blocked callback: %d %v", w.Code, w.Header())
	}
	if n := rowsOf(t, rg.pool, `SELECT count(*) FROM connection_pending WHERE user_id=$1`, u); n != 0 {
		t.Errorf("a blocked callback stored %d pending grants", n)
	}
	if err := rg.st.UnblockAccount(context.Background(), u, audit); err != nil {
		t.Fatal(err)
	}
	if w := rg.do(uuid.Nil, "GET", flow(), nil); !strings.Contains(w.Header().Get("Location"), "status=ok") {
		t.Errorf("unblocked callback: %d %v", w.Code, w.Header())
	}
}
