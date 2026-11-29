package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
)

func TestBetaGate(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	without, with := model.User{}, model.User{BetaAccess: true}
	for _, c := range []struct {
		method, path string
		user         model.User
		want         int
	}{
		{"GET", "/v1/days", without, 403}, {"POST", "/v1/devices/x/push", without, 403},
		{"GET", "/v1/me", without, 204}, {"GET", "/v1/config", without, 204}, {"GET", "/v1/model", without, 204},
		{"GET", nutritionDiaryExportPath, without, 204},
		{"POST", "/v1/me/invite", without, 204}, {"POST", "/v1/me/consent", without, 204},
		{"DELETE", "/v1/me/consent", without, 204}, {"POST", "/v1/feedback", without, 204},
		{"PATCH", "/v1/me", without, 403}, {"GET", "/v1/days", with, 204},
	} {
		rec := httptest.NewRecorder()
		betaGate(config.ModeOn, inner).ServeHTTP(rec, asUser(httptest.NewRequest(c.method, c.path, nil), c.user))
		if rec.Code != c.want {
			t.Errorf("%s %s (access %v): %d, want %d", c.method, c.path, c.user.BetaAccess, rec.Code, c.want)
		}
		if rec.Code == 403 && !strings.Contains(rec.Body.String(), `"code":"invite_required"`) {
			t.Errorf("%s %s: body %s", c.method, c.path, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	betaGate(config.ModeOff, inner).ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, "/v1/days", nil), without))
	if rec.Code != 204 || rec.Header().Get("X-RYFT-Gate") != "" {
		t.Fatal("gate off: everyone passes, no header")
	}
	// warn: served, with the code it would have been refused with.
	for _, c := range []struct {
		user   model.User
		path   string
		header string
	}{{without, "/v1/days", "invite_required"}, {with, "/v1/days", ""}, {without, "/v1/me", ""}} {
		rec := httptest.NewRecorder()
		betaGate(config.ModeWarn, inner).ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, c.path, nil), c.user))
		if rec.Code != 204 || rec.Header().Get("X-RYFT-Gate") != c.header {
			t.Errorf("warn, %s, access %v: %d, X-RYFT-Gate %q, want 204 %q", c.path, c.user.BetaAccess, rec.Code,
				rec.Header().Get("X-RYFT-Gate"), c.header)
		}
	}
}

