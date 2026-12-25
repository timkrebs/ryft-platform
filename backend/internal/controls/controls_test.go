package controls

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
)

// bench is Block → Launch around a handler that records whether it ran and whether it read the body, on a
// table of three routes.
type bench struct {
	c       *Controls
	reads   atomic.Int32 // pause reads
	pauses  []model.AdminMaintenancePause
	readErr error
	reached atomic.Int32
}

var benchTable = Table{
	"PUT /v1/sessions/{id}": In(model.ScopeTraining),
	"POST /v1/sync":         In(model.ScopeSync),
	"GET /v1/config":        ConfigRead,
	"DELETE /v1/me/consent": NarrowPath,
	"PATCH /v1/me":          Plain,
}

func newBench(builds config.AppMinBuild) *bench {
	b := &bench{}
	patterns := make([]string, 0, len(benchTable))
	for p := range benchTable {
		patterns = append(patterns, p)
	}
	b.c = &Controls{Service: "test", Lookup: Lookup(patterns...), Table: benchTable, Builds: builds,
		Pauses: func(context.Context) ([]model.AdminMaintenancePause, error) {
			b.reads.Add(1)
			return b.pauses, b.readErr
		}}
	return b
}

type answer struct {
	status int
	header http.Header
	body   model.APIError
}

func (b *bench) do(method, path string, user model.User, build string) answer {
	body := &trackedBody{r: strings.NewReader(`{"x":1}`)}
	req := httptest.NewRequest(method, path, body)
	if build != "" {
		req.Header.Set(model.HeaderAppBuild, build)
	}
	req = req.WithContext(auth.WithUser(req.Context(), user))
	rec := httptest.NewRecorder()
	rec.Header().Set("X-Request-ID", "req-1")
	b.c.Block(b.c.Launch(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.reached.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))).ServeHTTP(rec, req)
	var e model.APIError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if body.read && rec.Code != http.StatusNoContent {
		panic("a refusal read the body")
	}
	return answer{rec.Code, rec.Header(), e}
}

type trackedBody struct {
	r    *strings.Reader
	read bool
}

func (t *trackedBody) Read(p []byte) (int, error) { t.read = true; return t.r.Read(p) }

