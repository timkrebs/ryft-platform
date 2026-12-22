package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/waitlistmail"
)

const wlLink = "https://testflight.apple.com/join/Example1"

func TestWaitlistMode(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	for _, mode := range []string{"", "off", "Collect", "collect", "launch"} {
		env["WAITLIST_MODE"] = mode
		if w := loadWaitlist(nil, get, quietHandler().log); w != nil && w.mail != nil {
			t.Fatalf("enabled %q without credentials", mode)
		}
	}
	env["WAITLIST_TENANT_ID"] = "11111111-1111-1111-1111-111111111111"
	env["WAITLIST_CLIENT_ID"] = "22222222-2222-2222-2222-222222222222"
	env["WAITLIST_CLIENT_SECRET"] = "synthetic"
	env["WAITLIST_TESTFLIGHT_URL"] = wlLink
	for _, mode := range []string{"collect", "launch"} {
		env["WAITLIST_MODE"] = mode
		for _, id := range []string{"", "preview@example.invalid", env["WAITLIST_CLIENT_ID"], env["WAITLIST_TENANT_ID"]} {
			env["WAITLIST_SENDER_OBJECT_ID"] = id
			w := loadWaitlist(nil, get, quietHandler().log)
			if w == nil || w.mail != nil || w.flight != "" {
				t.Fatalf("%s must retain only cleanup without a valid mailbox ID", mode)
			}
		}
	}
	env["WAITLIST_SENDER_OBJECT_ID"] = "33333333-3333-3333-3333-333333333333"
	env["WAITLIST_MODE"] = "launch"
	for _, link := range []string{"", wlLink + "?id=1", wlLink + "#x", wlLink + "/../", "https://testflight.apple.com@bad.invalid/join/Example1", "http://testflight.apple.com/join/Example1", wlLink} {
		env["WAITLIST_TESTFLIGHT_URL"] = link
		w := loadWaitlist(nil, get, quietHandler().log)
		if w == nil || (w.mail != nil) != (link == wlLink) {
			t.Fatal("launch URL gate")
		}
	}
	env["WAITLIST_MODE"] = "collect"
	if w := loadWaitlist(nil, get, quietHandler().log); w == nil || w.mail == nil || w.flight != "" {
		t.Fatal("collect gate")
	}
}

type wlMail struct {
	confirm, remove, link   string
	confirmations, launches int
	err                     error
}

func (m *wlMail) Confirmation(_ context.Context, _, _, confirm, remove string) error {
	m.confirm, m.remove = confirm, remove
	m.confirmations++
	return m.err
}
func (m *wlMail) Launch(_ context.Context, _, _, link string) error {
	m.launches++
	m.link = link
	return m.err
}

func wlRequest(w *waitlist, path, origin, body string) *httptest.ResponseRecorder {
	h := quietHandler()
	mux := httpx.SecurityHeaders(newMux(h, muxOptions{log: h.log, verifier: refuseAll{}, tick: http.NotFoundHandler(), waitlist: w}))
	method := http.MethodPost
	if body == "" {
		method = http.MethodGet
	}
	r := httptest.NewRequest(method, "/waitlist/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

const (
	wlSite = "https://ryftlab.de"
	wlAPI  = "https://api.ryftlab.de"
	wlBody = "locale=de&notice=wl-2026-12-21&email=test%40example.invalid"
)

func TestWaitlistGuards(t *testing.T) {
	w := &waitlist{mail: &wlMail{}, now: func() time.Time { return store.WaitlistEnd().Add(-1 * time.Hour) }}
	if rec := wlRequest(nil, "subscribe", wlSite, wlBody); rec.Code != 404 {
		t.Fatal("default route open")
	}
	for _, origin := range []string{"", "null", "https://ryftlab.de.evil.invalid", wlAPI} {
		if rec := wlRequest(w, "subscribe", origin, wlBody); rec.Code != 403 {
			t.Fatal("origin accepted")
		}
	}
	for _, suffix := range []string{"&unknown=x", "&email=b", "&locale=de", "&x=" + strings.Repeat("x", 3000)} {
		if rec := wlRequest(w, "subscribe", wlSite, wlBody+suffix); rec.Code != 400 {
			t.Fatal("accepted extra fields")
		}
	}
	for _, address := range []string{"a@example.invalid\r\nCc: b@example.invalid", "a@example.invalid\n", "Test <a@example.invalid>", "a@example.invalid,b@example.invalid", "a@localhost", "a@b..invalid", "a@-domain.invalid", strings.Repeat("a", 65) + "@example.invalid"} {
		rec := wlRequest(w, "subscribe", wlSite, "locale=en&notice=wl-2026-12-21&email="+url.QueryEscape(address))
		if rec.Code != 400 || strings.Contains(rec.Body.String(), address) {
			t.Fatal("accepted or reflected unsafe address")
		}
	}
	for _, body := range []string{strings.Replace(wlBody, "de", "fr", 1), strings.Replace(wlBody, "2026", "2025", 1)} {
		if rec := wlRequest(w, "subscribe", wlSite, body); rec.Code != 400 {
			t.Fatal("accepted invalid notice or locale")
		}
	}
	if rec := wlRequest(w, "subscribe", wlSite, wlBody+"&website=trap"); rec.Code != 200 {
		t.Fatal("trap disclosed")
	}
	for _, p := range []string{"confirm", "remove"} {
		for _, q := range []string{"?token=redacted", "?lang=de&lang=en", "?lang=es"} {
			if rec := wlRequest(w, p+q, "", ""); rec.Code != 400 {
				t.Fatal("invalid query")
			}
		}
		for _, origin := range []string{"", "null", wlSite} {
			if rec := wlRequest(w, p, origin, "token=invalid"); rec.Code != 403 {
				t.Fatal("wrong origin")
			}
		}
		rec := wlRequest(w, p+"?lang=de", "", "")
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, `lang="de"`) || !strings.Contains(body, "disabled") || !strings.Contains(body, "history.replaceState") || strings.Contains(body, "submit(") || rec.Header().Get("Referrer-Policy") != "strict-origin" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unsafe GET")
		}
		_, script, ok := strings.Cut(body, "<script>")
		script, _, _ = strings.Cut(script, "</script>")
		digest := sha256.Sum256([]byte(script))
		csp := rec.Header().Get("Content-Security-Policy")
		if !ok || !strings.Contains(csp, "script-src 'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'") || strings.Contains(csp, "unsafe-inline") {
			t.Fatal("script CSP")
		}
	}
}

