package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/appattest"
	"github.com/timkrebs/ryft/internal/appattest/appattesttest"
	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The launch controls on the api's chains (D469), without a database: the store is a closed pool, so a request
// the controls let through fails later in its handler, never with one of their codes.

// The bench's api key, built at runtime so no key-shaped literal sits in the tree.
var controlsKey = "controls-" + strings.Repeat("c", 24)

// contractNarrow is the narrow path besides every DELETE (docs/API.md → Launch controls → Account block).
var contractNarrow = []string{
	"POST /v1/me/ai-consent", "POST /v1/me/apple-authorization",
	"GET /v1/me/nutrition-export", "GET /v1/me/hydration-export", "GET /v1/coach/decisions", "GET /v1/coach/notes",
	"GET /v1/me/connections/{provider}/export", // D466
	"POST /v1/app-attest/challenge", "POST /v1/app-attest/keys", "POST /v1/app-attest/token",
	// The block screen's account read and the reads the documented data export is built from (review SEC2).
	"GET /v1/me", "GET /v1/me/status", "GET /v1/sessions", "GET /v1/sessions/{id}", "GET /v1/workouts", "GET /v1/age",
	"GET /v1/days", "GET /v1/days/{day}", "GET /v1/recovery/checkins",
}

// contractScopes is every api route a scope pauses (docs/API.md → Launch controls → Maintenance → Scopes).
var contractScopes = map[string]string{
	"PUT /v1/sessions/{id}": model.ScopeTraining, "POST /v1/sessions/{id}/complete": model.ScopeTraining,
	"POST /v1/exercises": model.ScopeTraining, "PATCH /v1/exercises/{id}": model.ScopeTraining,
	"PUT /v1/plans/{id}": model.ScopeTraining, "POST /v1/plans/{id}/enroll": model.ScopeTraining,
	"POST /v1/train/import":                    model.ScopeImports,
	"POST /v1/me/connections/{provider}/start": model.ScopeConnections, "POST /v1/me/connections/{provider}/confirm": model.ScopeConnections,
}

// userPatterns is every pattern of the api's user chains, as newMux registers them.
func userPatterns(t *testing.T) []string {
	t.Helper()
	var got []string
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	newMux(quietHandler(), muxOptions{log: log, verifier: auth.NewAPIKey(controlsKey, uuid.New()), ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: config.ModeOff, authMode: config.AuthAPIKey, routes: func(p []string) { got = p }})
	if len(got) < 50 {
		t.Fatalf("newMux reported %d user routes", len(got))
	}
	return got
}

// Every registered user route is classified, every DELETE is on the narrow path, the narrow path is exactly the
// contract's, and each scope covers exactly the contract's routes. A new route fails here until it is classified.
func TestEveryUserRouteIsClassified(t *testing.T) {
	registered := userPatterns(t)
	for _, own := range ownChainRoutes {
		if !slices.Contains(registered, own) {
			t.Errorf("%s: an own chain's route is not reported", own)
		}
	}
	for _, p := range registered {
		c, ok := apiControls[p]
		switch {
		case !ok:
			t.Errorf("%s is not classified: add it to apiControls (cmd/api/controls.go) as the narrow path, a scope or plain", p)
		case strings.HasPrefix(p, http.MethodDelete+" ") && !c.Narrow:
			t.Errorf("%s: every DELETE is on the narrow path", p)
		case c.Narrow && !strings.HasPrefix(p, http.MethodDelete+" ") && !slices.Contains(contractNarrow, p):
			t.Errorf("%s is on the narrow path, which the contract does not list", p)
		case c.Scope != contractScopes[p]:
			t.Errorf("%s: scope %q, the contract says %q", p, c.Scope, contractScopes[p])
		case c.Narrow && (c.Scope != "" || c.Config):
			t.Errorf("%s: a narrow route is never paused", p)
		}
	}
	for p, c := range apiControls {
		if !slices.Contains(registered, p) && !notServedYet[p] {
			t.Errorf("%s is classified but not registered", p)
		}
		if c.Config && p != "GET /v1/config" {
			t.Errorf("%s: only GET /v1/config answers below the hard minimum outside the narrow path", p)
		}
	}
	for _, p := range contractNarrow {
		if !apiControls[p].Narrow {
			t.Errorf("%s: the contract puts it on the narrow path", p)
		}
	}
	for p, s := range contractScopes {
		if apiControls[p].Scope != s {
			t.Errorf("%s: the contract pauses it with %s", p, s)
		}
	}
}