func code(a answer) string {
	if a.body.Code == nil {
		return ""
	}
	return *a.body.Code
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

var (
	someone = model.User{ID: uuid.New()}
	blocked = func() model.User {
		at := time.Now()
		return model.User{ID: uuid.New(), BlockedAt: &at}
	}()
)

// Absent = open: no pause row, no block, no minimum and no header refuse nothing; a route outside every scope
// never reads the pause state.
func TestAbsentIsOpen(t *testing.T) {
	b := newBench(config.AppMinBuild{})
	for _, r := range []struct{ method, path string }{{"PUT", "/v1/sessions/1"}, {"POST", "/v1/sync"}, {"GET", "/v1/config"},
		{"DELETE", "/v1/me/consent"}, {"PATCH", "/v1/me"}} {
		if a := b.do(r.method, r.path, someone, ""); a.status != http.StatusNoContent {
			t.Errorf("%s %s: %d %+v", r.method, r.path, a.status, a.body)
		}
	}
	if got := b.reads.Load(); got != 2 {
		t.Errorf("pause reads: %d, want 2 (the two scoped routes only)", got)
	}
	// A minimum without a header, or with a malformed one, admits.
	b = newBench(config.AppMinBuild{Hard: "20261210"})
	for _, build := range []string{"", "v20261201", "1.2.3.4.5", "20261201-beta"} {
		if a := b.do("PATCH", "/v1/me", someone, build); a.status != http.StatusNoContent {
			t.Errorf("build %q: %d", build, a.status)
		}
	}
}

// A paused scope answers 503 maintenance before the handler and the body: Retry-After, code, scope, state and
// the request id; another scope and the narrow path still answer. all names the route's own scope when both are
// paused, with the larger Retry-After.
func TestPauseAnswers503BeforeTheBody(t *testing.T) {
	b := newBench(config.AppMinBuild{})
	b.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeTraining, RetryAfterSec: 300}}
	before := testutil.ToFloat64(metrics.LaunchRefusals.WithLabelValues(model.CodeMaintenance, model.ScopeTraining, model.MaintenancePaused, "test"))
	a := b.do("PUT", "/v1/sessions/1", someone, "")
	if a.status != http.StatusServiceUnavailable || code(a) != model.CodeMaintenance || str(a.body.Scope) != model.ScopeTraining ||
		str(a.body.State) != model.MaintenancePaused || a.header.Get("Retry-After") != "300" || a.body.RequestID != "req-1" || a.body.Error == "" {
		t.Fatalf("paused: %d %v %+v", a.status, a.header, a.body)
	}
	if got := testutil.ToFloat64(metrics.LaunchRefusals.WithLabelValues(model.CodeMaintenance, model.ScopeTraining, model.MaintenancePaused, "test")) - before; got != 1 {
		t.Errorf("counted %v", got)
	}
	if b.reached.Load() != 0 {
		t.Fatal("the handler ran")
	}
	for _, r := range []struct{ method, path string }{{"POST", "/v1/sync"}, {"DELETE", "/v1/me/consent"}, {"PATCH", "/v1/me"}, {"GET", "/v1/config"}} {
		if a := b.do(r.method, r.path, someone, ""); a.status != http.StatusNoContent {
			t.Errorf("%s %s under a training pause: %d", r.method, r.path, a.status)
		}
	}

	b.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeAll, RetryAfterSec: 600}}
	if a := b.do("POST", "/v1/sync", someone, ""); a.status != 503 || str(a.body.Scope) != model.ScopeAll || a.header.Get("Retry-After") != "600" {
		t.Errorf("all: %d %v %+v", a.status, a.header, a.body)
	}
	if a := b.do("DELETE", "/v1/me/consent", someone, ""); a.status != http.StatusNoContent {
		t.Errorf("all pauses no withdrawal: %d", a.status)
	}
	b.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeAll, RetryAfterSec: 600}, {Scope: model.ScopeSync, RetryAfterSec: 120}}
	if a := b.do("POST", "/v1/sync", someone, ""); str(a.body.Scope) != model.ScopeSync || a.header.Get("Retry-After") != "600" {
		t.Errorf("sync and all: %v %+v", a.header, a.body)
	}
	b.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeAll, RetryAfterSec: 60}, {Scope: model.ScopeSync, RetryAfterSec: 900}}
	if a := b.do("POST", "/v1/sync", someone, ""); str(a.body.Scope) != model.ScopeSync || a.header.Get("Retry-After") != "900" {
		t.Errorf("sync and all, sync's larger: %v %+v", a.header, a.body)
	}
	// Resumed: the same request goes through.
	b.pauses = nil
	if a := b.do("PUT", "/v1/sessions/1", someone, ""); a.status != http.StatusNoContent {
		t.Errorf("resumed: %d", a.status)
	}
}

// A failed read is closed for the request's scope only: 503 unknown with Retry-After 30; the routes outside every
// scope never read and answer.
func TestFailedPauseReadIsUnknownForThatScopeOnly(t *testing.T) {
	b := newBench(config.AppMinBuild{})
	b.readErr = errors.New("connection refused")
	for _, r := range []struct{ method, path, scope string }{{"PUT", "/v1/sessions/1", model.ScopeTraining}, {"POST", "/v1/sync", model.ScopeSync}} {
		a := b.do(r.method, r.path, someone, "")
		if a.status != 503 || code(a) != model.CodeMaintenance || str(a.body.Scope) != r.scope ||
			str(a.body.State) != model.MaintenanceStateUnknown || a.header.Get("Retry-After") != "30" {
			t.Errorf("%s %s: %d %v %+v", r.method, r.path, a.status, a.header, a.body)
		}
	}
	reads := b.reads.Load()
	for _, r := range []struct{ method, path string }{{"DELETE", "/v1/me/consent"}, {"PATCH", "/v1/me"}, {"GET", "/v1/config"}} {
		if a := b.do(r.method, r.path, someone, ""); a.status != http.StatusNoContent {
			t.Errorf("%s %s: %d", r.method, r.path, a.status)
		}
	}
	if b.reads.Load() != reads {
		t.Error("a route outside every scope read the pause state")
	}
	if got := b.c.MaintenanceState(context.Background()); got.State != model.MaintenanceUnknown || got.Paused == nil || len(got.Paused) != 0 {
		t.Errorf("config's state: %+v", got)
	}
	// A pause read that hangs is cut by the timeout and is unknown, not open.
	slow := &Controls{Lookup: b.c.Lookup, Table: benchTable, Pauses: func(ctx context.Context) ([]model.AdminMaintenancePause, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	req := httptest.NewRequest(http.MethodPost, "/v1/sync", nil)
	ctx, cancel := context.WithTimeout(req.Context(), 50*time.Millisecond)
	defer cancel()
	rec := httptest.NewRecorder()
	slow.Launch(http.NotFoundHandler()).ServeHTTP(rec, req.WithContext(ctx))
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), `"state":"unknown"`) {
		t.Errorf("slow read: %d %s", rec.Code, rec.Body)
	}
}

