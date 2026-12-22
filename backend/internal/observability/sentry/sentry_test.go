package sentryx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/getsentry/sentry-go"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/goleak"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/pubsub"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
)

func testDSN() string {
	return "https://" + strings.Repeat("a", 32) + "@o1.ingest.de.sentry.io/1"
}

func TestSettings(t *testing.T) {
	for _, tt := range []struct {
		name, dsn, env, release, rate, wantEnv, wantRelease string
		wantRate                                            float64
		wantErr                                             string
	}{
		{name: "disabled", wantEnv: "local", wantRate: 1},
		{name: "local", dsn: testDSN(), wantEnv: "local", wantRate: 1},
		{name: "production", dsn: testDSN(), env: "production", wantEnv: "production", wantRate: 0.1},
		{name: "overrides", dsn: testDSN(), env: "production", release: "override", rate: "0", wantEnv: "production", wantRelease: "override"},
		{name: "bad DSN", dsn: "unusable", wantErr: "SENTRY_DSN"},
		{name: "non EU DSN", dsn: strings.Replace(testDSN(), ".de.", ".", 1), wantErr: "SENTRY_DSN"},
		{name: "bad rate", dsn: testDSN(), rate: "1.01", wantErr: "SENTRY_TRACES_SAMPLE_RATE"},
		{name: "negative", dsn: testDSN(), rate: "-0.1", wantErr: "SENTRY_TRACES_SAMPLE_RATE"},
		{name: "infinity", dsn: testDSN(), rate: "Inf", wantErr: "SENTRY_TRACES_SAMPLE_RATE"},
		{name: "NaN", dsn: testDSN(), rate: "NaN", wantErr: "SENTRY_TRACES_SAMPLE_RATE"},
		{name: "disabled with bad rate", rate: "oops", wantErr: "SENTRY_TRACES_SAMPLE_RATE"},
		{name: "free-text release", dsn: testDSN(), release: "release with a@b.example", wantErr: "SENTRY_RELEASE"},
		{name: "sha release", dsn: testDSN(), release: strings.Repeat("ab", 20), wantEnv: "local", wantRelease: strings.Repeat("ab", 20), wantRate: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SENTRY_DSN", tt.dsn)
			t.Setenv("SENTRY_ENVIRONMENT", tt.env)
			t.Setenv("SENTRY_RELEASE", tt.release)
			t.Setenv("SENTRY_TRACES_SAMPLE_RATE", tt.rate)
			got, err := loadSettings()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("want %s error, got %v", tt.wantErr, err)
				}
				if _, _, err := Init(t.Context(), "api", slog.New(slog.DiscardHandler)); err == nil {
					t.Fatal("Init accepted invalid settings")
				}
				return
			}
			if err != nil || got.dsn != tt.dsn || got.environment != tt.wantEnv ||
				got.release != tt.wantRelease || got.rate != tt.wantRate {
				t.Fatalf("unexpected settings: %+v, %v", got, err)
			}
		})
	}
	t.Setenv("SENTRY_DSN", "")
	t.Setenv("SENTRY_ENVIRONMENT", "")
	t.Setenv("SENTRY_RELEASE", "")
	t.Setenv("SENTRY_TRACES_SAMPLE_RATE", "")
	old := buildRelease
	buildRelease = "stamped"
	t.Cleanup(func() { buildRelease = old })
	got, err := loadSettings()
	if err != nil || got.release != "stamped" {
		t.Fatalf("build release: %q, %v", got.release, err)
	}
	t.Setenv("SENTRY_RELEASE", "override")
	got, err = loadSettings()
	if err != nil || got.release != "override" {
		t.Fatalf("release override: %q, %v", got.release, err)
	}
}

func TestNoDataCollection(t *testing.T) {
	opts := clientOptions("api", settings{dsn: testDSN(), environment: "local", rate: 1})
	dc := opts.DataCollection
	if dc == nil || dc.UserInfo.Or(true) || dc.CollectCookies() || dc.CollectQueryParams() {
		t.Fatalf("collection not off: %+v", dc)
	}
	for _, bt := range []sentry.BodyType{sentry.BodyIncomingRequest, sentry.BodyOutgoingRequest, sentry.BodyIncomingResponse} {
		if dc.CollectHTTPBody(bt) {
			t.Errorf("collects %s bodies", bt)
		}
	}
	h := map[string]string{"Authorization": "Bearer synthetic-auth-value", "Content-Type": "application/json"}
	if got := dc.FilterRequestHeaders(h); len(got) != 0 {
		t.Errorf("request headers kept: %v", got)
	}
	if opts.BeforeSendLog(&sentry.Log{}) != nil || opts.BeforeSendMetric(&sentry.Metric{}) != nil {
		t.Error("logs or metrics would be sent")
	}
}