// pathOf is a request path for a pattern: one value per wildcard.
func pathOf(pattern string) (method, path string) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		return http.MethodGet, "/v1/no-such-route"
	}
	repl := strings.NewReplacer("{provider}", "garmin", "{date}", "2026-12-20", "{day}", "2026-12-20")
	path = repl.Replace(path)
	for strings.Contains(path, "{") {
		i, j := strings.Index(path, "{"), strings.Index(path, "}")
		path = path[:i] + uuid.NewString() + path[j+1:]
	}
	return method, path
}

type launchMux struct {
	t      *testing.T
	srv    http.Handler
	user   model.User
	pauses []model.AdminMaintenancePause
}

// newLaunchMux is the api's mux (newMux) for one fixed user, on a closed pool, with the pause state p.pauses.
func newLaunchMux(t *testing.T, builds config.AppMinBuild, gate config.Mode, beta config.Beta, attest config.AppAttest) *launchMux {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://api@127.0.0.1:1/ryft")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	m := &launchMux{t: t, user: model.User{ID: uuid.New(), TZ: "UTC", BetaAccess: true}}
	h := quietHandler()
	h.st, h.beta = store.New(pool), beta
	log := h.log
	mux := newMux(h, muxOptions{log: log, verifier: auth.NewAPIKey(controlsKey, uuid.New()), ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: gate, attest: attest, authMode: config.AuthAPIKey, builds: builds,
		loadUser: func(_ context.Context, p auth.Principal) (model.User, error) {
			u := m.user
			u.ID = p.UserID
			return u, nil
		},
		pauses: func(context.Context) ([]model.AdminMaintenancePause, error) { return m.pauses, nil }})
	m.srv = httpx.Instrument(log, nil, httpx.Recover(httpx.SecurityHeaders(mux)))
	return m
}

func (m *launchMux) do(method, path, body string, headers ...string) (int, model.APIError, http.Header) {
	m.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	// A new account id per request (loadUser gives it m.user's state): the per-user rate limit never answers first.
	req.Header.Set("Authorization", "Bearer "+controlsKey+":"+uuid.NewString())
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	m.srv.ServeHTTP(rec, req)
	var e model.APIError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return rec.Code, e, rec.Header()
}

func launchCode(e model.APIError) string {
	if e.Code == nil {
		return ""
	}
	return *e.Code
}

func blockedNow() *time.Time { at := time.Now(); return &at }

// A blocked account: every user route outside the narrow path answers 403 account_blocked, GET /v1/config
// included, the import and the meal photo upload too; every narrow route reaches its handler; a granted
// AI consent is refused, a declined one is not. Unblocked, the routes answer again.
func TestBlockedAccountOnEveryAPIRoute(t *testing.T) {
	m := newLaunchMux(t, config.AppMinBuild{}, config.ModeOff, defaultBeta(), config.AppAttest{})
	m.user.BlockedAt = blockedNow()
	for _, p := range userPatterns(t) {
		method, path := pathOf(p)
		status, e, _ := m.do(method, path, `{}`)
		if apiControls[p].Narrow {
			if launchCode(e) == model.CodeAccountBlocked {
				t.Errorf("%s (narrow): %d %s", p, status, launchCode(e))
			}
		} else if status != http.StatusForbidden || launchCode(e) != model.CodeAccountBlocked || e.RequestID == "" {
			t.Errorf("%s: %d %+v, want 403 account_blocked", p, status, e)
		}
	}
	granted := `{"purpose":"meal_photo","choice":"granted","policy_version":"` + benchPolicy + `","app_version":"1.0","revision":"r1"}`
	if status, e, _ := m.do("POST", "/v1/me/ai-consent", granted); status != 403 || launchCode(e) != model.CodeAccountBlocked {
		t.Errorf("granted AI consent: %d %+v", status, e)
	}
	declined := `{"purpose":"meal_photo","choice":"declined","policy_version":"` + benchPolicy + `","app_version":"1.0"}`
	if _, e, _ := m.do("POST", "/v1/me/ai-consent", declined); launchCode(e) == model.CodeAccountBlocked {
		t.Errorf("declined AI consent: %+v", e)
	}
	m.user.BlockedAt = nil
	if _, e, _ := m.do("GET", "/v1/me", ""); launchCode(e) == model.CodeAccountBlocked {
		t.Errorf("unblocked: %+v", e)
	}
}

