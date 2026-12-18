package notify

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/metrics"
)

// probeHost is one environment of a fake APNs: it answers every request with status and the
// reason, and records the request's path, push type and body.
type probeHost struct {
	*httptest.Server
	mu    sync.Mutex
	paths []string
	types []string
	body  []string
}

func newProbeHost(t *testing.T, status int, reason string) *probeHost {
	t.Helper()
	h := &probeHost{}
	h.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.paths = append(h.paths, r.URL.Path)
		h.types = append(h.types, r.Header.Get("apns-push-type")+"/"+r.Header.Get("apns-expiration"))
		h.body = append(h.body, string(b))
		h.mu.Unlock()
		w.WriteHeader(status)
		if reason != "" {
			_, _ = fmt.Fprintf(w, `{"reason":%q}`, reason)
		}
	}))
	h.EnableHTTP2 = true
	h.StartTLS()
	t.Cleanup(h.Close)
	return h
}

func (h *probeHost) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.paths...)
}

// probeService is a Service on the real APNs client against the two fake environments. Its store is
// nil: the probe reading or writing anything panics, which fails the test.
func probeService(t *testing.T, sandbox, production *probeHost, now *time.Time) (*Service, *bytes.Buffer) {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(sandbox.Certificate())
	roots.AddCert(production.Certificate())
	httpClient := sandbox.Client()
	httpClient.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	client, err := apns.New(apns.Config{KeyID: "ABCDE12345", TeamID: "TEAMID1234", Topic: "dev.timkrebs.ryft",
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		URLs:       map[string]string{apns.Sandbox: sandbox.URL, apns.Production: production.URL}}, httpClient)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	return &Service{apns: client, Log: logx.NewWriter(&lockedWriter{w: &buf}, "notify", slog.LevelDebug),
		Now: func() time.Time { return *now }}, &buf
}

// lockedWriter serialises the two environments' lines.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func probeLines(t *testing.T, out string) map[string][]map[string]any {
	t.Helper()
	lines, problems := logcheck.Check(out, notifyStandardKeys, notifyLogKeys, logcheck.Forbidden{})
	for _, p := range problems {
		t.Error(p)
	}
	for msg, recs := range lines {
		for _, r := range recs {
			for _, k := range []string{"user_id", "request_id", "device_id", "day", "err"} {
				if r[k] != nil {
					t.Errorf("%q carries %q: %v", msg, k, r)
				}
			}
		}
	}
	return lines
}

