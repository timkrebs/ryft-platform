package notify

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/model"
)

// expiringAPNs is APNs answering every device's first alert with
// ExpiredProviderToken, after running during(token) — the moment the request is
// in flight. Silent pushes are accepted.
type expiringAPNs struct {
	mu     sync.Mutex
	alerts map[string][][]byte // alert request bodies per device token
	during func(token string)
}

func newExpiringAPNs(t *testing.T, during func(string)) (*expiringAPNs, *apns.Client) {
	t.Helper()
	f := &expiringAPNs{alerts: map[string][][]byte{}, during: during}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		if r.Header.Get("apns-push-type") != apns.PushAlert {
			w.WriteHeader(http.StatusOK)
			return
		}
		token := strings.TrimPrefix(r.URL.Path, "/3/device/")
		f.mu.Lock()
		f.alerts[token] = append(f.alerts[token], payload)
		first := len(f.alerts[token]) == 1
		f.mu.Unlock()
		if !first {
			w.WriteHeader(http.StatusOK)
			return
		}
		f.during(token)
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"reason":"ExpiredProviderToken"}`)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	c, err := apns.New(apns.Config{KeyID: "ABCDE12345", TeamID: "TEAMID1234", Topic: "dev.timkrebs.ryft",
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		URLs:       map[string]string{apns.Sandbox: srv.URL, apns.Production: srv.URL}}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *expiringAPNs) payloads(token string) [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.alerts[token]
}

// D327: another account signs in on an install while its alert is in flight and
// APNs answers ExpiredProviderToken. The client renews the provider token, but
// reads the binding again first: the old account's alert is never resubmitted
// to that install. The other install gets its alert after the renewal.
func TestExpiredProviderTokenResendRechecksTheBinding(t *testing.T) {
	s, st, _ := service(time.Date(2026, 10, 19, 7, 30, 0, 0, berlin), model.NotificationPrefs{})
	f, c := newExpiringAPNs(t, func(token string) {
		if token == "aaaa" {
			st.move("aaaa")
		}
	})
	s.apns = c
	const day = "2026-10-19"
	ev := morningEvent(day)
	ev.Scored.UserID = st.recipient.ID
	if err := s.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if n := len(f.payloads("aaaa")); n != 1 {
		t.Fatalf("the alert went %d times to the install handed off during the first request, want 1 (no resend)", n)
	}
	retried := f.payloads("bbbb")
	if n := len(retried); n != 2 {
		t.Fatalf("the other install's alert is resent after the renewal: %d requests, want 2", n)
	}
	if !bytes.Equal(retried[0], retried[1]) {
		t.Error("the resend changed the APNs payload")
	}
	assertPushAccount(t, retried[1], st.recipient.ID, map[string]string{
		"category": model.NotifyMorningScore, "day": day, "url": site + "/day/" + day})
	if got := st.claims[key(day, model.NotifyMorningScore)]; got != 1 {
		t.Fatalf("one device took the alert: claims %v", st.claims)
	}
}

// A binding that cannot be read before the resend is not resent to either: the
// event fails, its claim is released for the broker's retry.
func TestExpiredProviderTokenResendSkipsAnUnreadableBinding(t *testing.T) {
	s, st, _ := service(time.Date(2026, 10, 19, 7, 30, 0, 0, berlin), model.NotificationPrefs{})
	st.recipient.Tokens = tokens[:1]
	f, c := newExpiringAPNs(t, func(string) {
		st.mu.Lock()
		st.checkErr = errors.New("db down")
		st.mu.Unlock()
	})
	s.apns = c
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err == nil {
		t.Fatal("an unreadable binding before the resend fails the event for a retry")
	}
	if n := len(f.payloads("aaaa")); n != 1 {
		t.Fatalf("the alert went %d times, want 1 (no resend)", n)
	}
	if _, ok := st.held()[key("2026-10-19", model.NotifyMorningScore)]; ok {
		t.Fatalf("the claim is given back: %v", st.claims)
	}
}

func TestExpiredProviderTokenResendHonorsPushKillSwitch(t *testing.T) {
	s, st, ap := service(time.Date(2026, 10, 19, 7, 30, 0, 0, berlin), model.NotificationPrefs{})
	s.apns = &expiringSender{fakeAPNs: ap, during: func() {
		st.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
	}}
	if err := s.Handle(t.Context(), morningEvent("2026-10-19")); err != nil {
		t.Fatal(err)
	}
	if ap.count(apns.PushAlert) != 1 {
		t.Fatal("APNs received a resend or a second device request after the switch was turned off")
	}
	if _, ok := st.claims[key("2026-10-19", model.NotifyMorningScore)]; ok {
		t.Fatalf("the suppressed alert kept a claim: %v", st.claims)
	}
}

func TestExpiredProviderTokenResendTakesAFreshHold(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handoff bool
		want    []string
	}{
		{"binding still current", false, []string{
			"slot",
			"hold aaaa", "send aaaa", "release aaaa",
			"hold aaaa", "send aaaa", "release aaaa", "delivered aaaa",
			"slot release",
		}},
		{"handoff between attempts", true, []string{
			"slot",
			"hold aaaa", "send aaaa", "release aaaa", "binding failed aaaa",
			"slot release",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const day = "2026-10-19"
			s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
			f := &recordingBindingStore{fakeStore: st}
			if tc.handoff {
				f.onBindingRelease = st.move
			}
			s.St = f
			s.apns = &expiringSender{fakeAPNs: ap}
			ap.onSend = func(n apns.Notification) { f.trace = append(f.trace, "send "+n.Token) }
			r := st.recipient
			r.Tokens = tokens[:1]
			_, err, _ := s.sendAll(t.Context(), &r, model.NotifyMorningScore, apns.PushAlert, false, time.Time{}, nil, func(string) ([]byte, string, time.Time) {
				m := Morning(day, 82, nil, "balanced", berlin, "en", false)
				return m.Payload(), "", m.Expiration()
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(f.trace, tc.want) {
				t.Fatalf("resend trace = %v, want %v", f.trace, tc.want)
			}
		})
	}
}
