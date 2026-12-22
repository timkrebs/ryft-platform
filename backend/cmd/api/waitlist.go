package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/waitlistmail"
)

type listMailer interface {
	Confirmation(context.Context, string, string, string, string) error
	Launch(context.Context, string, string, string) error
}

type waitlist struct {
	log    *slog.Logger
	st     *store.Store
	mail   listMailer // nil in cleanup
	flight string     // only in launch
	now    func() time.Time
}

var flightLink = regexp.MustCompile(`^https://testflight\.apple\.com/join/[A-Za-z0-9]{1,64}$`)

// Configuration failures close admission and delivery without taking down the
// existing API. Keep withdrawal and retention working during a mail outage.
func loadWaitlist(st *store.Store, get func(string) string, log *slog.Logger) *waitlist {
	mode := get("WAITLIST_MODE")
	w := &waitlist{st: st, log: log, now: time.Now}
	if mode != "collect" && mode != "launch" {
		return w
	}
	client, err := waitlistmail.New(
		get("WAITLIST_TENANT_ID"), get("WAITLIST_CLIENT_ID"),
		get("WAITLIST_CLIENT_SECRET"), get("WAITLIST_SENDER_OBJECT_ID"),
	)
	if err != nil {
		return w
	}
	if mode == "launch" {
		link := get("WAITLIST_TESTFLIGHT_URL")
		if !flightLink.MatchString(link) {
			return w
		}
		w.flight = link
	}
	w.mail = client
	return w
}

// Use remaining time on the campaign clock so tests need no wall-clock dates.
// OAuth and the submission share this deadline.
func (w *waitlist) mailContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(min(8*time.Second, store.WaitlistEnd().Sub(w.now())))
	// Leave time to record a definite failure before the tick expires.
	if end, ok := ctx.Deadline(); ok && end.Add(-time.Second).Before(deadline) {
		deadline = end.Add(-time.Second)
	}
	return context.WithDeadline(ctx, deadline)
}

func (w *waitlist) purge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, dbStepBudget)
	defer cancel()
	if err := w.st.PurgeWaitlist(ctx, w.now()); err != nil {
		return errors.New("waitlist purge failed")
	}
	return nil
}

func (w *waitlist) launch(ctx context.Context) error {
	if w.flight == "" || w.mail == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for range 12 {
		if time.Until(deadline) < 3*time.Second || !w.now().Before(store.WaitlistEnd()) {
			break
		}
		address, err := w.st.ClaimWaitlist(ctx, w.now())
		if errors.Is(err, store.ErrWaitlistBusy) {
			break
		}
		if err != nil {
			return errors.New("waitlist reservation failed")
		}
		if address == "" {
			break
		}
		var sendErr error
		err = w.st.DispatchWaitlist(ctx, address, w.now, func(to, locale string) bool {
			sendCtx, stop := w.mailContext(ctx)
			defer stop()
			if sendCtx.Err() != nil {
				return true
			}
			sendErr = w.mail.Launch(sendCtx, to, locale, w.flight)
			return waitlistmail.Retryable(sendErr)
		})
		if err != nil {
			return errors.New("waitlist dispatch state uncertain")
		}
		if sendErr != nil {
			return errors.New("waitlist launch submission failed")
		}
	}
	return nil
}