func TestDisabled(t *testing.T) {
	t.Setenv("SENTRY_DSN", "")
	t.Setenv("SENTRY_TEST_EVENT", "on")
	t.Setenv("SENTRY_ENVIRONMENT", "")
	t.Setenv("SENTRY_TRACES_SAMPLE_RATE", "")
	// No client exists to send anything: Init returns no monitor, the middleware is the
	// handler itself, a 500 and a panic behave as before, and no goroutine is left.
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	monitor, shutdown, err := Init(t.Context(), "api", slog.New(slog.DiscardHandler))
	if err != nil || monitor != nil {
		t.Fatalf("Init with an empty DSN: monitor %v, err %v", monitor, err)
	}
	defer shutdown()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /broken", func(w http.ResponseWriter, r *http.Request) {
		httpx.Fail(w, r, errors.New("synthetic failure"))
	})
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic("synthetic panic") })
	if got := monitor.Middleware(mux); got != mux {
		t.Fatal("disabled middleware changed the handler")
	}
	for _, path := range []string{"/broken", "/panic"} {
		w := httptest.NewRecorder()
		testChain(monitor, httpx.WithRoutes(mux)).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), `"error":"internal error"`) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestStartupTestEvent(t *testing.T) {
	const privateLabel = "12345678-1234-4321-8765-123456789abc"
	const release = "abcd1234abcd1234abcd1234abcd1234abcd1234"
	for _, tt := range []struct {
		name, value string
		status      int
		wantEvent   bool
		wantWarn    string
	}{
		{name: "absent"},
		{name: "empty"},
		{name: "off", value: "off", wantWarn: "invalid SENTRY_TEST_EVENT"},
		{name: "uppercase", value: "ON", wantWarn: "invalid SENTRY_TEST_EVENT"},
		{name: "padded", value: " on ", wantWarn: "invalid SENTRY_TEST_EVENT"},
		{name: "uuid", value: privateLabel, wantWarn: "invalid SENTRY_TEST_EVENT"},
		{name: "accepted", value: "on", status: http.StatusOK, wantEvent: true},
		{name: "rejected", value: "on", status: http.StatusForbidden, wantEvent: true, wantWarn: "sentry test event delivery failed"},
		{name: "redirect", value: "on", status: http.StatusTemporaryRedirect, wantEvent: true, wantWarn: "sentry test event delivery failed"},
		{name: "offline", value: "on", wantEvent: true, wantWarn: "sentry test event delivery failed"},
		{name: "cleared after enabling"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SENTRY_TEST_EVENT", tt.value)
			if tt.name == "absent" {
				if err := os.Unsetenv("SENTRY_TEST_EVENT"); err != nil {
					t.Fatal(err)
				}
			}
			opts := clientOptions("scoring", settings{dsn: testDSN(), environment: "local", release: release, rate: 1})
			scrub := opts.BeforeSend
			opts.BeforeSend = func(e *sentry.Event, h *sentry.EventHint) *sentry.Event {
				e.User = sentry.User{ID: "private account data"}
				e.Request = &sentry.Request{URL: "https://example.invalid/private"}
				e.Tags["test_label"] = privateLabel
				return scrub(e, h)
			}
			var attempts atomic.Int32
			opts.HTTPTransport = fixtureRoundTripper(func(r *http.Request) (*http.Response, error) {
				attempts.Add(1)
				if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > FlushTimeout {
					t.Error("startup delivery exceeds the flush deadline")
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("reading startup envelope: %v", err)
				}
				lines := bytes.SplitN(raw, []byte("\n"), 3)
				var event sentry.Event
				if len(lines) != 3 || json.Unmarshal(lines[2], &event) != nil {
					t.Error("startup envelope has no event")
				} else if event.Message != testEventMessage || event.Level != sentry.LevelInfo ||
					event.Release != release || len(event.Tags) != 1 || event.Tags["service"] != "scoring" {
					t.Error("unexpected startup event payload")
				}
				for _, value := range []string{strconv.Quote(tt.value), privateLabel, "test_label", "private account data", "example.invalid"} {
					if bytes.Contains(raw, []byte(value)) {
						t.Error("startup envelope contains raw input or private data")
					}
				}
				if tt.status == 0 {
					return nil, errors.New("private transport detail")
				}
				header := http.Header{}
				if tt.status == http.StatusTemporaryRedirect {
					header.Set("Location", "https://example.invalid")
				}
				return &http.Response{StatusCode: tt.status, Header: header, Body: http.NoBody}, nil
			})
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			client, err := initClient(t.Context(), log, opts, startupTestEnabled(t.Context(), log))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			wantEvents := 0
			if tt.wantEvent {
				wantEvents = 1
			}
			if attempts.Load() != int32(wantEvents) {
				t.Fatalf("got %d attempts, want %d", attempts.Load(), wantEvents)
			}
			if tt.wantWarn == "" {
				if logs.Len() != 0 {
					t.Errorf("unexpected startup log: %s", &logs)
				}
			} else if strings.Count(logs.String(), "\n") != 1 ||
				!strings.Contains(logs.String(), `"level":"WARN"`) || !strings.Contains(logs.String(), tt.wantWarn) {
				t.Errorf("missing warning %q: %s", tt.wantWarn, &logs)
			}
			if strings.Contains(logs.String(), "private transport detail") ||
				(tt.value != "" && strings.Contains(logs.String(), tt.value)) {
				t.Error("startup warning logged raw input or a transport error")
			}
		})
	}
}