// Below the hard minimum: every user route but the narrow path and GET /v1/config answers 403 update_required; a
// granted AI consent too. Without the header, or with a malformed one, nothing is refused; the soft minimum
// refuses nothing.
func TestHardMinimumOnEveryAPIRoute(t *testing.T) {
	m := newLaunchMux(t, config.AppMinBuild{Soft: "20261220.000000", Hard: "20261210.000000"}, config.ModeOff, defaultBeta(), config.AppAttest{})
	for _, p := range userPatterns(t) {
		method, path := pathOf(p)
		status, e, _ := m.do(method, path, `{}`, model.HeaderAppBuild, "20261201.080000")
		if c := apiControls[p]; c.Narrow || c.Config {
			if launchCode(e) == model.CodeUpdateRequired {
				t.Errorf("%s (narrow or config): %d", p, status)
			}
		} else if status != http.StatusForbidden || launchCode(e) != model.CodeUpdateRequired {
			t.Errorf("%s: %d %+v, want 403 update_required", p, status, e)
		}
	}
	granted := `{"purpose":"meal_photo","choice":"granted","policy_version":"` + benchPolicy + `","app_version":"1.0","revision":"r1"}`
	if _, e, _ := m.do("POST", "/v1/me/ai-consent", granted, model.HeaderAppBuild, "20261201"); launchCode(e) != model.CodeUpdateRequired {
		t.Errorf("granted AI consent below hard: %+v", e)
	}
	for _, build := range []string{"", "not-a-build", "20261215.120000", "20261230"} {
		if _, e, _ := m.do("PATCH", "/v1/me", `{}`, model.HeaderAppBuild, build); launchCode(e) == model.CodeUpdateRequired {
			t.Errorf("build %q: refused", build)
		}
	}
}

