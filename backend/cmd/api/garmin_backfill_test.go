package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/connect/providertest"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/sealed"
	"github.com/timkrebs/ryft/internal/store"
)

// The owner's re-delivery route (garmin_backfill.go) against a fake provider (httptest) and a fake store: every check
// in its order, one call at most, the provider's answer by status class, and nothing of the provider's or the token in
// the answer or the log. The store is an interface whose writes are not implemented: a refresh, a needs_reauth or a
// disconnect from this path would panic the test.

const bfPolicy = "2026-12-17"
const bfToken = "access-token-never-shown"

// bfStore is the fake: the account, its link, what is stored, the earlier requests and the consent re-check.
type bfStore struct {
	connectStore
	mu       sync.Mutex
	owner    uuid.UUID
	flagOff  bool
	blocked  bool
	link     store.BackfillLink
	linkErr  error
	nights   int
	earlier  []store.BackfillRequest
	current  bool // RefreshConsentCurrent's answer
	rechecks int
	claims   int
}

func (s *bfStore) ConnectPreviewAccount(_ context.Context, u uuid.UUID) (bool, error) {
	return u == s.owner, nil
}
func (s *bfStore) Flags(context.Context) ([]model.FeatureFlag, error) {
	if s.flagOff {
		return nil, nil
	}
	return []model.FeatureFlag{{Key: model.FlagConnectGarmin, Enabled: true, AllowUserIDs: []uuid.UUID{s.owner}}}, nil
}
func (s *bfStore) GetUser(_ context.Context, id uuid.UUID) (model.User, *time.Location, error) {
	u := model.User{ID: id, TZ: "Europe/Berlin"}
	if s.blocked {
		at := time.Now()
		u.BlockedAt = &at
	}
	loc, _ := time.LoadLocation("Europe/Berlin")
	return u, loc, nil
}
func (s *bfStore) BackfillLink(context.Context, uuid.UUID, string, model.ConnectGate) (store.BackfillLink, error) {
	return s.link, s.linkErr
}
func (s *bfStore) StoredDirectNights(context.Context, uuid.UUID, string, string, time.Time, time.Time) (int, error) {
	return s.nights, nil
}
func (s *bfStore) BackfillRequests(context.Context, uuid.UUID) ([]store.BackfillRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.earlier), nil
}

// ClaimBackfill decides under the fake's lock and, when admitted, adds the claim row (state requested, age 0) in
// front, as the store's transaction does; the answer's row is the admin chain's and not written here.
func (s *bfStore) ClaimBackfill(_ context.Context, _ uuid.UUID, decide func([]store.BackfillRequest) bool, claim store.AuditEntry) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !decide(slices.Clone(s.earlier)) {
		return false, nil
	}
	s.claims++
	d := claim.Details
	row := store.BackfillRequest{Type: d["type"].(string), From: d["from"].(string), To: d["to"].(string), State: d["state"].(string),
		RequestID: "claim-" + strconv.Itoa(s.claims)}
	s.earlier = append([]store.BackfillRequest{row}, s.earlier...)
	return true, nil
}
func (s *bfStore) RefreshConsentCurrent(_ context.Context, u uuid.UUID, id int64, provider string, _ model.ConnectGate) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rechecks++
	return s.current && u == s.owner && id == s.link.ConsentID && provider == "garmin", nil
}

// bfProvider is the fake provider: it records each request and answers with status (and Retry-After), or hangs.
type bfProvider struct {
	mu         sync.Mutex
	status     int
	retryAfter string
	hang       chan struct{}
	requests   []*url.URL
	auth       []string
	onRequest  func()
}

func (p *bfProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.requests, p.auth = append(p.requests, r.URL), append(p.auth, r.Header.Get("Authorization"))
	status, retry, hang, on := p.status, p.retryAfter, p.hang, p.onRequest
	p.mu.Unlock()
	if on != nil {
		on()
	}
	if hang != nil {
		<-hang
		return
	}
	if retry != "" {
		w.Header().Set("Retry-After", retry)
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte("provider body text"))
}

func (p *bfProvider) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