func TestHTTPFailures(t *testing.T) {
	const route = "GET /v1/days/{day}"
	for _, tt := range []struct {
		name   string
		run    http.HandlerFunc
		status int
		events int
	}{
		{"panic", func(_ http.ResponseWriter, _ *http.Request) { panic("panic with 'sensitive fixture'") }, http.StatusInternalServerError, 1},
		{"failure", func(w http.ResponseWriter, r *http.Request) {
			httpx.Fail(w, r, errors.New("error with 'sensitive fixture'"))
		}, http.StatusInternalServerError, 1},
		{"timeout", func(w http.ResponseWriter, r *http.Request) { httpx.Fail(w, r, context.DeadlineExceeded) }, http.StatusServiceUnavailable, 1},
		{"client error", func(w http.ResponseWriter, _ *http.Request) {
			httpx.WriteError(w, http.StatusBadRequest, "bad request")
		}, http.StatusBadRequest, 0},
		{"refused text", func(w http.ResponseWriter, r *http.Request) { httpx.Fail(w, r, refusedFixture{}) }, http.StatusUnprocessableEntity, 0},
		// The start gate's "starting" and a push before the keys are retried by design.
		{"expected 503", func(w http.ResponseWriter, r *http.Request) {
			httpx.MarkExpectedUnavailable(r)
			w.Header().Set("Retry-After", "5")
			httpx.WriteError(w, http.StatusServiceUnavailable, "starting")
		}, http.StatusServiceUnavailable, 0},
		{"direct 500", func(w http.ResponseWriter, _ *http.Request) {
			httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		}, http.StatusInternalServerError, 1},
		{"client closed", func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithCancel(r.Context())
			cancel()
			httpx.Fail(w, r.WithContext(ctx), context.Canceled)
		}, httpx.StatusClientClosed, 0},
		{"panic after client error", func(w http.ResponseWriter, _ *http.Request) {
			httpx.WriteError(w, http.StatusBadRequest, "bad request")
			panic("after the response")
		}, http.StatusBadRequest, 0},
		{"failure after client error", func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteError(w, http.StatusBadRequest, "bad request")
			httpx.Fail(w, r, errors.New("after the response"))
		}, http.StatusBadRequest, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			monitor, _, transport := testMonitor(t)
			mux := http.NewServeMux()
			mux.HandleFunc(route, tt.run)
			r := httptest.NewRequest(http.MethodGet, "/v1/days/private-day?secret=query-value", nil)
			r.Header.Set("Authorization", "Bearer synthetic-auth-value")
			w := httptest.NewRecorder()
			panics := metrics.Panics.WithLabelValues(route)
			before := testutil.ToFloat64(panics)
			testChain(monitor, httpx.WithRoutes(mux)).ServeHTTP(w, r)
			if w.Code != tt.status || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("response: %d %v %s", w.Code, w.Header(), w.Body)
			}
			if tt.name == "expected 503" {
				wantBody := `{"error":"starting","request_id":"` + w.Header().Get(httpx.RequestIDHeader) + "\"}\n"
				if w.Header().Get("Retry-After") != "5" || w.Body.String() != wantBody {
					t.Errorf("expected 503: %v %q", w.Header(), w.Body)
				}
			}
			var events []*sentry.Event
			for _, event := range transport.events {
				if event.Type != "transaction" {
					events = append(events, event)
				}
			}
			if len(events) != tt.events || (tt.status >= 400 && tt.status < 500 && len(transport.events) != 0) {
				t.Fatalf("got %d errors and %d events in total, want %d errors", len(events), len(transport.events), tt.events)
			}
			if len(events) == 0 {
				return
			}
			event := events[0]
			if tt.name == "timeout" && (len(event.Exception) != 1 || event.Exception[0].Value != context.DeadlineExceeded.Error()) {
				t.Errorf("timeout lost its cause: %+v", event.Exception)
			}
			assertAbsent(t, event, "private-day", "query-value", "synthetic-auth-value", "sensitive fixture", `"request":`)
			if event.Tags["route"] != route || event.ServerName != "api" || (len(event.Exception) == 0 && len(event.Threads) == 0) {
				t.Fatalf("event lacks route, service or stack: %+v", event)
			}
			if tt.name == "panic" {
				if !strings.Contains(w.Body.String(), `"error":"internal error"`) ||
					!strings.Contains(event.Message, "[quoted]") || testutil.ToFloat64(panics)-before != 1 {
					t.Fatalf("panic response or redaction: %s, %+v", w.Body, event.Exception)
				}
			}
		})
	}
}