// By environment: a refused key logs "apns auth" at error level with result=refused and one
// "apns refused" line the log metric counts; a key that passed or an answer that says nothing adds none.
func TestProbeLogsWhatEachEnvironmentAnswers(t *testing.T) {
	type answer struct {
		status int
		reason string
	}
	for _, c := range []struct {
		name                 string
		sandbox, production  answer
		wantSandbox, wantPrd string
		wantRefused          []string
		level                map[string]string
	}{
		{"both pass", answer{400, "BadDeviceToken"}, answer{400, "BadDeviceToken"}, "ok", "ok", nil,
			map[string]string{"sandbox": "INFO", "production": "INFO"}},
		{"sandbox refused, production passes", answer{403, "InvalidProviderToken"}, answer{400, "BadDeviceToken"}, "refused", "ok",
			[]string{"sandbox:403:InvalidProviderToken"}, map[string]string{"sandbox": "ERROR", "production": "INFO"}},
		{"both refused", answer{403, "InvalidProviderToken"}, answer{403, "ExpiredProviderToken"}, "refused", "refused",
			[]string{"sandbox:403:InvalidProviderToken", "production:403:ExpiredProviderToken"},
			map[string]string{"sandbox": "ERROR", "production": "ERROR"}},
		{"topic disallowed is a refusal", answer{400, "BadDeviceToken"}, answer{400, "TopicDisallowed"}, "ok", "refused",
			[]string{"production:400:TopicDisallowed"}, map[string]string{"sandbox": "INFO", "production": "ERROR"}},
		{"APNs down and busy say nothing", answer{503, "ServiceUnavailable"}, answer{429, "TooManyRequests"}, "unknown", "unknown", nil,
			map[string]string{"sandbox": "WARN", "production": "WARN"}},
		{"a 200 says nothing", answer{200, ""}, answer{500, ""}, "unknown", "unknown", nil,
			map[string]string{"sandbox": "WARN", "production": "WARN"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sandbox, production := newProbeHost(t, c.sandbox.status, c.sandbox.reason), newProbeHost(t, c.production.status, c.production.reason)
			now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
			s, buf := probeService(t, sandbox, production, &now)
			bg := func(status string) float64 {
				return testutil.ToFloat64(metrics.APNsResponses.WithLabelValues(apns.PushBackground, status))
			}
			before := map[int]float64{}
			for _, st := range []int{200, 400, 403, 429, 500, 503} {
				before[st] = bg(fmt.Sprint(st))
			}
			notifications, responses := testutil.CollectAndCount(metrics.PushNotifications), testutil.CollectAndCount(metrics.APNsResponses)

			s.probeAPNs(t.Context())

			zero := strings.Repeat("0", 64)
			for env, h := range map[string]*probeHost{apns.Sandbox: sandbox, apns.Production: production} {
				// the client renews an expired provider token once, and sends the request again
				want := 1
				if (env == apns.Sandbox && c.sandbox.reason == "ExpiredProviderToken") || (env == apns.Production && c.production.reason == "ExpiredProviderToken") {
					want = 2
				}
				got := h.requests()
				if len(got) != want {
					t.Errorf("%s host got %d requests, want %d", env, len(got), want)
				}
				for _, p := range got {
					if p != "/3/device/"+zero {
						t.Errorf("%s host got %q, want only the 64-zero token", env, p)
					}
				}
				if h.types[0] != "background/0" || h.body[0] != `{"aps":{"content-available":1}}` {
					t.Errorf("%s probe: type/expiration %q, body %q", env, h.types[0], h.body[0])
				}
			}
			if len(zero) != 64 || ProbeToken != zero {
				t.Errorf("ProbeToken = %q", ProbeToken)
			}

			lines := probeLines(t, buf.String())
			got := map[string]map[string]any{}
			for _, r := range lines["apns auth"] {
				got[r["env"].(string)] = r
			}
			if len(lines["apns auth"]) != 2 || len(got) != 2 {
				t.Fatalf("want exactly one apns auth line per environment: %v", lines["apns auth"])
			}
			for env, want := range map[string]struct {
				a      answer
				result string
			}{apns.Sandbox: {c.sandbox, c.wantSandbox}, apns.Production: {c.production, c.wantPrd}} {
				r := got[env]
				if r["status"] != float64(want.a.status) || r["result"] != want.result || r["level"] != c.level[env] {
					t.Errorf("%s: %v, want status %d result %s level %s", env, r, want.a.status, want.result, c.level[env])
				}
				// the line holds the reason when APNs gave one (the client reports an unknown or empty body as "unrecognised")
				var wantReason any = want.a.reason
				switch {
				case want.a.status == 200:
					wantReason = nil // an accepted push has none
				case want.a.reason == "":
					wantReason = "unrecognised"
				}
				if r["reason"] != wantReason {
					t.Errorf("%s reason %v, want %v", env, r["reason"], wantReason)
				}
			}

			var refused []string
			for _, r := range lines["apns refused"] {
				if r["category"] != ProbeCategory || r["level"] != "WARN" || r["device_id"] != nil {
					t.Errorf("a probe refusal is a WARN with category %s and no device: %v", ProbeCategory, r)
				}
				refused = append(refused, fmt.Sprintf("%s:%v:%v", r["env"], r["status"], r["reason"]))
			}
			if !sameSet(refused, c.wantRefused) {
				t.Errorf("apns refused lines %v, want %v", refused, c.wantRefused)
			}
			for msg := range lines {
				if msg != "apns auth" && msg != "apns refused" {
					t.Errorf("the probe logged %q", msg)
				}
			}

			// the per-device counters stay with real requests
			if testutil.CollectAndCount(metrics.PushNotifications) != notifications || testutil.CollectAndCount(metrics.APNsResponses) != responses {
				t.Error("the probe added a metric series")
			}
			for _, st := range []int{200, 400, 403, 429, 500, 503} {
				if bg(fmt.Sprint(st)) != before[st] {
					t.Errorf("the probe counted a %d in ryft_apns_responses_total", st)
				}
			}
		})
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// No answer is status 0 and no reason, at warn level, and the transport's error text stays out of the line.
func TestProbeWithoutAnAnswerIsUnknown(t *testing.T) {
	sandbox, production := newProbeHost(t, 400, "BadDeviceToken"), newProbeHost(t, 400, "BadDeviceToken")
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	s, buf := probeService(t, sandbox, production, &now)
	sandbox.Close() // the sandbox host is gone: the connection is refused

	s.probeAPNs(t.Context())

	lines := probeLines(t, buf.String())
	for _, r := range lines["apns auth"] {
		switch r["env"] {
		case apns.Sandbox:
			if r["status"] != 0.0 || r["reason"] != nil || r["result"] != "unknown" || r["level"] != "WARN" {
				t.Errorf("sandbox without an answer: %v", r)
			}
		case apns.Production:
			if r["result"] != "ok" {
				t.Errorf("production: %v", r)
			}
		}
	}
	if len(lines["apns auth"]) != 2 || len(lines["apns refused"]) != 0 {
		t.Errorf("lines: %v", lines)
	}
}

// At most once an hour per instance: the start-up probe counts, a tick within the hour sends nothing, one
// after it sends to both environments again. No key, no probe.
func TestProbeRunsAtStartAndAtMostHourly(t *testing.T) {
	sandbox, production := newProbeHost(t, 400, "BadDeviceToken"), newProbeHost(t, 400, "BadDeviceToken")
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	s, buf := probeService(t, sandbox, production, &now)
	total := func() int { return len(sandbox.requests()) + len(production.requests()) }

	s.StartAPNsAuthProbe() // in the background
	// the tick waits for the start-up probe
	if err := s.CheckAPNsAuth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if total() != 2 {
		t.Fatalf("the start-up probe sent %d requests, want one per environment", total())
	}

	now = now.Add(59*time.Minute + 59*time.Second)
	if err := s.CheckAPNsAuth(t.Context()); err != nil || total() != 2 {
		t.Fatalf("a tick within the hour: err %v, %d requests", err, total())
	}
	s.StartAPNsAuthProbe()
	if err := s.CheckAPNsAuth(t.Context()); err != nil || total() != 2 {
		t.Fatalf("a second start within the hour: err %v, %d requests", err, total())
	}

	now = now.Add(time.Second) // an hour after the start-up probe
	if err := s.CheckAPNsAuth(t.Context()); err != nil || total() != 4 {
		t.Fatalf("a tick an hour on: err %v, %d requests, want 4", err, total())
	}
	if err := s.CheckAPNsAuth(t.Context()); err != nil || total() != 4 {
		t.Fatalf("the probe an hour on counts as started: err %v, %d requests", err, total())
	}
	if n := len(probeLines(t, buf.String())["apns auth"]); n != 4 {
		t.Errorf("%d apns auth lines, want 2 per probe", n)
	}
}

// A tick whose budget ran out, and a service without a key, send nothing and leave the gate open.
func TestProbeSkipsWithoutAKeyOrBudget(t *testing.T) {
	sandbox, production := newProbeHost(t, 400, "BadDeviceToken"), newProbeHost(t, 400, "BadDeviceToken")
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	s, _ := probeService(t, sandbox, production, &now)

	ended, end := context.WithCancel(t.Context())
	end()
	if err := s.CheckAPNsAuth(ended); err != nil || len(sandbox.requests())+len(production.requests()) != 0 {
		t.Fatalf("an ended tick: err %v", err)
	}
	if err := s.CheckAPNsAuth(t.Context()); err != nil || len(sandbox.requests()) != 1 {
		t.Fatalf("the next tick probes: err %v, sandbox got %v", err, sandbox.requests())
	}

	none := &Service{Log: s.Log, Now: s.Now}
	none.StartAPNsAuthProbe()
	if err := none.CheckAPNsAuth(t.Context()); err != nil || !none.probe.last.IsZero() {
		t.Fatalf("no APNs key: err %v, gate %v", err, none.probe.last)
	}
}

// A probe that learned nothing (every environment unknown) does not use up the hour: the next tick probes
// again. One environment's conclusive answer, ok or refused, keeps the hour.
func TestProbeReopensTheHourAfterNoAnswer(t *testing.T) {
	type answer struct {
		status int
		reason string
	}
	down := answer{503, "ServiceUnavailable"}
	for _, c := range []struct {
		name                string
		sandbox, production answer
		start               bool // the first probe is the start-up one
		wantAgain           bool
	}{
		{"both unknown", down, down, false, true},
		{"both unknown at start", down, down, true, true},
		{"one ok, one unknown", answer{400, "BadDeviceToken"}, down, false, false},
		{"one unknown, one refused", down, answer{403, "InvalidProviderToken"}, false, false},
		{"both ok", answer{400, "BadDeviceToken"}, answer{400, "BadDeviceToken"}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			sandbox, production := newProbeHost(t, c.sandbox.status, c.sandbox.reason), newProbeHost(t, c.production.status, c.production.reason)
			now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
			s, _ := probeService(t, sandbox, production, &now)
			total := func() int { return len(sandbox.requests()) + len(production.requests()) }

			if c.start {
				s.StartAPNsAuthProbe()
			}
			if err := s.CheckAPNsAuth(t.Context()); err != nil { // after a start probe it waits for it, then the gate decides
				t.Fatal(err)
			}
			first := total()
			if !c.start && first != 2 {
				t.Fatalf("the first tick sent %d requests, want 2", first)
			}
			now = now.Add(time.Minute)
			if err := s.CheckAPNsAuth(t.Context()); err != nil {
				t.Fatal(err)
			}
			if again := total() > first; again != c.wantAgain {
				t.Errorf("a tick a minute later probed again = %v, want %v (%d then %d requests)", again, c.wantAgain, first, total())
			}
		})
	}
}
