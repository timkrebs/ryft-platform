package garmin

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/providertest"
)

// The re-delivery request: the pinned method and template filled with Unix seconds, the bearer and nothing else; the
// answer's status and a bounded numeric Retry-After only; the body drained, never read; no redirect followed; a
// request that never left or that left without an answer told apart.
func TestBackfillRequest(t *testing.T) {
	var calls atomic.Int32
	var status atomic.Int32
	retryAfter := ""
	srv := providertest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/redeliver" || r.URL.Query().Get("a") != "1700000000" ||
			r.URL.Query().Get("b") != "1700086400" || r.Header.Get("Authorization") != "Bearer access-1" || r.ContentLength > 0 {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		if status.Load() == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(strings.Repeat("provider text ", 10000)))
	}))
	p := New(Config{Client: srv.Client(), Backfill: map[string]BackfillEndpoint{
		connect.KindSleep: {Method: http.MethodPost, URL: srv.URL + "/redeliver?a={start}&b={end}"}}})
	start, end := time.Unix(1700000000, 0), time.Unix(1700086400, 0)
	if !p.BackfillConfigured(connect.KindSleep) || p.BackfillConfigured(connect.KindHRV) {
		t.Fatal("configured kinds")
	}
	for _, tc := range []struct {
		status     int
		retryAfter string
		want       *int
	}{
		{202, "", nil}, {200, "", nil}, {409, "", nil}, {401, "", nil}, {403, "", nil}, {400, "", nil}, {500, "", nil}, {503, "", nil},
		{302, "", nil}, {429, "120", ptr(120)}, {429, "999999", ptr(maxRetryAfter)}, {429, "soon", nil}, {429, "-3", nil},
	} {
		status.Store(int32(tc.status))
		retryAfter = tc.retryAfter
		a, err := p.Backfill(t.Context(), connect.KindSleep, start, end, "access-1")
		if err != nil || a.Status != tc.status || (a.RetryAfter == nil) != (tc.want == nil) || (tc.want != nil && *a.RetryAfter != *tc.want) {
			t.Errorf("%d %q: %+v %v", tc.status, tc.retryAfter, a, err)
		}
	}
	if calls.Load() != 13 {
		t.Fatalf("calls %d: a redirect was followed or a call repeated", calls.Load())
	}
	// Not configured, or no token: nothing leaves.
	if _, err := p.Backfill(t.Context(), connect.KindHRV, start, end, "access-1"); !errors.Is(err, ErrBackfillNotSent) {
		t.Fatal(err)
	}
	if _, err := p.Backfill(t.Context(), connect.KindSleep, start, end, ""); !errors.Is(err, ErrBackfillNotSent) || calls.Load() != 13 {
		t.Fatal("sent without a token")
	}
}

func ptr(n int) *int { return &n }

// A request that left and got no answer in time is unknown; one that could not leave is not sent. The errors hold
// no URL.
func TestBackfillTimeoutAfterSendIsUnknown(t *testing.T) {
	release := make(chan struct{})
	srv := providertest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	t.Cleanup(func() { close(release) })
	tmpl := map[string]BackfillEndpoint{connect.KindHRV: {Method: http.MethodGet, URL: srv.URL + "/redeliver/{start}/{end}"}}
	p := New(Config{Client: srv.Client(), Backfill: tmpl})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := p.Backfill(ctx, connect.KindHRV, time.Unix(1, 0), time.Unix(2, 0), "access-1")
	if !errors.Is(err, ErrBackfillUnknown) || strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("after send: %v", err)
	}
	// A transport that fails before writing (as a refused dial does): not sent.
	const goneURL = "https://provider.invalid"
	refused := New(Config{Client: &http.Client{Transport: failBeforeWrite{}},
		Backfill: map[string]BackfillEndpoint{connect.KindHRV: {Method: http.MethodGet, URL: goneURL + "/r/{start}/{end}"}}})
	if _, err := refused.Backfill(t.Context(), connect.KindHRV, time.Unix(1, 0), time.Unix(2, 0), "access-1"); !errors.Is(err, ErrBackfillNotSent) ||
		strings.Contains(err.Error(), goneURL) {
		t.Fatalf("before send: %v", err)
	}
}

// The re-delivery never rides a reused connection (net/http resends an idempotent request whose reused connection
// broke, and a GET must leave once); the provider's shared client keeps its pooling.
func TestBackfillClientNeverReusesAConnection(t *testing.T) {
	shared := &http.Transport{}
	for _, c := range []*http.Client{{}, {Transport: shared}} {
		p := New(Config{Client: c})
		tr, ok := p.backfillClient().Transport.(*http.Transport)
		if !ok || !tr.DisableKeepAlives || tr == shared {
			t.Fatalf("backfill transport %T keep-alives off %v", p.backfillClient().Transport, ok && tr.DisableKeepAlives)
		}
		if pt, _ := p.cfg.Client.Transport.(*http.Transport); pt != nil && pt.DisableKeepAlives {
			t.Fatal("the shared client lost its keep-alives")
		}
	}
	if shared.DisableKeepAlives {
		t.Fatal("the shared transport was changed")
	}
}

type failBeforeWrite struct{}

func (failBeforeWrite) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial provider.invalid: connection refused")
}