func TestUnexpectedUnavailableIsCaptured(t *testing.T) {
	monitor, _, transport := testMonitor(t)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /fixture", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		httpx.WriteError(w, http.StatusServiceUnavailable, "temporary storage failure")
	})
	w := httptest.NewRecorder()
	testChain(monitor, httpx.WithRoutes(mux)).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/fixture", nil))
	wantBody := `{"error":"temporary storage failure","request_id":"` + w.Header().Get(httpx.RequestIDHeader) + "\"}\n"
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "30" || w.Body.String() != wantBody {
		t.Errorf("response: %d %v %q", w.Code, w.Header(), w.Body)
	}
	var events []*sentry.Event
	for _, event := range transport.events {
		if event.Type != "transaction" {
			events = append(events, event)
		}
	}
	if len(events) != 1 || len(events[0].Exception) != 1 ||
		events[0].Exception[0].Value != "unexpected 503 Service Unavailable" {
		t.Fatalf("want one error event with the fixed 503 diagnostic, got %v", events)
	}
}

func TestHTTPErrorDelivery(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		handler    http.HandlerFunc
		wantEvents []string
	}{
		{"ok", http.StatusOK, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }, []string{"transaction"}},
		{"bad request", http.StatusBadRequest, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }, nil},
		{"error response", http.StatusInternalServerError, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}, []string{"error", "transaction"}},
		{"panic", http.StatusInternalServerError, func(http.ResponseWriter, *http.Request) { panic("fixture") }, []string{"error", "transaction"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			monitor, _, transport := testMonitor(t)
			w := httptest.NewRecorder()
			var sent []string
			transport.onSend = func(event *sentry.Event) {
				if event.Type == "transaction" {
					sent = append(sent, "transaction")
					return
				}
				sent = append(sent, "error")
				if tt.name == "panic" && w.Body.Len() != 0 {
					t.Error("Recover wrote its response before the panic event was queued")
				}
			}
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpx.MarkVerified(r)
				tt.handler(w, r)
			})
			testChain(monitor, handler).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/fixture", nil))
			if w.Code != tt.status || !slices.Equal(sent, tt.wantEvents) {
				t.Errorf("response %d, events %v, want %d and %v", w.Code, sent, tt.status, tt.wantEvents)
			}
			if len(transport.flushes) != 0 {
				t.Fatalf("the request flushed the shared client: %v", transport.flushes)
			}
		})
	}
}

