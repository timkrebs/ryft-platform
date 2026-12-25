package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fakeClock(l *Limiter) *time.Time {
	t := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return t }
	return &t
}

func TestBurstThenRefill(t *testing.T) {
	l := New(2, 3)
	now := fakeClock(l)
	for k := 0; k < 3; k++ {
		if ok, _ := l.Allow("u"); !ok {
			t.Fatalf("request %d within the burst must pass", k)
		}
	}
	ok, wait := l.Allow("u")
	if ok || wait != 500*time.Millisecond {
		t.Fatalf("4th must wait 500ms, got ok=%v wait=%v", ok, wait)
	}
	*now = now.Add(500 * time.Millisecond)
	if ok, _ := l.Allow("u"); !ok {
		t.Fatal("one token refills after 500ms at 2/s")
	}
	if ok, _ := l.Allow("other"); !ok {
		t.Fatal("users have separate buckets")
	}
}

func TestIdleBucketsAreDropped(t *testing.T) {
	l := New(1, 1)
	now := fakeClock(l)
	l.Allow("old")
	*now = now.Add(time.Hour)
	for k := 0; k < 1024; k++ {
		l.Allow("new")
	}
	if _, ok := l.buckets["old"]; ok {
		t.Fatal("an idle bucket must be evicted")
	}
}

// Both sync paths run ingest's one handler: the sync class and one bucket per user, so the second path is no way
// around the sync budget (D464).
func TestBothSyncPathsShareOneBucket(t *testing.T) {
	u := NewUserLimits()
	now := fakeClock(u.sync)
	sync := func(path, user string) (string, bool, time.Duration) {
		return u.Allow(httptest.NewRequest(http.MethodPost, path, nil), user)
	}
	if class, _, _ := sync("/v1/wearables/healthkit/sync", "fresh"); class != "sync" {
		t.Fatalf("the HealthKit sync path is the sync class, got %s", class)
	}
	// 30 on each path use up the one burst of 60.
	for k := 0; k < 30; k++ {
		if _, ok, _ := sync("/v1/sync", "a"); !ok {
			t.Fatalf("/v1/sync %d within the burst must pass", k)
		}
		if _, ok, _ := sync("/v1/wearables/healthkit/sync", "a"); !ok {
			t.Fatalf("HealthKit sync %d within the burst must pass", k)
		}
	}
	for _, path := range []string{"/v1/sync", "/v1/wearables/healthkit/sync"} {
		if _, ok, wait := sync(path, "a"); ok || wait != 500*time.Millisecond {
			t.Fatalf("%s after the shared burst must wait 500 ms (2/s): ok %v wait %v", path, ok, wait)
		}
	}
	*now = now.Add(500 * time.Millisecond)
	if _, ok, _ := sync("/v1/wearables/healthkit/sync", "a"); !ok {
		t.Fatal("one token refills after 500 ms")
	}
	if _, ok, _ := sync("/v1/sync", "a"); ok {
		t.Fatal("the refilled token was taken by the other path: the bucket is shared")
	}
	if _, ok, _ := u.Allow(httptest.NewRequest(http.MethodGet, "/v1/days", nil), "a"); !ok {
		t.Fatal("the default budget is its own")
	}
}

func TestUserLimitsClassifiesSync(t *testing.T) {
	u := NewUserLimits()
	if class, _, _ := u.Allow(httptest.NewRequest(http.MethodPost, "/v1/sync", nil), "a"); class != "sync" {
		t.Fatalf("sync class expected, got %s", class)
	}
	if class, _, _ := u.Allow(httptest.NewRequest(http.MethodGet, "/v1/days", nil), "a"); class != "default" {
		t.Fatalf("default class expected, got %s", class)
	}
	if class, _, _ := u.Allow(httptest.NewRequest(http.MethodPut, "/v1/sessions/0b1c", nil), "a"); class != "session" {
		t.Fatalf("session saves have their own class, got %s", class)
	}
	if class, _, _ := u.Allow(httptest.NewRequest(http.MethodGet, "/v1/sessions/0b1c", nil), "a"); class != "default" {
		t.Fatalf("reading a session is a default request, got %s", class)
	}
	// The training import: its own budget, bursts of 5, then one every 5 s; other routes unaffected.
	imp := func() (string, bool, time.Duration) {
		return u.Allow(httptest.NewRequest(http.MethodPost, "/v1/train/import", nil), "imp")
	}
	for k := 0; k < 5; k++ {
		if class, ok, _ := imp(); class != "import" || !ok {
			t.Fatalf("import %d: class %s ok %v", k, class, ok)
		}
	}
	if _, ok, wait := imp(); ok || wait <= 4*time.Second || wait > 5*time.Second {
		t.Fatalf("the sixth import waits about 5 s: ok %v wait %v", ok, wait)
	}
	if _, ok, _ := u.Allow(httptest.NewRequest(http.MethodGet, "/v1/days", nil), "imp"); !ok {
		t.Fatal("the import's budget is its own")
	}
	// A connection start (D257): bursts of 5, then one a minute, its own budget; the other connection routes are default.
	start := func() (string, bool, time.Duration) {
		return u.Allow(httptest.NewRequest(http.MethodPost, "/v1/me/connections/garmin/start", nil), "con")
	}
	for k := 0; k < 5; k++ {
		if class, ok, _ := start(); class != "connect" || !ok {
			t.Fatalf("start %d: class %s ok %v", k, class, ok)
		}
	}
	if _, ok, wait := start(); ok || wait < 59*time.Second || wait > 61*time.Second {
		t.Fatalf("the sixth start waits about a minute: ok %v wait %v", ok, wait)
	}
	for _, c := range []struct{ method, path string }{{"GET", "/v1/me/connections"}, {"POST", "/v1/me/connections/garmin/confirm"}, {"DELETE", "/v1/me/connections/garmin"}} {
		if class, ok, _ := u.Allow(httptest.NewRequest(c.method, c.path, nil), "con"); class != "default" || !ok {
			t.Fatalf("%s %s: class %s ok %v, want default", c.method, c.path, class, ok)
		}
	}
	// A backfill: 60 pages back to back must all pass.
	for k := 0; k < 60; k++ {
		if _, ok, _ := u.Allow(httptest.NewRequest(http.MethodPost, "/v1/sync", nil), "b"); !ok {
			t.Fatalf("backfill page %d was limited", k)
		}
	}
}
