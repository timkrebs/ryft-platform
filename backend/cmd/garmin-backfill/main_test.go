package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

const testKey = "admin-key-never-printed"

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

// Chunks are calendar days: exact boundaries, the last one partial, a clock-change day counted as one day.
func TestChunks(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		max      int
		want     []string
	}{
		{"2026-12-01", "2026-12-14", 7, []string{"2026-12-01..2026-12-07", "2026-12-08..2026-12-14"}},
		{"2026-12-01", "2026-12-10", 7, []string{"2026-12-01..2026-12-07", "2026-12-08..2026-12-10"}},
		{"2026-03-27", "2026-03-31", 2, []string{"2026-03-27..2026-03-28", "2026-03-29..2026-03-30", "2026-03-31..2026-03-31"}},
		{"2026-10-24", "2026-10-26", 3, []string{"2026-10-24..2026-10-26"}},
		{"2026-12-01", "2026-12-01", 30, []string{"2026-12-01..2026-12-01"}},
		{"2026-12-31", "2027-01-02", 1, []string{"2026-12-31..2026-12-31", "2027-01-01..2027-01-01", "2027-01-02..2027-01-02"}},
	} {
		var got []string
		for _, c := range chunks(day(tc.from), day(tc.to), tc.max) {
			got = append(got, c.String())
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s..%s by %d: %v, want %v", tc.from, tc.to, tc.max, got, tc.want)
		}
	}
	if chunks(day("2026-12-02"), day("2026-12-01"), 7) != nil || chunks(day("2026-12-01"), day("2026-12-02"), 0) != nil {
		t.Fatal("an empty range or a zero limit gave chunks")
	}
}

// fakeAPI answers the route: dry runs ready (or the state given), and requests the next state of the script.
type fakeAPI struct {
	mu      sync.Mutex
	t       *testing.T
	user    uuid.UUID
	limits  *model.GarminBackfillLimits
	dry     string   // the dry run's state
	script  []string // the states of the requests, in order
	status  int      // non-zero: answer this HTTP status instead
	bodies  []model.GarminBackfillPost
	nRequst int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/users/"+f.user.String()+"/garmin/backfill" ||
		r.Header.Get("Authorization") != "Bearer "+testKey {
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	}
	var b model.GarminBackfillPost
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.DryRun == nil {
		f.t.Error("the body must always say dry_run")
	}
	f.bodies = append(f.bodies, b)
	if f.status != 0 {
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(`{"error":"provider.example text"}`))
		return
	}
	a := model.GarminBackfillAnswer{Type: b.Type, From: b.From, To: b.To, DryRun: *b.DryRun, State: f.dry, Limits: f.limits}
	if !*b.DryRun {
		a.State = model.BackfillAccepted
		if f.nRequst < len(f.script) {
			a.State = f.script[f.nRequst]
		}
		f.nRequst++
	}
	n := 3
	a.StoredNights = &n
	_ = json.NewEncoder(w).Encode(a)
}

func (f *fakeAPI) requests() []model.GarminBackfillPost {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.GarminBackfillPost
	for _, b := range f.bodies {
		if !*b.DryRun {
			out = append(out, b)
		}
	}
	return out
}

type runOut struct {
	code   int
	out    string
	sleeps []time.Duration
}

func runWith(t *testing.T, f *fakeAPI, args ...string) runOut {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var out, errOut strings.Builder
	var sleeps []time.Duration
	env := map[string]string{"API_URL": srv.URL, "ADMIN_API_KEY": testKey}
	code := run(t.Context(), append([]string{"-user", f.user.String()}, args...), &out, &errOut, func(k string) string { return env[k] },
		srv.Client(), func(d time.Duration) { sleeps = append(sleeps, d) })
	all := out.String() + errOut.String()
	for _, secret := range []string{testKey, f.user.String(), f.user.String()[:8], "provider.example", "Bearer"} {
		if strings.Contains(all, secret) {
			t.Fatalf("the output holds %q:\n%s", secret, all)
		}
	}
	return runOut{code, all, sleeps}
}

func newFake(t *testing.T) *fakeAPI {
	return &fakeAPI{t: t, user: uuid.New(), dry: model.BackfillReady,
		limits: &model.GarminBackfillLimits{MaxDays: 5, MaxAgeDays: 111, SpacingSeconds: 33}} // invented limits

}

// The dry run (the default) only dry-runs: the plan per type, the checks, chunks, calls and the expected time.
func TestDryRunNeverRequests(t *testing.T) {
	f := newFake(t)
	r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-10")
	if r.code != 0 || len(f.requests()) != 0 || len(r.sleeps) != 0 {
		t.Fatalf("exit %d, requests %d:\n%s", r.code, len(f.requests()), r.out)
	}
	for _, want := range []string{"hrv: 2 chunk(s) of at most 5 days, 2 call(s), expected time 1m6s", "sleep: 2 chunk(s)",
		"1/2 2026-11-01..2026-11-05: ready (stored_nights=3)", "2/2 2026-11-06..2026-11-10: ready", "checks: served=-"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("missing %q:\n%s", want, r.out)
		}
	}
	// A chunk that is not ready: printed, exit 1, still nothing requested.
	f = newFake(t)
	f.dry = model.BackfillBeforeConnection
	if r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-02", "-types", "sleep"); r.code != 1 || len(f.requests()) != 0 ||
		!strings.Contains(r.out, "before_connection") {
		t.Fatalf("not ready: %d\n%s", r.code, r.out)
	}
	// No limits (not configured): stops for that type.
	f = newFake(t)
	f.dry, f.limits = model.BackfillNotConfigured, nil
	if r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-02", "-types", "sleep"); r.code != 1 || !strings.Contains(r.out, "not_configured (no limits)") {
		t.Fatalf("not configured: %d\n%s", r.code, r.out)
	}
}