func TestConcurrentFailuresDoNotWaitForTransport(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	const failures = 8
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	delivered := make(chan struct{}, 1+failures*2+1)
	opts := clientOptions("api", settings{dsn: testDSN(), environment: "local", rate: 1})
	opts.Transport = sentry.NewHTTPTransport()
	opts.HTTPClient = &http.Client{Transport: fixtureRoundTripper(func(*http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		delivered <- struct{}{}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	client, err := sentry.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	defer unblock()
	client.CaptureMessage("fixture already in flight", nil, nil)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the first event did not reach the stalled transport")
	}

	monitor := &Monitor{client: client}
	handler := testChain(monitor, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/panic":
			panic("fixture")
		case "/error":
			httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		default:
			httpx.MarkVerified(r)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	call := func(path string) int {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}

	begin := make(chan struct{})
	statuses := make(chan int, failures)
	var requests sync.WaitGroup
	for i := range failures {
		requests.Add(1)
		go func() {
			defer requests.Done()
			<-begin
			path := "/error"
			if i%2 == 0 {
				path = "/panic"
			}
			statuses <- call(path)
		}()
	}
	defer func() {
		unblock()
		requests.Wait()
	}()
	close(begin)
	healthy := make(chan int, 1)
	requests.Add(1)
	go func() {
		defer requests.Done()
		healthy <- call("/healthy")
	}()
	bound := time.NewTimer(300 * time.Millisecond)
	defer bound.Stop()
	select {
	case status := <-healthy:
		if status != http.StatusNoContent {
			t.Errorf("healthy request returned %d", status)
		}
	case <-bound.C:
		t.Fatal("healthy request waited for a stalled transport")
	}
	for range failures {
		select {
		case status := <-statuses:
			if status != http.StatusInternalServerError {
				t.Errorf("failed request returned %d", status)
			}
		case <-bound.C:
			t.Fatal("failed requests waited for the stalled transport")
		}
	}
	unblock()
	requests.Wait()
	if !client.Flush(FlushTimeout) {
		t.Fatal("queued events did not drain after releasing the transport")
	}
	if len(delivered) != 2+failures {
		t.Errorf("transport delivered %d events, want %d", len(delivered), 2+failures)
	}
}

type fixtureRoundTripper func(*http.Request) (*http.Response, error)

func (f fixtureRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDirectMuxRouteLabels(t *testing.T) {
	const route = "POST /fixture/{id}/webhook"
	for _, enabled := range []bool{false, true} {
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			var monitor *Monitor
			if enabled {
				monitor, _, _ = testMonitor(t)
			}
			mux := http.NewServeMux()
			mux.HandleFunc(route, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			var logs bytes.Buffer
			log := logx.NewWriter(&logs, "api", slog.LevelInfo)
			count := metrics.HTTPRequests.WithLabelValues(route, "204")
			before := testutil.ToFloat64(count)
			r := httptest.NewRequest(http.MethodPost, "/fixture/example/webhook", nil)
			w := httptest.NewRecorder()
			httpx.Instrument(log, nil, httpx.Recover(monitor.Middleware(mux))).ServeHTTP(w, r)
			var entry struct {
				Route string `json:"route"`
			}
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Route != route {
				t.Errorf("access-log route = %q, want %q", entry.Route, route)
			}
			if got := testutil.ToFloat64(count) - before; got != 1 {
				t.Errorf("requests with metric route %q increased by %v, want 1", route, got)
			}
		})
	}
}

// An outage turns every uptime check into a 503 (or a 500 from a broken check): none is an event.
func TestFailingProbesSendNothing(t *testing.T) {
	for _, path := range []string{httpx.PathLive, httpx.PathReady, httpx.PathHealthz, httpx.PathReadyz} {
		for _, status := range []int{http.StatusServiceUnavailable, http.StatusInternalServerError} {
			monitor, _, transport := testMonitor(t)
			mux := http.NewServeMux()
			mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) { httpx.WriteError(w, status, "down") })
			w := httptest.NewRecorder()
			testChain(monitor, httpx.WithRoutes(mux)).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != status || len(transport.events) != 0 {
				t.Errorf("%s %d: answered %d, sent %d events", path, status, w.Code, len(transport.events))
			}
		}
	}
}

func TestPanickingProbeSendsNothing(t *testing.T) {
	monitor, _, transport := testMonitor(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+httpx.PathReady, func(http.ResponseWriter, *http.Request) { panic("fixture") })
	w := httptest.NewRecorder()
	testChain(monitor, mux).ServeHTTP(w, httptest.NewRequest(http.MethodGet, httpx.PathReady, nil))
	if w.Code != http.StatusInternalServerError || len(transport.events) != 0 || len(transport.flushes) != 0 {
		t.Errorf("probe answered %d, sent %d events, flushed %d times", w.Code, len(transport.events), len(transport.flushes))
	}
}

type refusedFixture struct{}

func (refusedFixture) Error() string    { return "refused fixture" }
func (refusedFixture) SQLState() string { return "22021" }

func TestHTTPTransactionsRequireVerification(t *testing.T) {
	const token = "fixture-authorized"
	for _, tt := range []struct {
		name, path, token string
		status, want      int
	}{
		{"no auth", "/public", "", http.StatusNoContent, 0},
		{"rejected token", "/private", "invalid", http.StatusUnauthorized, 0},
		{"rejected callback", "/v1/connect/fixture/callback", "", http.StatusFound, 0},
		{"expected 503 after auth", "/private/unavailable", token, http.StatusServiceUnavailable, 0},
		{"verified", "/private", token, http.StatusNoContent, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			monitor, _, transport := testMonitor(t)
			mux := http.NewServeMux()
			healthy := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			opts := auth.Options{Verifier: auth.NewAPIKey(token, uuid.Nil), Log: slog.New(slog.DiscardHandler)}
			mux.Handle("GET /public", healthy)
			mux.Handle("GET /private", auth.Middleware(opts, healthy))
			mux.Handle("GET /private/unavailable", auth.Middleware(opts, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpx.MarkExpectedUnavailable(r)
				w.WriteHeader(http.StatusServiceUnavailable)
			})))
			mux.HandleFunc("GET /v1/connect/{provider}/callback", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/connection-failed", http.StatusFound)
			})
			r := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.token != "" {
				r.Header.Set("Authorization", "Bearer "+tt.token)
			}
			w := httptest.NewRecorder()
			testChain(monitor, httpx.WithRoutes(mux)).ServeHTTP(w, r)
			count := 0
			for _, event := range transport.events {
				if event.Type == "transaction" {
					count++
				}
			}
			if w.Code != tt.status || count != tt.want {
				t.Errorf("response %d, transactions %d, want %d and %d", w.Code, count, tt.status, tt.want)
			}
		})
	}
}