type bfRig struct {
	t    *testing.T
	st   *bfStore
	prov *bfProvider
	srv  *httptest.Server
	c    *connectAPI
	logs *lockedBuffer
	loc  *time.Location
	now  time.Time
}

func newBFRig(t *testing.T) *bfRig {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	rg := &bfRig{t: t, prov: &bfProvider{status: http.StatusAccepted}, logs: &lockedBuffer{}, loc: loc,
		now: time.Date(2026, 12, 28, 12, 0, 0, 0, loc)}
	rg.srv = providertest.Server(t, rg.prov)
	client := *rg.srv.Client()
	client.Timeout = 300 * time.Millisecond
	p := garmin.New(garmin.Config{Client: &client, Backfill: map[string]garmin.BackfillEndpoint{
		connect.KindSleep: {Method: http.MethodPost, URL: rg.srv.URL + "/redeliver?a={start}&b={end}"},
		connect.KindHRV:   {Method: http.MethodGet, URL: rg.srv.URL + "/redeliver/{start}/{end}"},
	}})
	reg, err := connect.NewRegistry(p)
	if err != nil {
		t.Fatal(err)
	}
	key, err := sealed.ParseKey(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	log := logx.NewWriter(rg.logs, "api", slog.LevelDebug)
	cfg := config.Connect{Providers: []string{"garmin"}, GarminPreview: true, Caps: map[string]int{"garmin": 1},
		GarminBackfill: config.GarminBackfill{Limits: true, MaxDays: 3, MaxAgeDays: 111, Spacing: 33 * time.Second}} // invented limits
	rg.c = newConnectAPI(nil, reg, cfg, key, config.Beta{PrivacyPolicyVersion: bfPolicy}, nil, log)
	rg.c.now = func() time.Time { return rg.now }
	owner := uuid.New()
	enc, err := rg.c.seal(bfToken, adAccess("garmin", owner))
	if err != nil {
		t.Fatal(err)
	}
	exp, due := rg.now.Add(6*time.Hour), rg.now.Add(72*time.Hour)
	rg.st = &bfStore{owner: owner, nights: 2, current: true, link: store.BackfillLink{Status: model.ConnectionConnected,
		Permissions: []string{"HEALTH_EXPORT"}, ConnectedAt: time.Date(2026, 10, 1, 9, 0, 0, 0, loc), AccessEnc: enc,
		AccessExpires: &exp, RefreshDue: &due, ConsentID: 7}}
	rg.c.st = rg.st
	return rg
}

func no() *bool { f := false; return &f }

// ask runs the route's logic for the owner; dry nil leaves dry_run out of the body.
func (rg *bfRig) ask(kind, from, to string, dry *bool, repeat bool) model.GarminBackfillAnswer {
	rg.t.Helper()
	a, _, err := rg.c.backfill(rg.t.Context(), rg.st.owner, model.GarminBackfillPost{Type: kind, From: from, To: to, DryRun: dry, Repeat: repeat},
		store.AuditEntry{})
	if err != nil {
		rg.t.Fatal(err)
	}
	return a
}

func TestGarminBackfillDryRunNeverCalls(t *testing.T) {
	rg := newBFRig(t)
	for _, dry := range []*bool{nil, func() *bool { b := true; return &b }()} {
		a := rg.ask("sleep", "2026-12-01", "2026-12-03", dry, false)
		if a.State != model.BackfillReady || !a.DryRun || rg.prov.calls() != 0 || rg.st.rechecks != 0 {
			t.Fatalf("dry run: %s, calls %d", a.State, rg.prov.calls())
		}
		if a.Limits == nil || a.Limits.MaxDays != 3 || a.Limits.MaxAgeDays != 111 || a.Limits.SpacingSeconds != 33 || a.StoredNights == nil || *a.StoredNights != 2 ||
			a.EarlierRequests == nil || *a.EarlierRequests != 0 || a.Token == nil || a.Token.AccessExpiresAt == nil {
			t.Fatalf("dry run answer: %+v", a)
		}
		for name, c := range map[string]*bool{"served": a.Checks.Served, "cap": a.Checks.CapOne, "configured": a.Checks.Configured,
			"range": a.Checks.Range, "blocked": a.Checks.NotBlocked, "paused": a.Checks.NotPaused, "link": a.Checks.Connected,
			"consent": a.Checks.Consent, "permission": a.Checks.Permission, "token": a.Checks.TokenValid, "spacing": a.Checks.Spacing,
			"repeat": a.Checks.NotRepeated} {
			if c == nil || !*c {
				t.Errorf("check %s not passed in a ready dry run", name)
			}
		}
	}
}

// One call per request; the half-open range [00:00 of the first day, 00:00 of the day after the last) in the account's
// zone, in Unix seconds, also across the clock change; the method and template of the type; the bearer.
func TestGarminBackfillCallsOnceWithTheZonesDays(t *testing.T) {
	for _, tc := range []struct{ kind, from, to string }{
		{"sleep", "2026-12-01", "2026-12-03"},
		{"hrv", "2026-10-24", "2026-10-26"}, // 2026-10-25 has 25 hours in Berlin
	} {
		rg := newBFRig(t)
		a := rg.ask(tc.kind, tc.from, tc.to, no(), false)
		if a.State != model.BackfillAccepted || rg.prov.calls() != 1 || rg.st.rechecks != 1 {
			t.Fatalf("%s: %s, calls %d, rechecks %d", tc.kind, a.State, rg.prov.calls(), rg.st.rechecks)
		}
		f, _ := time.ParseInLocation(time.DateOnly, tc.from, rg.loc)
		l, _ := time.ParseInLocation(time.DateOnly, tc.to, rg.loc)
		start, end := strconv.FormatInt(f.Unix(), 10), strconv.FormatInt(l.AddDate(0, 0, 1).Unix(), 10)
		u := rg.prov.requests[0]
		got := [2]string{u.Query().Get("a"), u.Query().Get("b")}
		if tc.kind == "hrv" {
			parts := strings.Split(strings.TrimPrefix(u.Path, "/redeliver/"), "/")
			got = [2]string{parts[0], parts[1]}
		}
		if got != [2]string{start, end} || rg.prov.auth[0] != "Bearer "+bfToken {
			t.Fatalf("%s: range %v, want [%s %s)", tc.kind, got, start, end)
		}
		if tc.kind == "hrv" && l.AddDate(0, 0, 1).Sub(f) != 73*time.Hour {
			t.Fatal("the DST range is not three calendar days")
		}
	}
}

// Every refusal before the call: its state, the check that failed is false, nothing after it evaluated, no call.
func TestGarminBackfillRefusalsBeforeTheCall(t *testing.T) {
	for _, tc := range []struct {
		name, kind, from, to, want string
		mod                        func(*bfRig)
		repeat                     bool
	}{
		{"flag off", "sleep", "2026-12-01", "2026-12-02", model.BackfillNotServed, func(rg *bfRig) { rg.st.flagOff = true }, false},
		{"cap not one", "sleep", "2026-12-01", "2026-12-02", model.BackfillCapNotOne, func(rg *bfRig) { rg.c.cfg.Caps["garmin"] = 2 }, false},
		{"limits unset", "sleep", "2026-12-01", "2026-12-02", model.BackfillNotConfigured, func(rg *bfRig) { rg.c.cfg.GarminBackfill.Limits = false }, false},
		{"another type", "steps", "2026-12-01", "2026-12-02", model.BackfillNotConfigured, nil, false},
		{"too long", "sleep", "2026-12-01", "2026-12-08", model.BackfillRangeTooLong, nil, false},
		{"too old", "sleep", "2026-08-29", "2026-08-30", model.BackfillRangeTooOld, func(rg *bfRig) {
			rg.st.link.ConnectedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, rg.loc)
		}, false},
		{"before the connection", "sleep", "2026-09-30", "2026-10-02", model.BackfillBeforeConnection, nil, false},
		{"from after to", "sleep", "2026-12-05", "2026-12-04", model.BackfillRangeInvalid, nil, false},
		{"today", "sleep", "2026-12-27", "2026-12-28", model.BackfillRangeInvalid, nil, false},
		{"blocked account", "sleep", "2026-12-01", "2026-12-02", model.BackfillAccountBlocked, func(rg *bfRig) { rg.st.blocked = true }, false},
		{"connections paused", "sleep", "2026-12-01", "2026-12-02", model.BackfillPaused, func(rg *bfRig) {
			rg.c.pauses = func(context.Context) ([]model.AdminMaintenancePause, error) {
				return []model.AdminMaintenancePause{{Scope: model.ScopeConnections}}, nil
			}
		}, false},
		{"pause state unreadable", "sleep", "2026-12-01", "2026-12-02", model.BackfillPaused, func(rg *bfRig) {
			rg.c.pauses = func(context.Context) ([]model.AdminMaintenancePause, error) { return nil, errors.New("down") }
		}, false},
		{"link removed", "sleep", "2026-12-01", "2026-12-02", model.BackfillNotConnected, func(rg *bfRig) { rg.st.linkErr = store.ErrNotFound }, false},
		{"link revoked", "sleep", "2026-12-01", "2026-12-02", model.BackfillNotConnected, func(rg *bfRig) {
			rg.st.link.Status, rg.st.link.AccessEnc = model.ConnectionRevoked, nil
		}, false},
		{"needs reauth", "sleep", "2026-12-01", "2026-12-02", model.BackfillNeedsReauth, func(rg *bfRig) { rg.st.link.Status = model.ConnectionNeedsReauth }, false},
		{"consent withdrawn", "sleep", "2026-12-01", "2026-12-02", model.BackfillNoConsent, func(rg *bfRig) { rg.st.link.ConsentID = 0 }, false},
		{"not shared", "hrv", "2026-12-01", "2026-12-02", model.BackfillNotShared, func(rg *bfRig) { rg.st.link.Permissions = []string{"ACTIVITY_EXPORT"} }, false},
		{"token does not open", "sleep", "2026-12-01", "2026-12-02", model.BackfillTokenUnreadable, func(rg *bfRig) { rg.st.link.AccessEnc = []byte("garbage") }, false},
		{"token expired", "sleep", "2026-12-01", "2026-12-02", model.BackfillTokenExpired, func(rg *bfRig) {
			past := rg.now.Add(-time.Minute)
			rg.st.link.AccessExpires = &past
		}, false},
		{"token expires during the call", "sleep", "2026-12-01", "2026-12-02", model.BackfillTokenExpired, func(rg *bfRig) {
			soon := rg.now.Add(5 * time.Second)
			rg.st.link.AccessExpires = &soon
		}, false},
		{"token expiry unknown", "sleep", "2026-12-01", "2026-12-02", model.BackfillTokenExpired, func(rg *bfRig) { rg.st.link.AccessExpires = nil }, false},
		{"too soon after a call", "sleep", "2026-12-01", "2026-12-02", model.BackfillTooSoon, func(rg *bfRig) {
			rg.st.earlier = []store.BackfillRequest{{Type: "hrv", From: "2026-11-01", To: "2026-11-02", State: model.BackfillProviderUnavailable, Age: 10 * time.Second}}
		}, false},
		{"already requested", "sleep", "2026-12-01", "2026-12-02", model.BackfillAlreadyRequested, func(rg *bfRig) {
			rg.st.earlier = []store.BackfillRequest{{Type: "sleep", From: "2026-12-02", To: "2026-12-08", State: model.BackfillAccepted, Age: time.Hour}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := newBFRig(t)
			if tc.mod != nil {
				tc.mod(rg)
			}
			for _, dry := range []*bool{nil, no()} {
				a := rg.ask(tc.kind, tc.from, tc.to, dry, tc.repeat)
				if a.State != tc.want || rg.prov.calls() != 0 || rg.st.rechecks != 0 || rg.st.claims != 0 {
					t.Fatalf("dry %v: %s, want %s; calls %d, claims %d", dry == nil, a.State, tc.want, rg.prov.calls(), rg.st.claims)
				}
				// The checks in order: true up to the failing one, it false, every later one null.
				failed := -1
				for i, c := range checksInOrder(a.Checks) {
					switch {
					case failed < 0 && c != nil && !*c:
						failed = i
					case failed < 0 && (c == nil || !*c):
						t.Fatalf("check %d is %v before the failing one", i, c)
					case failed >= 0 && c != nil:
						t.Fatalf("check %d evaluated after the failing check %d", i, failed)
					}
				}
				if failed < 0 {
					t.Fatal("no check failed")
				}
			}
		})
	}
}

func checksInOrder(c model.GarminBackfillChecks) []*bool {
	return []*bool{c.Served, c.CapOne, c.Configured, c.Range, c.NotBlocked, c.NotPaused, c.Connected, c.Consent, c.Permission,
		c.TokenValid, c.Spacing, c.NotRepeated}
}

// R1: accepted, unknown_outcome, provider_duplicate and a claim with no answer are earlier requests of the type; a
// refused or failed one is not.
func TestGarminBackfillEarlierRequestStates(t *testing.T) {
	for _, tc := range []struct {
		state string
		count bool
	}{
		{model.BackfillAccepted, true},
		{model.BackfillUnknownOutcome, true},
		{model.BackfillProviderDuplicate, true},
		{model.BackfillRequested, true},
		{model.BackfillProviderRateLimit, false},
		{model.BackfillProviderRefused, false},
		{model.BackfillProviderUnavailable, false},
		{model.BackfillNoConsent, false},
	} {
		rg := newBFRig(t)
		rg.st.earlier = []store.BackfillRequest{{Type: "sleep", From: "2026-12-01", To: "2026-12-03", State: tc.state, RequestID: "r1", Age: time.Hour}}
		a := rg.ask("sleep", "2026-12-03", "2026-12-04", no(), false)
		want := model.BackfillAccepted
		if tc.count {
			want = model.BackfillAlreadyRequested
		}
		if a.State != want || (rg.prov.calls() == 1) == tc.count {
			t.Errorf("%s: %s, calls %d, want %s", tc.state, a.State, rg.prov.calls(), want)
		}
	}
}

// R4/R5: a request is claimed before the call; the claim counts for the spacing and as an earlier request even when
// its answer row is lost, and a claim with its answer (one request id) is one request.
func TestGarminBackfillClaimBeforeTheCall(t *testing.T) {
	rg := newBFRig(t)
	rg.prov.hang = make(chan struct{}) // the fake records the request before it hangs
	defer close(rg.prov.hang)
	claimsAtCall := make(chan int, 1)
	rg.prov.onRequest = func() {
		rg.st.mu.Lock()
		defer rg.st.mu.Unlock()
		claimsAtCall <- rg.st.claims
	}
	if a := rg.ask("sleep", "2026-12-01", "2026-12-02", no(), false); a.State != model.BackfillUnknownOutcome {
		t.Fatalf("%s", a.State)
	}
	if n := <-claimsAtCall; n != 1 {
		t.Fatalf("claims when the provider got the request: %d", n)
	}
	if got := rg.st.earlier[0]; got.State != model.BackfillRequested || got.Type != "sleep" || got.From != "2026-12-01" || got.To != "2026-12-02" {
		t.Fatalf("claim row %+v", got)
	}
	// The answer row lost: the claim alone inside the spacing is too_soon, after it already_requested.
	if a := rg.ask("sleep", "2026-12-02", "2026-12-03", no(), false); a.State != model.BackfillTooSoon || rg.prov.calls() != 1 {
		t.Fatalf("claim inside the spacing: %s", a.State)
	}
	rg.st.earlier[0].Age = 2 * time.Minute
	if a := rg.ask("sleep", "2026-12-02", "2026-12-03", no(), false); a.State != model.BackfillAlreadyRequested || *a.EarlierRequests != 1 {
		t.Fatalf("claim after the spacing: %s", a.State)
	}
	// Claim and answer of one request: counted once, and the answer's state decides.
	rg.st.earlier = []store.BackfillRequest{
		{Type: "sleep", From: "2026-12-01", To: "2026-12-02", State: model.BackfillAccepted, RequestID: "r1", Age: time.Hour},
		{Type: "sleep", From: "2026-12-01", To: "2026-12-02", State: model.BackfillRequested, RequestID: "r1", Age: time.Hour},
	}
	if a := rg.ask("sleep", "2026-12-02", "2026-12-03", nil, false); a.State != model.BackfillAlreadyRequested || *a.EarlierRequests != 1 {
		t.Fatalf("claim and answer: %s, %d", a.State, *a.EarlierRequests)
	}
	rg.st.earlier[0].State = model.BackfillProviderRefused
	if a := rg.ask("sleep", "2026-12-02", "2026-12-03", nil, false); a.State != model.BackfillReady || *a.EarlierRequests != 0 {
		t.Fatalf("claim of a refused request: %s", a.State)
	}
}

// Δ2: an accepted earlier request of the type that overlaps refuses without repeat and goes through with it; one of
// another type, one that does not overlap and one that was refused do not count. The spacing: inside it too_soon with
// the seconds left.
func TestGarminBackfillRepeatAndSpacing(t *testing.T) {
	rg := newBFRig(t)
	rg.st.earlier = []store.BackfillRequest{{Type: "sleep", From: "2026-12-01", To: "2026-12-07", State: model.BackfillAccepted, Age: time.Hour}}
	if a := rg.ask("sleep", "2026-12-07", "2026-12-08", no(), false); a.State != model.BackfillAlreadyRequested || *a.EarlierRequests != 1 || rg.prov.calls() != 0 {
		t.Fatalf("without repeat: %s", a.State)
	}
	if a := rg.ask("sleep", "2026-12-07", "2026-12-08", no(), true); a.State != model.BackfillAccepted || rg.prov.calls() != 1 {
		t.Fatalf("with repeat: %s", a.State)
	}
	for _, other := range []store.BackfillRequest{
		{Type: "hrv", From: "2026-12-01", To: "2026-12-07", State: model.BackfillAccepted, Age: time.Hour},
		{Type: "sleep", From: "2026-11-01", To: "2026-11-07", State: model.BackfillAccepted, Age: time.Hour},
		{Type: "sleep", From: "2026-12-01", To: "2026-12-07", State: model.BackfillProviderRateLimit, Age: time.Hour},
	} {
		rg.st.earlier = []store.BackfillRequest{other}
		if a := rg.ask("sleep", "2026-12-07", "2026-12-08", nil, false); a.State != model.BackfillReady || *a.EarlierRequests != 0 {
			t.Fatalf("%+v counted: %s", other, a.State)
		}
	}
	rg.st.earlier = []store.BackfillRequest{{Type: "sleep", From: "2026-11-01", To: "2026-11-02", State: model.BackfillAccepted, Age: 15 * time.Second}}
	if a := rg.ask("hrv", "2026-12-01", "2026-12-02", no(), false); a.State != model.BackfillTooSoon || a.RetryAfterSeconds == nil || *a.RetryAfterSeconds != 18 {
		t.Fatalf("spacing: %+v", a)
	}
}

// Consent withdrawn between the read and the call: the re-check right before the call refuses; no call.
func TestGarminBackfillConsentRecheckedBeforeTheCall(t *testing.T) {
	rg := newBFRig(t)
	rg.st.current = false
	a := rg.ask("sleep", "2026-12-01", "2026-12-02", no(), false)
	if a.State != model.BackfillNoConsent || a.Checks.Consent == nil || *a.Checks.Consent || rg.st.rechecks != 1 || rg.prov.calls() != 0 {
		t.Fatalf("%s, rechecks %d, calls %d", a.State, rg.st.rechecks, rg.prov.calls())
	}
}

// The provider's answer by status class only; a hang after the send is unknown_outcome. Never a refresh or a status
// change (the fake store has no writes).
func TestGarminBackfillProviderAnswers(t *testing.T) {
	for _, tc := range []struct {
		status     int
		retryAfter string
		want       string
		retry      *int
	}{
		{202, "", model.BackfillAccepted, nil},
		{429, "30", model.BackfillProviderRateLimit, ptrInt(30)},
		{429, "", model.BackfillProviderRateLimit, nil},
		{409, "", model.BackfillProviderDuplicate, nil},
		{401, "", model.BackfillProviderTokenFail, nil},
		{403, "", model.BackfillProviderForbidden, nil},
		{400, "", model.BackfillProviderRefused, nil},
		{500, "", model.BackfillProviderUnavailable, nil},
		{503, "120", model.BackfillProviderUnavailable, nil},
	} {
		rg := newBFRig(t)
		rg.prov.status, rg.prov.retryAfter = tc.status, tc.retryAfter
		a := rg.ask("sleep", "2026-12-01", "2026-12-02", no(), false)
		if a.State != tc.want || rg.prov.calls() != 1 || (a.RetryAfterSeconds == nil) != (tc.retry == nil) ||
			(tc.retry != nil && *a.RetryAfterSeconds != *tc.retry) {
			t.Errorf("%d: %s retry %v, want %s", tc.status, a.State, a.RetryAfterSeconds, tc.want)
		}
	}
	rg := newBFRig(t)
	rg.prov.hang = make(chan struct{})
	defer close(rg.prov.hang)
	if a := rg.ask("sleep", "2026-12-01", "2026-12-02", no(), false); a.State != model.BackfillUnknownOutcome || rg.prov.calls() != 1 {
		t.Fatalf("hang: %s", a.State)
	}
}

func ptrInt(n int) *int { return &n }

// The handler's answer and log line: the state, the type, the short id; never the token, the template, the provider's
// host, path or body, or the whole account id.
func TestGarminBackfillAnswerAndLogHoldNothingOfTheProvider(t *testing.T) {
	rg := newBFRig(t)
	rg.prov.status = http.StatusTooManyRequests
	rg.prov.retryAfter = "30"
	h := &handler{conn: rg.c, log: rg.c.log}
	for _, body := range []string{
		`{"type":"sleep","from":"2026-12-01","to":"2026-12-02"}`,
		`{"type":"sleep","from":"2026-12-01","to":"2026-12-02","dry_run":false}`,
		`{"type":"hrv","from":"2026-12-01","to":"2026-12-02","dry_run":false}`,
	} {
		w := httptest.NewRecorder()
		admin{h: h}.backfillFor(w, httptest.NewRequest(http.MethodPost, "/v1/admin/users/x/garmin/backfill", strings.NewReader(body)), rg.st.owner)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var a model.GarminBackfillAnswer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.State == "" {
			t.Fatal(err)
		}
		rg.st.earlier = nil // nothing of the spacing or the repeat guard here
	}
	host := strings.TrimPrefix(rg.srv.URL, "http://")
	out := rg.logs.String()
	if !strings.Contains(out, `"msg":"garmin backfill"`) || !strings.Contains(out, `"state":"provider_rate_limited"`) ||
		!strings.Contains(out, `"status_class":"4xx"`) || !strings.Contains(out, rg.st.owner.String()[:8]) {
		t.Fatalf("log line missing: %s", out)
	}
	for _, secret := range []string{bfToken, host, rg.srv.URL, "redeliver", "{start}", "provider body text", rg.st.owner.String(), "Bearer"} {
		if strings.Contains(out, secret) {
			t.Fatalf("the log holds %q", secret)
		}
	}
	w := httptest.NewRecorder()
	admin{h: h}.backfillFor(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"type":"sleep","from":"2026-12-01","to":"2026-12-02","dry_run":false}`)), rg.st.owner)
	for _, secret := range []string{bfToken, host, "redeliver", "provider body text", rg.st.owner.String()} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("the answer holds %q", secret)
		}
	}
	// A malformed day is the body's fault: 422, nothing evaluated.
	w = httptest.NewRecorder()
	admin{h: h}.backfillFor(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"type":"sleep","from":"2026-12-1","to":"2026-12-02"}`)), rg.st.owner)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("malformed day: %d", w.Code)
	}
}