// -request: chunk by chunk, the spacing (plus the margin) between calls and between types, all accepted.
func TestRequestChunkByChunk(t *testing.T) {
	f := newFake(t)
	r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-10", "-request")
	reqs := f.requests()
	if r.code != 0 || len(reqs) != 4 || reqs[0].Type != "hrv" || reqs[2].Type != "sleep" || reqs[1].From != "2026-11-06" || reqs[1].To != "2026-11-10" {
		t.Fatalf("exit %d, %d requests:\n%s", r.code, len(reqs), r.out)
	}
	if len(r.sleeps) != 3 || r.sleeps[0] != 33*time.Second+spacingMargin {
		t.Fatalf("sleeps %v", r.sleeps)
	}
	if reqs[0].Repeat {
		t.Fatal("repeat without -repeat")
	}
	f = newFake(t)
	if r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-02", "-types", "sleep", "-request", "-repeat"); r.code != 0 || !f.requests()[0].Repeat {
		t.Fatal("-repeat not passed")
	}
}

// The first state other than accepted stops the client: nothing after it is requested, exit 1.
func TestRequestStopsOnTheFirstRefusal(t *testing.T) {
	for _, state := range []string{model.BackfillProviderRateLimit, model.BackfillProviderDuplicate, model.BackfillProviderUnavailable,
		model.BackfillUnknownOutcome, model.BackfillAlreadyRequested, model.BackfillTooSoon, model.BackfillNoConsent, model.BackfillTokenExpired} {
		f := newFake(t)
		f.script = []string{model.BackfillAccepted, state}
		r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-21", "-request")
		if r.code != 1 || len(f.requests()) != 2 || !strings.Contains(r.out, "2/5 2026-11-06..2026-11-10: "+state) || !strings.Contains(r.out, "stopped at 2/5") {
			t.Errorf("%s: exit %d, %d requests:\n%s", state, r.code, len(f.requests()), r.out)
		}
	}
	// The api itself fails (no evaluated answer): stopped, its body never printed.
	f := newFake(t)
	f.status = http.StatusInternalServerError
	if r := runWith(t, f, "-from", "2026-11-01", "-to", "2026-11-02", "-request"); r.code != 1 || !strings.Contains(r.out, "the api answered 500") {
		t.Fatalf("api failure: %d\n%s", r.code, r.out)
	}
}

func TestUsage(t *testing.T) {
	f := newFake(t)
	for _, args := range [][]string{
		{"-from", "2026-11-01", "-to", "2026-11-02", "-dry-run", "-request"},
		{"-from", "2026-11-01", "-to", "2026-11-02", "-dry-run=false"},
		{"-from", "2026-11-01", "-to", "2026-11-02", "-repeat"},
		{"-from", "2026-11-02", "-to", "2026-11-01"},
		{"-from", "2026-11-01", "-to", "2026-11-02", "-types", "steps"},
		{"-from", "2026-11-01", "-to", "2026-11-02", "-types", "hrv,hrv"},
		{"-from", "yesterday", "-to", "2026-11-02"},
	} {
		if r := runWith(t, f, args...); r.code != exitUsage {
			t.Errorf("%v: exit %d", args, r.code)
		}
	}
	if len(f.bodies) != 0 {
		t.Fatal("a usage error reached the api")
	}
	var out strings.Builder
	if code := run(t.Context(), []string{"-user", f.user.String(), "-from", "2026-11-01", "-to", "2026-11-02"}, &out, &out,
		func(string) string { return "" }, http.DefaultClient, func(time.Duration) {}); code != exitUsage {
		t.Fatal("ran without ADMIN_API_KEY")
	}
}

// The admin key goes over https, or over http only to this machine.
func TestAPIBase(t *testing.T) {
	for raw, ok := range map[string]bool{
		"":                          true,
		"https://api.example.test/": true,
		"http://localhost:8080":     true,
		"http://127.0.0.1:8080":     true,
		"http://[::1]:8080":         true,
		"http://api.example.test":   false,
		"http://10.0.0.5:8080":      false,
		"http://localhost.example":  false,
		"ftp://localhost":           false,
		"https://u:p@api.test":      false,
		"https://api.test/?a=b":     false,
	} {
		if _, got := apiBase(raw); got != ok {
			t.Errorf("%q: %v, want %v", raw, got, ok)
		}
	}
}