func TestHTTPTransactions(t *testing.T) {
	for _, tt := range []struct {
		path, route string
		wantEvent   bool
	}{
		{"/v1/days/fixture-day?x=query-value", "GET /v1/days/{day}", true},
		{"/unmatched-path", "unmatched", true},
		{httpx.PathLive, "", false}, {httpx.PathReady, "", false},
		{httpx.PathHealthz, "", false}, {httpx.PathReadyz, "", false},
	} {
		t.Run(tt.path, func(t *testing.T) {
			monitor, _, transport := testMonitor(t)
			mux := http.NewServeMux()
			mux.HandleFunc("GET /v1/days/{day}", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer synthetic-auth-value" || r.PathValue("day") != "fixture-day" {
					t.Fatal("handler lost its request")
				}
				httpx.MarkVerified(r)
				child := sentry.StartSpan(r.Context(), "db")
				child.SetData("query", "serialized-span-data")
				child.SetTag("private", "serialized-span-tag")
				child.Description = "store 'span-description-value'"
				child.Finish()
				w.WriteHeader(http.StatusNoContent)
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				httpx.MarkVerified(r)
				w.WriteHeader(http.StatusNoContent)
			})
			r := httptest.NewRequest(http.MethodGet, tt.path, nil)
			r.Header.Set("Authorization", "Bearer synthetic-auth-value")
			r.Header.Set(sentry.SentryTraceHeader, strings.Repeat("a", 32)+"-"+strings.Repeat("b", 16)+"-1")
			r.Header.Set(sentry.SentryBaggageHeader, "sentry-release=caller-release")
			testChain(monitor, httpx.WithRoutes(mux)).ServeHTTP(httptest.NewRecorder(), r)
			if !tt.wantEvent {
				if len(transport.events) != 0 {
					t.Fatalf("probe sent %d events", len(transport.events))
				}
				return
			}
			if len(transport.events) != 1 {
				t.Fatalf("got %d events, want one transaction", len(transport.events))
			}
			e := transport.events[0]
			if e.Type != "transaction" || e.Transaction != tt.route || e.Tags["route"] != tt.route ||
				e.TransactionInfo == nil || e.TransactionInfo.Source != sentry.SourceRoute {
				t.Fatalf("unexpected transaction: %+v", e)
			}
			if id, _ := e.Contexts["trace"]["trace_id"].(string); id == "" {
				t.Fatal("local trace ID was lost")
			}
			if tt.route != "unmatched" && (len(e.Spans) != 1 || e.Spans[0].Op != "db" ||
				!strings.Contains(e.Spans[0].Description, "[quoted]")) {
				t.Fatalf("scrubbed child span was lost: %+v", e.Spans)
			}
			assertAbsent(t, e, "fixture-day", "query-value", "unmatched-path", "synthetic-auth-value",
				"serialized-span-data", "serialized-span-tag", "span-description-value", strings.Repeat("a", 32))
		})
	}
}