// Only the operator's pause is an expected 503 (review SRE1): an unknown state counts against availability and is an
// error line, which names the scope and never an account.
func TestOnlyAPauseIsExpectedUnavailable(t *testing.T) {
	var logs strings.Builder
	for _, c := range []struct {
		name     string
		read     Pauses
		expected bool
	}{
		{"paused", func(context.Context) ([]model.AdminMaintenancePause, error) {
			return []model.AdminMaintenancePause{{Scope: model.ScopeSync, RetryAfterSec: 60}}, nil
		}, true},
		{"unknown", func(context.Context) ([]model.AdminMaintenancePause, error) {
			return nil, errors.New("connection refused")
		}, false},
	} {
		ctrl := &Controls{Lookup: func(*http.Request) string { return "POST /v1/sync" }, Table: benchTable, Pauses: c.read,
			Log: slog.New(slog.NewJSONHandler(&logs, nil))}
		marked := false
		req := httptest.NewRequest(http.MethodPost, "/v1/sync", nil)
		req = req.WithContext(httpx.WithExpectedUnavailable(req.Context(), func() { marked = true }))
		rec := httptest.NewRecorder()
		ctrl.Launch(http.NotFoundHandler()).ServeHTTP(rec, req)
		if rec.Code != 503 || marked != c.expected {
			t.Errorf("%s: %d, marked expected %v", c.name, rec.Code, marked)
		}
	}
	if !strings.Contains(logs.String(), `"level":"ERROR","msg":"maintenance state unknown","scope":"sync"`) {
		t.Errorf("the unknown state's line: %s", logs.String())
	}
}

// A blocked account gets 403 account_blocked everywhere but the narrow path, GET /v1/config included; nothing is
// read or run. Unblocked (the next request's row), it is served.
func TestBlockedAccount(t *testing.T) {
	b := newBench(config.AppMinBuild{})
	for _, r := range []struct{ method, path string }{{"PUT", "/v1/sessions/1"}, {"POST", "/v1/sync"}, {"GET", "/v1/config"}, {"PATCH", "/v1/me"}, {"GET", "/v1/unknown"}} {
		if a := b.do(r.method, r.path, blocked, ""); a.status != 403 || code(a) != model.CodeAccountBlocked || a.body.RequestID != "req-1" {
			t.Errorf("%s %s: %d %+v", r.method, r.path, a.status, a.body)
		}
	}
	if b.reached.Load() != 0 || b.reads.Load() != 0 {
		t.Fatal("a blocked request ran the handler or read the pauses")
	}
	if a := b.do("DELETE", "/v1/me/consent", blocked, ""); a.status != http.StatusNoContent {
		t.Errorf("the narrow path: %d", a.status)
	}
	if a := b.do("PATCH", "/v1/me", someone, ""); a.status != http.StatusNoContent {
		t.Errorf("unblocked: %d", a.status)
	}
}

