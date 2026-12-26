package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/sealed"
	"github.com/timkrebs/ryft/internal/store"
)

// exportStore answers ExportConnection only: the route reads nothing else (no flag, no consent, no preview), and
// the embedded nil interface panics on any other call.
type exportStore struct {
	connectStore
	calls []exportCall
	page  store.ConnectionExport
	err   error
}

type exportCall struct {
	user            uuid.UUID
	provider, after string
	limit           int
}

func (s *exportStore) ExportConnection(_ context.Context, user uuid.UUID, provider, after string, limit int) (store.ConnectionExport, error) {
	s.calls = append(s.calls, exportCall{user, provider, after, limit})
	return s.page, s.err
}

// exportRig is the api's mux over exportStore with the beta gate on, consent enforced and an account that has no
// beta access and no consent: the export must still answer.
func exportRig(t *testing.T) (*connRig, *exportStore) {
	t.Helper()
	st := &exportStore{}
	rg := &connRig{t: t, logs: &lockedBuffer{}}
	log := logx.NewWriter(rg.logs, "api", slog.LevelDebug)
	// Only the fake is configured: garmin and suunto are known from the catalog without being served.
	reg, err := connect.NewRegistry(fake.New("x"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := sealed.ParseKey(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	beta := config.Beta{Gate: config.ModeOn, Consent: config.ModeOn, PrivacyPolicyVersion: connPolicy}
	c := newConnectAPI(st, reg, config.Connect{GarminPreview: true}, key, beta, nil, log)
	h := &handler{conn: c, log: log, beta: beta}
	mux := newMux(h, muxOptions{log: log, verifier: tokenVerifier{}, ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: beta.Gate, attest: config.AppAttest{Mode: config.ModeOff}, authMode: config.AuthAPIKey,
		clients: httpx.NewClientKeys(1),
		loadUser: func(_ context.Context, p auth.Principal) (model.User, error) {
			return model.User{ID: p.UserID}, nil // no beta access, no consent
		}})
	rg.srv = httpx.Instrument(log, nil, mux)
	return rg, st
}

func TestConnectionExportAnswersWithoutGateConsentOrFlag(t *testing.T) {
	rg, st := exportRig(t)
	u := uuid.New()
	connected := time.Date(2026, 12, 1, 7, 10, 0, 0, time.UTC)
	puid, rid, kind, state := "synthetic-puid-1", "synthetic-record-7", "sleep", model.RecordFinal
	st.page = store.ConnectionExport{
		Connection: &store.ConnectionRow{Provider: "garmin", Status: model.ConnectionConnected, ConnectedAt: connected, ProviderUserID: &puid, Permissions: []string{"read_sleep"}},
		Sleep: []model.ConnectionExportSleepSegment{{Start: connected.Add(time.Hour), End: connected.Add(2 * time.Hour), Stage: "core",
			RecordState: &state, RecordKind: &kind, RecordID: &rid}},
		NextAfter: new("opaque-cursor"),
	}
	w := rg.do(u, "GET", "/v1/me/connections/garmin/export", nil)
	page := decode[model.ConnectionExportPage](t, w, 200)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", w.Header().Get("Cache-Control"))
	}
	if page.Provider != "garmin" || page.Connection == nil || page.Connection.Status != "connected" || page.Connection.History != "none" ||
		len(page.SleepSegments) != 1 || page.SleepSegments[0].Stage != "core" || page.NextAfter == nil || *page.NextAfter != "opaque-cursor" {
		t.Fatalf("page %+v", page)
	}
	// Every list is [] when empty, never null; workouts is always [].
	for _, want := range []string{`"samples":[]`, `"workouts":[]`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("body lacks %s: %s", want, w.Body)
		}
	}
	if len(st.calls) != 1 || st.calls[0] != (exportCall{u, "garmin", "", model.ConnectionExportDefaultLimit}) {
		t.Fatalf("store calls %+v, want one for the caller's account, garmin, first page, limit 1000", st.calls)
	}
	// suunto is known (the catalog) though not configured; the fake is configured.
	for _, p := range []string{"suunto", "fake"} {
		if w := rg.do(u, "GET", "/v1/me/connections/"+p+"/export?limit=5000&after=abc", nil); w.Code != 200 {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
	if last := st.calls[len(st.calls)-1]; last.after != "abc" || last.limit != 5000 {
		t.Errorf("after and limit not passed: %+v", last)
	}
	// The log names the provider and counts, never the provider's ids or a value. Every line of an authenticated
	// request carries the request's user_id attribute (as on every route, assertNoConnectIDs); the export line adds
	// no id of its own, so that one attribute is taken out before the check.
	logs := rg.logs.String()
	for _, secret := range []string{puid, rid, "opaque-cursor"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the logs hold %q", secret)
		}
	}
	var lines []string
	for line := range strings.SplitSeq(logs, "\n") {
		if strings.Contains(line, `"msg":"connect export"`) {
			lines = append(lines, strings.ReplaceAll(line, `"user_id":"`+u.String()+`"`, ""))
		}
	}
	if len(lines) == 0 || !strings.Contains(lines[0], `"sleep_segments":1`) || !strings.Contains(lines[0], `"provider":"garmin"`) {
		t.Fatalf("no connect export line with the provider and counts: %s", logs)
	}
	if exportLines := strings.Join(lines, "\n"); strings.Contains(exportLines, u.String()) || strings.Contains(exportLines, u.String()[:8]) {
		t.Errorf("the export line names the account: %s", exportLines)
	}
}

func TestConnectionExportRefusals(t *testing.T) {
	rg, st := exportRig(t)
	u := uuid.New()
	for _, q := range []string{"limit=0", "limit=5001", "limit=-1", "limit=abc", "limit=", "limit=1&limit=2", "after=", "after=a&after=b", "page=1", "limit=1.5"} {
		if w := rg.do(u, "GET", "/v1/me/connections/garmin/export?"+q, nil); w.Code != 400 || codeOf(w) != "" {
			t.Errorf("?%s: %d %s, want 400 without a code", q, w.Code, w.Body)
		}
	}
	for _, p := range []string{"nosuch", "unknown", "x", "Garmin", "9garmin"} {
		if w := rg.do(u, "GET", "/v1/me/connections/"+p+"/export", nil); w.Code != 404 || codeOf(w) != model.CodeUnknownProvider {
			t.Errorf("%s: %d %s, want 404 unknown_provider", p, w.Code, w.Body)
		}
	}
	if len(st.calls) != 0 {
		t.Fatalf("a refused request reached the store: %+v", st.calls)
	}
	// limit 1 and 5000 are in range.
	for _, q := range []string{"limit=1", "limit=5000"} {
		if w := rg.do(u, "GET", "/v1/me/connections/garmin/export?"+q, nil); w.Code != 200 {
			t.Errorf("?%s: %d", q, w.Code)
		}
	}
	// The store's refusal of a cursor (another account's or provider's, malformed) is a 400.
	st.err = store.ErrConnectionExportInvalid
	if w := rg.do(u, "GET", "/v1/me/connections/garmin/export?after=foreign", nil); w.Code != 400 {
		t.Errorf("foreign cursor: %d", w.Code)
	}
	// A failed read is a 5xx and never a page.
	st.err = errors.New("read failed")
	st.page = store.ConnectionExport{Sleep: []model.ConnectionExportSleepSegment{{Stage: "core"}}}
	w := rg.do(u, "GET", "/v1/me/connections/garmin/export", nil)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "sleep_segments") || strings.Contains(w.Body.String(), "next_after") {
		t.Errorf("failed read: %d %s, want a 500 error body only", w.Code, w.Body)
	}
}

// On a migrated database: the entry while connected, the flag-gated provider exported though its flag is off for
// the account, and after the disconnect connection null with empty lists.
func TestConnectionExportOnTheDatabase(t *testing.T) {
	rg := newConnRig(t)
	u, other := rg.account(), rg.account()
	rg.connectAccount(u, "fake")
	rg.connectAccount(other, "fake")
	page := decode[model.ConnectionExportPage](t, rg.do(u, "GET", "/v1/me/connections/fake/export?limit=1", nil), 200)
	if page.Connection == nil || page.Connection.Status != model.ConnectionConnected || len(page.SleepSegments)+len(page.Samples) != 0 || page.NextAfter != nil {
		t.Fatalf("connected, no data: %+v", page)
	}
	// garmin's flag is off for u: the export still answers (nothing stored).
	if g := decode[model.ConnectionExportPage](t, rg.do(u, "GET", "/v1/me/connections/garmin/export", nil), 200); g.Connection != nil {
		t.Fatalf("garmin: %+v", g)
	}
	rg.do(u, "DELETE", "/v1/me/connections/fake", nil)
	page = decode[model.ConnectionExportPage](t, rg.do(u, "GET", "/v1/me/connections/fake/export", nil), 200)
	if page.Connection != nil || len(page.SleepSegments)+len(page.Samples)+len(page.Workouts) != 0 || page.NextAfter != nil {
		t.Fatalf("after the disconnect: %+v", page)
	}
	// The other account's connection is untouched and its own.
	if p := decode[model.ConnectionExportPage](t, rg.do(other, "GET", "/v1/me/connections/fake/export", nil), 200); p.Connection == nil {
		t.Fatal("the other account lost its entry")
	}
}

// The export keeps the App Attest check (only the disconnect is exempt) and leaves the beta gate open.
func TestConnectionExportGates(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/v1/me/connections/garmin/export", nil)
	if attestExempt(r) {
		t.Error("the export must not be exempt from App Attest")
	}
	if !isConnectionExport(r) {
		t.Error("the export must pass the beta gate")
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/v1/me/connections/garmin/export"}, {"GET", "/v1/me/connections/garmin"}, {"GET", "/v1/me/connections/export"},
		{"GET", "/v1/me/connections/garmin/export/"}, {"GET", "/v1/me/connections/a/b/export"}, {"GET", "/v1/me/connectionsx/garmin/export"},
	} {
		if isConnectionExport(httptest.NewRequest(c.method, c.path, nil)) {
			t.Errorf("%s %s must not pass as the export", c.method, c.path)
		}
	}
}