func TestPushRetries(t *testing.T) {
	for _, tt := range []struct {
		name       string
		err        error
		body       string
		wantStatus int
		wantErrors int
	}{
		{"retry", errors.New("push err 'payload fixture'"), `{"message":{"messageId":"1","data":"e30="}}`, 500, 1},
		{"acked", nil, `{"message":{"messageId":"1","data":"e30="}}`, 204, 0},
		{"dropped", events.Permanent(errors.New("discarded")), `{"message":{"messageId":"1","data":"e30="}}`, 204, 0},
		{"malformed", nil, `{"wrong":true}`, 400, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			monitor, _, transport := testMonitor(t)
			log := slog.New(slog.DiscardHandler)
			push, err := pubsub.NewPush(pubsub.PushOptions{
				Consumer: events.ConsumerScoring, Verifier: auth.InsecurePush(log), DLQ: unusedDLQ{}, Log: log,
			}, func(context.Context, string, []byte) error { return tt.err })
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			push.Register(mux)
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/push/ingested", strings.NewReader(tt.body))
			// scoring's and notify's chain (app.middleware without Edge): no Instrument, so the
			// route reaches Sentry through the sink alone.
			httpx.Recover(monitor.Middleware(httpx.RecordRoutes(mux))).ServeHTTP(w, r)
			n := 0
			for _, e := range transport.events {
				if e.Type != "transaction" {
					n++
					if e.Tags["route"] != "POST /push/ingested" {
						t.Errorf("push route: %q", e.Tags["route"])
					}
					assertAbsent(t, e, "payload fixture", "e30=")
				}
			}
			if w.Code != tt.wantStatus || n != tt.wantErrors || (w.Code == 400 && len(transport.events) != 0) {
				t.Fatalf("got response %d and %d errors, want %d and %d", w.Code, n, tt.wantStatus, tt.wantErrors)
			}
		})
	}
}

type unusedDLQ struct{}

func (unusedDLQ) Publish(context.Context, string, pubsub.Message) (string, error) {
	return "", errors.New("unexpected DLQ publish")
}

func testChain(monitor *Monitor, h http.Handler) http.Handler {
	return httpx.Instrument(slog.New(slog.DiscardHandler), nil, httpx.Recover(monitor.Middleware(h)))
}

func testMonitor(t *testing.T) (*Monitor, *sentry.Hub, *recordingTransport) {
	t.Helper()
	tr := &recordingTransport{}
	opts := clientOptions("api", settings{dsn: testDSN(), environment: "local", rate: 1})
	opts.Transport = tr
	client, err := sentry.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return &Monitor{client: client}, sentry.NewHub(client, sentry.NewScope()), tr
}

type recordingTransport struct {
	events  []*sentry.Event
	flushes []time.Duration
	onSend  func(*sentry.Event)
}

func (t *recordingTransport) SendEvent(e *sentry.Event) {
	t.events = append(t.events, e)
	if t.onSend != nil {
		t.onSend(e)
	}
}
func (*recordingTransport) Configure(sentry.ClientOptions) {}
func (t *recordingTransport) Flush(timeout time.Duration) bool {
	t.flushes = append(t.flushes, timeout)
	return true
}
func (t *recordingTransport) FlushWithContext(ctx context.Context) bool {
	deadline, _ := ctx.Deadline()
	return t.Flush(time.Until(deadline))
}
func (*recordingTransport) Close() {}

func TestMaskText(t *testing.T) {
	for _, tt := range []struct{ text, marker string }{
		{`"quoted \"fixture\" value"`, "[quoted]"},
		{"'quoted ''fixture'' value'", "[quoted]"},
		{"an.address@example.invalid", "[email]"},
		{"2edcf9f8-0a0a-4a2d-9c2c-611373887065", "[uuid]"},
		{"192.0.2.191", "[ip]"},
		{"[2001:db8::7]:46000", "[ip]"},
		{"::ffff:192.0.2.191", "[ip]"},
		{"fe80::1%fixture", "[ip]"},
		{"https://example.invalid/path?secret=fixture#fragment", "[query]"},
		{"Bearer short=fixture", "[token]"},
		{"eyJhbGciOiA.eyJpc3MiOiA.Zml4dHVyZQ", "[token]"},
		{"abcdefabcdefabcdefabcdef", "[token]"},
		{"AAfjEjaBHeXyzSP/tWP_U123=", "[token]"},
		{"-73.625", "[number]"},
		{"1e+9", "[number]"},
		{"١٢٣", "[number]"},
		{"unquoted free text from a request", "[redacted]"},
	} {
		t.Run(tt.marker+" "+tt.text, func(t *testing.T) {
			got := maskText(tt.text)
			if !strings.Contains(got, tt.marker) || strings.Contains(got, tt.text) {
				t.Errorf("maskText(%q) = %q, want %s", tt.text, got, tt.marker)
			}
			if again := maskText(got); again != got {
				t.Errorf("maskText(%q) = %q, want the same markers", got, again)
			}
		})
	}
	if got := maskText(strings.Repeat("7 ", 1000)); len(got) > 512 || !utf8.ValidString(got) {
		t.Fatalf("mask exceeds byte cap or cuts UTF-8: %d", len(got))
	}
}

