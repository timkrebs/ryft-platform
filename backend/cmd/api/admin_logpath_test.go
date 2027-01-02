package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
)

var anyUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// D483 (SEC1): the access line of every /v1/admin route with a path parameter logs the route pattern, never the
// account id or code in the path: refused before auth, a preflight and a path no route matches included.
func TestAdminAccessLogHasNoPathIDs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := quietHandler()
	h.log = log
	srv := httpInstrumentAdmin(log, h)
	param := regexp.MustCompile(`\{[a-z_]+\}`)
	n := 0
	for _, route := range (admin{h: h}).routes() {
		method, pattern, _ := strings.Cut(route.pattern, " ")
		if !strings.Contains(pattern, "{") {
			continue
		}
		n++
		path := param.ReplaceAllStringFunc(pattern, func(string) string { return uuid.NewString() })
		for _, r := range []*http.Request{httptest.NewRequest(method, path, nil), preflight(path, method)} {
			buf.Reset()
			srv.ServeHTTP(httptest.NewRecorder(), r)
			line := buf.String()
			if anyUUID.MatchString(line) {
				t.Errorf("%s %s: the access line holds a path id", r.Method, pattern)
			}
			if !strings.Contains(line, `"path":"`+pattern+`"`) {
				t.Errorf("%s %s: the access line does not log the pattern", r.Method, pattern)
			}
		}
	}
	if n < 15 {
		t.Fatalf("checked %d admin routes with a parameter, want all of them", n)
	}
	buf.Reset()
	srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/admin/users/"+uuid.NewString()+"/unknown", nil))
	if line := buf.String(); anyUUID.MatchString(line) || !strings.Contains(line, `"path":"/v1/admin/"`) {
		t.Error("an unmatched admin path logs its id")
	}
}

func preflight(path, method string) *http.Request {
	r := httptest.NewRequest(http.MethodOptions, path, nil)
	r.Header.Set("Origin", "https://ryftlab.de")
	r.Header.Set("Access-Control-Request-Method", method)
	return r
}

func httpInstrumentAdmin(log *slog.Logger, h *handler) http.Handler {
	clients := httpx.NewClientKeys(1)
	return httpx.Instrument(log, clients, adminRoutes(h, adminOptions{Key: testAdminKey, Origins: []string{"https://ryftlab.de"},
		Limiter: wide(), Clients: clients, Timeout: 5 * time.Second}))
}