// The hard minimum: 403 update_required below it, GET /v1/config and the narrow path still answer, a build at or
// above it is served; the soft minimum refuses nothing. AppUpdate reports each state.
func TestMinimumBuild(t *testing.T) {
	b := newBench(config.AppMinBuild{Soft: "20261220.000000", Hard: "20261210.000000"})
	if a := b.do("PATCH", "/v1/me", someone, "20261201.080000"); a.status != 403 || code(a) != model.CodeUpdateRequired {
		t.Errorf("below hard: %d %+v", a.status, a.body)
	}
	for _, r := range []struct{ method, path string }{{"GET", "/v1/config"}, {"DELETE", "/v1/me/consent"}} {
		if a := b.do(r.method, r.path, someone, "20261201.080000"); a.status != http.StatusNoContent {
			t.Errorf("%s %s below hard: %d", r.method, r.path, a.status)
		}
	}
	for _, build := range []string{"20261210", "20261215.1", "20261230"} {
		if a := b.do("PATCH", "/v1/me", someone, build); a.status != http.StatusNoContent {
			t.Errorf("%s (at or above hard): %d", build, a.status)
		}
	}
	for _, c := range []struct {
		builds config.AppMinBuild
		build  string
		state  string
	}{
		{config.AppMinBuild{}, "", model.AppUpdateNone},
		{config.AppMinBuild{}, "20200101", model.AppUpdateNone},
		{config.AppMinBuild{Soft: "20261220"}, "", model.AppUpdateUnknown},
		{config.AppMinBuild{Soft: "20261220"}, "x", model.AppUpdateUnknown},
		{config.AppMinBuild{Soft: "20261220"}, "20261218.120000", model.AppUpdateSoft},
		{config.AppMinBuild{Soft: "20261220"}, "20261220", model.AppUpdateNone},
		{config.AppMinBuild{Soft: "20261220", Hard: "20261210"}, "20261201.080000", model.AppUpdateHard},
	} {
		r := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
		if c.build != "" {
			r.Header.Set(model.HeaderAppBuild, c.build)
		}
		got := (&Controls{Builds: c.builds}).AppUpdate(r)
		if got.State != c.state || str(got.SoftMinBuild) != c.builds.Soft || str(got.HardMinBuild) != c.builds.Hard ||
			(c.builds.Soft == "") != (got.SoftMinBuild == nil) {
			t.Errorf("%+v %q: %+v", c.builds, c.build, got)
		}
	}
	// The soft minimum only: served.
	b = newBench(config.AppMinBuild{Soft: "20261220"})
	if a := b.do("POST", "/v1/sync", someone, "20261201"); a.status != http.StatusNoContent {
		t.Errorf("below soft: %d", a.status)
	}
}

// The contract's priority among the controls: a block before the hard minimum and a pause, the hard minimum
// before a pause.
func TestPriority(t *testing.T) {
	b := newBench(config.AppMinBuild{Hard: "20261210"})
	b.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeSync, RetryAfterSec: 300}}
	if a := b.do("POST", "/v1/sync", blocked, "20261201"); code(a) != model.CodeAccountBlocked {
		t.Errorf("blocked, paused, hard: %d %+v", a.status, a.body)
	}
	if a := b.do("POST", "/v1/sync", someone, "20261201"); code(a) != model.CodeUpdateRequired {
		t.Errorf("paused, hard: %d %+v", a.status, a.body)
	}
	if a := b.do("POST", "/v1/sync", someone, "20261211"); code(a) != model.CodeMaintenance {
		t.Errorf("paused: %d %+v", a.status, a.body)
	}
}

func TestMaintenanceStateLists(t *testing.T) {
	since := time.Date(2026, 12, 25, 8, 40, 0, 0, time.UTC)
	c := &Controls{Pauses: func(context.Context) ([]model.AdminMaintenancePause, error) {
		return []model.AdminMaintenancePause{{Scope: "sync", RetryAfterSec: 300, Since: since, Reason: "secret reason"}}, nil
	}}
	got := c.MaintenanceState(context.Background())
	raw, _ := json.Marshal(got)
	if string(raw) != `{"state":"known","paused":[{"scope":"sync","retry_after_sec":300,"since":"2026-12-25T08:40:00Z"}]}` {
		t.Errorf("%s", raw)
	}
	none := (&Controls{}).MaintenanceState(context.Background())
	if raw, _ := json.Marshal(none); string(raw) != `{"state":"known","paused":[]}` {
		t.Errorf("nothing paused: %s", raw)
	}
}