func TestScrubSerializedEvent(t *testing.T) {
	const (
		id     = "2edcf9f8-0a0a-4a2d-9c2c-611373887065"
		email  = "an.address@example.invalid"
		ip     = "192.0.2.191"
		bearer = "Bearer synthetic-auth-value"
		route  = "GET /v1/days/{day}"
	)
	for _, transaction := range []bool{false, true} {
		input := `database failed for "` + email + `" ` + id + ` 'private quote' 73.625 ` + ip
		e := &sentry.Event{
			Message: input, Transaction: "GET /v1/days/" + id, Fingerprint: []string{"private fingerprint"},
			Tags: map[string]string{"service": "api", "route": route, "account": "private account tag"},
			User: sentry.User{ID: id, Email: email, IPAddress: ip},
			Request: &sentry.Request{
				URL: "https://example.invalid/v1/days/" + id, QueryString: "x=private query",
				Data: `{"fixture":"private body"}`, Cookies: "private cookie",
				Headers: map[string]string{"Authorization": bearer, "Cookie": "private cookie", "X-Forwarded-For": ip},
				Env:     map[string]string{"REMOTE_ADDR": ip},
			},
			Exception: []sentry.Exception{{Type: "ExampleError", Value: input,
				Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{Function: "Read", Module: "store", Filename: "store.go", Lineno: 99,
					Vars: map[string]any{"fixture": "private variable"}}}}}},
			Contexts: map[string]sentry.Context{
				"runtime": {"name": "go", "private": "private runtime"},
				"os":      {"name": "linux"},
				"trace":   {"op": "http.server", "status": "ok", "data": map[string]string{"url": "private trace data"}},
				"custom":  {"extra": "private context"},
			},
			Breadcrumbs: []*sentry.Breadcrumb{{Type: "default", Category: "http", Level: sentry.LevelInfo,
				Message: input, Data: map[string]any{"body": "private breadcrumb"}, Timestamp: time.Now()}},
			Spans: []*sentry.Span{{Op: "db", Description: input, Tags: map[string]string{"account": "private span tag"},
				Data: map[string]any{"body": "private span data"}}},
		}
		if transaction {
			e.Type = "transaction"
			e.TransactionInfo = &sentry.TransactionInfo{Source: sentry.SourceURL}
		}
		private := []string{id, email, ip, bearer, "private quote", "73.625", "private query", "private body",
			"private cookie", "private account tag", "private runtime", "private trace data", "private context",
			"private breadcrumb", "private span tag", "private span data", "private variable", "private fingerprint",
			"Authorization", "X-Forwarded-For"}
		got := scrubEvent(e)
		assertAbsent(t, got, private...)
		assertAbsent(t, scrubBreadcrumb(e.Breadcrumbs[0], nil), private...)
		if got.Transaction != route || got.Tags["service"] != "api" || got.Exception[0].Type != "ExampleError" ||
			got.Exception[0].Stacktrace.Frames[0].Lineno != 99 || e.Request == nil || e.Breadcrumbs[0].Message != input {
			t.Fatalf("scrubber lost safe fields or modified its input: %+v", got)
		}
	}
}

func assertAbsent(t *testing.T, value any, private ...string) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range private {
		if bytes.Contains(data, []byte(s)) {
			t.Errorf("serialized payload contains %q: %s", s, data)
		}
	}
}

func TestGarminURLNeverSent(t *testing.T) {
	m, _, tr := testMonitor(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/connect/garmin/{segment}/{summary}", func(w http.ResponseWriter, r *http.Request) {
		httpx.MarkVerified(r)
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	seg := strings.Repeat("a", 48)
	r := httptest.NewRequest(http.MethodPost, "/connect/garmin/"+seg+"/hrv", strings.NewReader("private-body"))
	testChain(m, httpx.RecordRoutes(mux)).ServeHTTP(httptest.NewRecorder(), r)
	if len(tr.events) == 0 {
		t.Fatal("missing error event")
	}
	for _, e := range tr.events {
		assertAbsent(t, e, seg, "private-body")
	}
}