func TestWaitlistFlow(t *testing.T) {
	pool := testPool(t)
	m := &wlMail{}
	now := store.WaitlistEnd().Add(-48 * time.Hour)
	w := &waitlist{st: store.New(dupRolePool(t, pool, "ryft_api")), mail: m, now: func() time.Time { return now }}
	subscribe := func(body string) string {
		t.Helper()
		rec := wlRequest(w, "subscribe", wlSite, body)
		if rec.Code != 200 || strings.Contains(rec.Body.String(), "example.invalid") || !strings.Contains(rec.Body.String(), `lang="de"`) {
			t.Fatalf("signup %d", rec.Code)
		}
		return rec.Body.String()
	}
	first := subscribe(wlBody)
	if first != subscribe(strings.Replace(wlBody, "test", "TEST", 1)) || m.confirmations != 1 || m.confirm == m.remove || len(m.confirm) != 43 {
		t.Fatal("duplicate/confirmation")
	}
	for _, action := range []string{"confirm", "remove"} {
		wlRequest(w, action+"?lang=de", "", "")
	}
	if rec := wlRequest(w, "confirm?lang=de", wlAPI, "token="+m.remove); rec.Code != 410 {
		t.Fatal("cross purpose")
	}
	if rec := wlRequest(w, "confirm?lang=de", wlAPI, "token="+m.confirm); rec.Code != 200 || strings.Contains(rec.Body.String(), m.confirm) || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("confirmation")
	}
	if rec := wlRequest(w, "confirm", wlAPI, "token="+m.confirm); rec.Code != 410 {
		t.Fatal("replay")
	}
	subscribe(strings.Replace(wlBody, "test", "two", 1))
	wlRequest(w, "confirm", wlAPI, "token="+m.confirm)
	if rec := wlRequest(w, "remove", wlAPI, "token="+m.remove); rec.Code != 200 {
		t.Fatal("withdrawal")
	}
	subscribe(strings.Replace(wlBody, "test", "three", 1))
	if err := w.launch(t.Context()); err != nil || m.launches != 0 {
		t.Fatal("early launch", err)
	}
	w.flight = wlLink
	if rec := wlRequest(w, "subscribe", wlSite, wlBody); rec.Code != 410 {
		t.Fatal("open after launch")
	}
	m.err = errors.New("sensitive provider response")
	if err := w.launch(t.Context()); err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("unreported or leaked error")
	}
	m.err = nil
	if err := w.launch(t.Context()); err != nil || m.launches != 1 || m.link != wlLink {
		t.Fatal("repeated or missing delivery", err)
	}
	now = store.WaitlistEnd()
	w.mail = nil
	if err := w.purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM ryft_waitlist.entries").Scan(&n); err != nil || n != 0 {
		t.Fatal("purge", err)
	}
}