// Codex's second pass on #276, finding 3: a grant whose request read the account before another grant or a
// withdrawal committed records nothing and says so: 409 consent_changed, not a 204 the app takes for a recorded
// consent (D319). The app shows an error on the consent step; the user's next tap is a fresh read and lands.
func TestConsentChangedConflict(t *testing.T) {
	h, u, st := journalHandler(t)
	h.beta = config.Beta{PrivacyPolicyVersion: "2026-10-20", PrivacyPolicyURL: "https://ryftlab.de/privacy"}
	ctx := context.Background()
	read, _, err := st.GetUser(ctx, u.ID) // the request authenticates: no consent
	if err != nil {
		t.Fatal(err)
	}
	// Another device grants and withdraws before the request reaches the grant.
	if err := st.GrantConsent(ctx, u.ID, "2026-10-20", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	rec := call(t, h.postConsent, read, "POST", "/v1/me/consent", `{"policy_version": "2026-10-20"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"consent_changed"`) {
		t.Fatalf("the superseded grant: %d %s; want 409 consent_changed", rec.Code, rec.Body)
	}
	if g, _, _ := st.GetUser(ctx, u.ID); g.Consent != nil {
		t.Fatalf("the withdrawal must stand: %+v", g.Consent)
	}
	fresh, _, _ := st.GetUser(ctx, u.ID)
	if rec := call(t, h.postConsent, fresh, "POST", "/v1/me/consent", `{"policy_version": "2026-10-20"}`); rec.Code != 204 {
		t.Fatalf("the next tap: %d %s", rec.Code, rec.Body)
	}
	if g, _, _ := st.GetUser(ctx, u.ID); g.Consent == nil || g.Consent.PolicyVersion != "2026-10-20" {
		t.Fatalf("stored: %+v", g.Consent)
	}
}

func TestConsentAndInviteAPI(t *testing.T) {
	h, u, st := journalHandler(t)
	h.beta = config.Beta{PrivacyPolicyVersion: "2026-10-20", PrivacyPolicyURL: "https://ryftlab.de/privacy"}
	ctx := context.Background()
	if rec := call(t, h.postConsent, u, "POST", "/v1/me/consent", `{"policy_version": "2025-01-01"}`); rec.Code != 422 {
		t.Fatalf("an outdated version: %d", rec.Code)
	}
	if rec := call(t, h.postConsent, u, "POST", "/v1/me/consent", `{"policy_version": "2026-10-20", "app_version": "0.9.0 (41)"}`); rec.Code != 204 {
		t.Fatalf("consent: %d %s", rec.Code, rec.Body)
	}
	if g, _, _ := st.GetUser(ctx, u.ID); g.Consent == nil || g.Consent.PolicyVersion != "2026-10-20" {
		t.Fatalf("stored: %+v", g.Consent)
	}
	if rec := call(t, h.deleteConsent, u, "DELETE", "/v1/me/consent", ""); rec.Code != 204 {
		t.Fatal("withdraw")
	}
	rec := call(t, h.remoteConfig, u, "GET", "/v1/config", "")
	var cfg model.RemoteConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if cfg.PrivacyPolicyVersion != "2026-10-20" || cfg.PrivacyPolicyURL != "https://ryftlab.de/privacy" {
		t.Fatalf("config: %+v", cfg)
	}

	// Invite codes through the admin routes and the user's redeem.
	a := admin{h: h}
	r := httptest.NewRequest(http.MethodPost, "/v1/admin/invites", strings.NewReader(`{"note": "Anna", "max_uses": 1}`))
	cr := httptest.NewRecorder()
	a.createInvite(cr, r)
	var inv model.BetaInvite
	if err := json.Unmarshal(cr.Body.Bytes(), &inv); err != nil || cr.Code != 201 || inv.Note != "Anna" {
		t.Fatalf("create: %d %s", cr.Code, cr.Body)
	}
	for body, want := range map[string]int{`{"max_uses": 0}`: 422, `{"expires_at": "2020-01-01T00:00:00Z"}`: 422} {
		rr := httptest.NewRecorder()
		a.createInvite(rr, httptest.NewRequest(http.MethodPost, "/v1/admin/invites", strings.NewReader(body)))
		if rr.Code != want {
			t.Errorf("create %s: %d", body, rr.Code)
		}
	}
	// journalHandler's user was created after 0017, so it starts without access.
	if rec := call(t, h.redeemInvite, u, "POST", "/v1/me/invite", `{"code": "RYFT-ZZZZ-ZZZZ"}`); rec.Code != 422 || !strings.Contains(rec.Body.String(), "invalid or used code") {
		t.Fatalf("unknown code: %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, h.redeemInvite, u, "POST", "/v1/me/invite", `{"code": "`+strings.ToLower(inv.Code)+`"}`); rec.Code != 204 {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body)
	}
	if g, _, _ := st.GetUser(ctx, u.ID); !g.BetaAccess {
		t.Fatal("access after the code")
	}
	lr := httptest.NewRecorder()
	a.invites(lr, httptest.NewRequest(http.MethodGet, "/v1/admin/invites", nil))
	if !strings.Contains(lr.Body.String(), `"uses":1`) {
		t.Fatalf("list: %s", lr.Body)
	}
	dr := httptest.NewRecorder()
	d := httptest.NewRequest(http.MethodDelete, "/v1/admin/invites/"+inv.Code, nil)
	d.SetPathValue("code", inv.Code)
	a.revokeInvite(dr, d)
	if dr.Code != 204 {
		t.Fatalf("revoke: %d", dr.Code)
	}
}