func (w *waitlist) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, "/waitlist/")
	lang := "en"
	if action != "subscribe" {
		switch r.URL.RawQuery {
		case "lang=de":
			lang = "de"
		case "lang=en", "":
		default:
			listPage(out, lang, "invalid", 400)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			listPage(out, lang, action, 200)
			return
		}
	} else if r.URL.RawQuery != "" {
		listPage(out, lang, "invalid", 400)
		return
	}
	origin := "https://api.ryftlab.de"
	if action == "subscribe" {
		origin = "https://ryftlab.de"
	}
	if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != origin {
		listPage(out, lang, "invalid", 403)
		return
	}
	fields, ok := waitlistForm(out, r)
	if !ok {
		listPage(out, lang, "invalid", 400)
		return
	}
	if action == "subscribe" {
		w.subscribe(out, r, fields)
		return
	}
	token := fields.Get("token")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if len(fields) != 1 || len(token) != 43 || err != nil || len(raw) != 32 {
		listPage(out, lang, "invalid", 400)
		return
	}
	digest := sha256.Sum256(raw)
	result := "removed"
	if action == "remove" {
		err = w.st.RemoveWaitlist(r.Context(), digest)
	} else {
		if w.mail == nil {
			listPage(out, lang, "closed", 410)
			return
		}
		ok, err = w.st.ConfirmWaitlist(r.Context(), digest, w.now())
		if err == nil && !ok {
			listPage(out, lang, "expired", 410)
			return
		}
		result = "confirmed"
	}
	if err != nil {
		listPage(out, lang, "retry", 503)
		return
	}
	listPage(out, lang, result, 200)
}

func waitlistForm(out http.ResponseWriter, r *http.Request) (url.Values, bool) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || len(r.Header.Values("Content-Type")) != 1 {
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(out, r.Body, 2048))
	if err != nil {
		return nil, false
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, false
	}
	for _, vs := range values {
		if len(vs) != 1 {
			return nil, false
		}
	}
	return values, true
}

var domainLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func listAddress(address string) bool {
	if len(address) > 254 || strings.ContainsAny(address, "\r\n") {
		return false
	}
	a, err := mail.ParseAddress(address)
	if err != nil || a.Name != "" || a.Address != address {
		return false
	}
	local, domain, _ := strings.Cut(address, "@")
	if len(local) > 64 || !strings.Contains(domain, ".") {
		return false
	}
	for _, r := range local {
		if r > 127 {
			return false
		}
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (w *waitlist) subscribe(out http.ResponseWriter, r *http.Request, f url.Values) {
	lang := f.Get("locale")
	if lang != "de" && lang != "en" {
		listPage(out, "en", "invalid", 400)
		return
	}
	address := f.Get("email")
	validFields := len(f) == 3 || len(f) == 4 && f.Has("website")
	if !validFields || !listAddress(address) || f.Get("notice") != "wl-2026-12-21" {
		listPage(out, lang, "invalid", 400)
		return
	}
	now := w.now()
	if w.mail == nil || w.flight != "" || !now.Before(store.WaitlistEnd()) {
		listPage(out, lang, "closed", 410)
		return
	}
	// Mask the usual difference between local duplicate checks and an
	// HTTPS submission. No database connection is held while waiting.
	started := time.Now()
	accepted := func() {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(1500*time.Millisecond - time.Since(started)):
			listPage(out, lang, "check", 200)
		}
	}
	if f.Get("website") != "" {
		accepted()
		return
	}

	var confirm, remove [32]byte
	_, _ = rand.Read(confirm[:])
	_, _ = rand.Read(remove[:])
	e := store.WaitlistEntry{
		Address: strings.ToLower(address), Locale: lang, Notice: f.Get("notice"),
		Confirm: sha256.Sum256(confirm[:]), Remove: sha256.Sum256(remove[:]),
	}
	joined, err := w.st.JoinWaitlist(r.Context(), e, now)
	if errors.Is(err, store.ErrWaitlistBusy) {
		out.Header().Set("Retry-After", "60")
		listPage(out, lang, "retry", 429)
		return
	}
	if err != nil {
		listPage(out, lang, "retry", 503)
		return
	}
	if joined {
		ctx, cancel := w.mailContext(r.Context())
		defer cancel()
		encode := base64.RawURLEncoding.EncodeToString
		if ctx.Err() != nil || w.mail.Confirmation(ctx, e.Address, lang, encode(confirm[:]), encode(remove[:])) != nil {
			w.log.Warn("waitlist confirmation submission unconfirmed")
		}
	}
	accepted()
}