func TestWaitlistFailureAndRetry(t *testing.T) {
	now := store.WaitlistEnd().Add(-48 * time.Hour)
	m := &wlMail{err: errors.New("private upstream error")}
	var logs strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	w := &waitlist{log: logger, st: store.New(testPool(t)), mail: m, now: func() time.Time { return now }}
	start := time.Now()
	rec := wlRequest(w, "subscribe", wlSite, wlBody)
	if time.Since(start) < 1500*time.Millisecond {
		t.Fatal("unmasked confirmation failure")
	}
	if !strings.Contains(logs.String(), "waitlist confirmation submission unconfirmed") {
		t.Fatal("missing delivery warning")
	}
	for _, s := range []string{"private upstream error", "example.invalid", m.confirm, m.remove} {
		if strings.Contains(logs.String(), s) {
			t.Fatal("sensitive delivery log")
		}
	}
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "24 Stunden und 15 Minuten") || strings.Contains(rec.Body.String(), "private") {
		t.Fatal("missing recovery guidance or leaked error")
	}
	result := rec.Body.String()
	start = time.Now()
	m.err = nil
	if rec = wlRequest(w, "subscribe", wlSite, wlBody); rec.Code != 200 || rec.Body.String() != result || m.confirmations != 1 {
		t.Fatal("resent before expiry")
	}
	if time.Since(start) < 1500*time.Millisecond {
		t.Fatal("unmasked duplicate")
	}
	now = now.Add(24*time.Hour + 15*time.Minute)
	if err := w.purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec = wlRequest(w, "subscribe", wlSite, wlBody); rec.Code != 200 || rec.Body.String() != result || m.confirmations != 2 {
		t.Fatal("fresh request unavailable")
	}
	if rec = wlRequest(w, "confirm", wlAPI, "token="+m.confirm); rec.Code != 200 {
		t.Fatal("confirmation failed")
	}
	// Invalid input is rejected locally, before transport construction.
	m.err = (&waitlistmail.Client{}).Launch(t.Context(), "", "de", "")
	w.flight = wlLink
	if err := w.launch(t.Context()); err == nil || m.launches != 1 {
		t.Fatal("missing launch failure")
	}
	m.err = nil
	if err := w.launch(t.Context()); err != nil || m.launches != 1 {
		t.Fatal("immediate retry", err)
	}
	now = now.Add(time.Hour)
	if err := w.launch(t.Context()); err != nil || m.launches != 2 {
		t.Fatal("missing retry", err)
	}
	if err := w.launch(t.Context()); err != nil || m.launches != 2 {
		t.Fatal("replayed success", err)
	}
}

func TestWaitlistDeadline(t *testing.T) {
	now := store.WaitlistEnd().Add(-time.Second)
	w := &waitlist{now: func() time.Time { return now }}
	ctx, cancel := w.mailContext(t.Context())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > time.Second || ctx.Err() != nil {
		t.Fatal("mail context not bounded by cutoff")
	}
	now = store.WaitlistEnd()
	late, stop := w.mailContext(t.Context())
	defer stop()
	if late.Err() == nil {
		t.Fatal("mail context still live at cutoff")
	}
}

func TestWaitlistTickGates(t *testing.T) {
	for _, mode := range []string{"", "off", "cleanup", "collect", "launch"} {
		w := loadWaitlist(nil, func(k string) string {
			if k == "WAITLIST_MODE" {
				return mode
			}
			return ""
		}, quietHandler().log)
		var purge, launch bool
		for _, step := range (tickSteps{waitlist: w}).ticks() {
			switch step.Name {
			case "waitlist purge":
				purge = true
			case "waitlist launch":
				launch = true
			}
		}
		if !purge || launch {
			t.Fatalf("mode %q, purge=%v launch=%v", mode, purge, launch)
		}
	}
}

func TestWaitlistOffRetainsWithdrawalAndPurge(t *testing.T) {
	pool := testPool(t)
	st := store.New(dupRolePool(t, pool, "ryft_api"))
	for _, mode := range []string{"", "off"} {
		w := loadWaitlist(st, func(k string) string {
			if k == "WAITLIST_MODE" {
				return mode
			}
			return ""
		}, quietHandler().log)
		if w == nil {
			t.Fatal("withdrawal disabled")
		}
		now := store.WaitlistEnd().Add(-48 * time.Hour)
		w.now = func() time.Time { return now }
		if rec := wlRequest(w, "subscribe", wlSite, wlBody); rec.Code != 404 {
			t.Fatal("signup exposed")
		}
		if rec := wlRequest(w, "confirm?lang=de", "", ""); rec.Code != 404 {
			t.Fatal("confirmation exposed")
		}
		if rec := wlRequest(w, "remove?lang=de", "", ""); rec.Code != 200 {
			t.Fatal("removal unavailable")
		}
		token := make([]byte, 32)
		e := store.WaitlistEntry{Address: "off@example.invalid", Locale: "en", Notice: "wl-2026-12-21", Confirm: sha256.Sum256([]byte("confirmation")), Remove: sha256.Sum256(token)}
		if ok, err := st.JoinWaitlist(t.Context(), e, now); err != nil || !ok {
			t.Fatal("seed", err)
		}
		if ok, err := st.ConfirmWaitlist(t.Context(), e.Confirm, now); err != nil || !ok {
			t.Fatal("confirm", err)
		}
		if rec := wlRequest(w, "remove?lang=de", wlAPI, "token="+base64.RawURLEncoding.EncodeToString(token)); rec.Code != 200 {
			t.Fatal("withdrawal blocked")
		}
		if ok, err := st.JoinWaitlist(t.Context(), e, now); err != nil || !ok {
			t.Fatal("not withdrawn", err)
		}
		now = now.Add(24 * time.Hour)
		if err := w.purge(t.Context()); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM ryft_waitlist.entries").Scan(&n); err != nil || n != 0 {
			t.Fatal("cleanup failed", err)
		}
	}
}