// The contract's "Which answer wins" rows that the api decides.
func TestLaunchControlsPriorityOnTheAPI(t *testing.T) {
	ring, err := appattest.ParseRing(appattesttest.RingLine(5, 0xbeef))
	if err != nil {
		t.Fatal(err)
	}
	attestOn := config.AppAttest{Mode: config.ModeOn, Ring: ring}
	hard := config.AppMinBuild{Hard: "20261210"}
	old := []string{model.HeaderAppBuild, "20261201"}
	session := "/v1/sessions/" + uuid.NewString()

	// A block, no app token under on, a build below the hard minimum: GET /v1/insights → account_blocked.
	m := newLaunchMux(t, hard, config.ModeOff, defaultBeta(), attestOn)
	m.user.BlockedAt = blockedNow()
	if _, e, _ := m.do("GET", "/v1/insights", "", old...); launchCode(e) != model.CodeAccountBlocked {
		t.Errorf("blocked + attest + hard: %+v", e)
	}
	// No app token under on, a build below the hard minimum: the import → app_attest_required.
	m.user.BlockedAt = nil
	if _, e, _ := m.do("POST", "/v1/train/import", `{}`, old...); launchCode(e) != model.CodeAppAttestRequired {
		t.Errorf("attest + hard: %+v", e)
	}
	// A build below the hard minimum, training paused: update_required; GET /v1/config is not refused by it.
	m = newLaunchMux(t, hard, config.ModeOff, defaultBeta(), config.AppAttest{})
	m.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeTraining, RetryAfterSec: 300}, {Scope: model.ScopeImports, RetryAfterSec: 300},
		{Scope: model.ScopeConnections, RetryAfterSec: 300}}
	if _, e, _ := m.do("PUT", session, `{}`, old...); launchCode(e) != model.CodeUpdateRequired {
		t.Errorf("hard + paused: %+v", e)
	}
	if status, e, _ := m.do("GET", "/v1/config", "", old...); launchCode(e) == model.CodeUpdateRequired || status == http.StatusForbidden {
		t.Errorf("config below hard: %d %+v", status, e)
	}
	// training paused, no beta access, no consent (BETA_GATE on, CONSENT_ENFORCE on): maintenance, before the body.
	m = newLaunchMux(t, config.AppMinBuild{}, config.ModeOn, defaultBeta(), config.AppAttest{})
	m.user.BetaAccess = false
	m.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeTraining, RetryAfterSec: 120}, {Scope: model.ScopeImports, RetryAfterSec: 300},
		{Scope: model.ScopeConnections, RetryAfterSec: 300}}
	status, e, hdr := m.do("PUT", session, `not json at all`)
	if status != 503 || launchCode(e) != model.CodeMaintenance || e.Scope == nil || *e.Scope != model.ScopeTraining ||
		e.State == nil || *e.State != model.MaintenancePaused || hdr.Get("Retry-After") != "120" {
		t.Errorf("paused + no access + no consent: %d %v %+v", status, hdr, e)
	}
	if _, e, _ := m.do("POST", "/v1/train/import", `{}`); launchCode(e) != model.CodeMaintenance {
		t.Errorf("imports paused: %+v", e)
	}
	if _, e, _ := m.do("POST", "/v1/me/connections/garmin/start", `{}`); launchCode(e) != model.CodeMaintenance {
		t.Errorf("connections paused: %+v", e)
	}
	// Resumed: the invite gate, then (with access) the consent gate answer as before.
	m.pauses = nil
	if _, e, _ := m.do("POST", "/v1/train/import", `{}`); launchCode(e) != model.CodeInviteRequired {
		t.Errorf("no access, no consent: %+v", e)
	}
	m.user.BetaAccess = true
	if _, e, _ := m.do("PUT", session, `{}`); launchCode(e) != model.CodeConsentRequired {
		t.Errorf("no consent: %+v", e)
	}
	// A pause covers no route outside its scope: the withdrawal, the exports, the journal.
	m.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeAll, RetryAfterSec: 300}}
	for _, p := range []string{"DELETE /v1/me/consent", "DELETE /v1/me", "GET /v1/me/nutrition-export", "PUT /v1/journal/{day}", "GET /v1/config", "POST /v1/me/consent"} {
		method, path := pathOf(p)
		if _, e, _ := m.do(method, path, `{}`); launchCode(e) == model.CodeMaintenance {
			t.Errorf("%s paused by all", p)
		}
	}
}

// The pause state cannot be read: the scoped routes answer 503 unknown with Retry-After 30, the others go on.
func TestFailedPauseReadOnTheAPI(t *testing.T) {
	m := newLaunchMux(t, config.AppMinBuild{}, config.ModeOff, defaultBeta(), config.AppAttest{})
	h := quietHandler()
	pool, _ := pgxpool.New(context.Background(), "postgres://api@127.0.0.1:1/ryft")
	pool.Close()
	h.st = store.New(pool)
	// No pauses option: the store's read, which fails on the closed pool.
	mux := newMux(h, muxOptions{log: h.log, verifier: auth.NewAPIKey(controlsKey, uuid.New()), ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: config.ModeOff, authMode: config.AuthAPIKey,
		loadUser: func(_ context.Context, p auth.Principal) (model.User, error) {
			return model.User{ID: p.UserID, TZ: "UTC"}, nil
		}})
	m.srv = httpx.Instrument(h.log, nil, httpx.Recover(httpx.SecurityHeaders(mux)))
	status, e, hdr := m.do("PUT", "/v1/sessions/"+uuid.NewString(), `{}`)
	if status != 503 || launchCode(e) != model.CodeMaintenance || *e.Scope != model.ScopeTraining || *e.State != model.MaintenanceStateUnknown ||
		hdr.Get("Retry-After") != "30" {
		t.Fatalf("unknown: %d %v %+v", status, hdr, e)
	}
	for _, p := range []string{"GET /v1/me", "DELETE /v1/me/consent", "PUT /v1/journal/{day}"} {
		method, path := pathOf(p)
		if _, e, _ := m.do(method, path, `{}`); launchCode(e) == model.CodeMaintenance {
			t.Errorf("%s refused by the failed read", p)
		}
	}
	if h.launch == nil || h.launch.Pauses == nil {
		t.Fatal("newMux did not default to the store's pause state")
	}
}
