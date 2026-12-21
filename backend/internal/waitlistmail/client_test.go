package waitlistmail

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const (
	tenant  = "11111111-1111-1111-1111-111111111111"
	appID   = "22222222-2222-2222-2222-222222222222"
	sender  = "aBcd1234-5678-90ab-cdef-0123456789AB"
	address = "preview@example.invalid"
	flight  = "https://testflight.apple.com/join/Example1"
	login   = "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/token"
	graph   = "https://graph.microsoft.com/v1.0/users/" + sender + "/sendMail"
	grant   = `{"token_type":"Bearer","access_token":"synthetic","expires_in":3600}`
)

var confirm = strings.Repeat("A", 43)
var remove = strings.Repeat("B", 42) + "Q"

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	return f(r)
}

func fakeClient(t *testing.T, f transport) *Client {
	t.Helper()
	c, err := New(tenant, appID, "fake+&=", sender)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = f
	return c
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestDelivery(t *testing.T) {
	for _, lang := range []string{"en", "de"} {
		t.Run(lang, func(t *testing.T) {
			var logins, sends int
			c := fakeClient(t, func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.RawQuery != "" {
					t.Fatal("expected POST without query")
				}
				switch r.URL.String() {
				case login:
					logins++
					want := url.Values{
						"client_id": {appID}, "client_secret": {"fake+&="},
						"scope": {"https://graph.microsoft.com/.default"}, "grant_type": {"client_credentials"},
					}
					if r.Header.Get("Authorization") != "" || r.ParseForm() != nil || !reflect.DeepEqual(r.PostForm, want) {
						t.Fatal("incorrect client credentials request")
					}
					return response(http.StatusOK, grant), nil
				case graph:
					sends++
					if r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Content-Type") != "application/json" {
						t.Fatal("incorrect Graph headers")
					}
					var envelope struct {
						SaveToSentItems *bool
						Message         struct {
							Subject      string
							Body         struct{ ContentType, Content string }
							ToRecipients []struct{ EmailAddress struct{ Address string } }
						}
					}
					d := json.NewDecoder(r.Body)
					d.DisallowUnknownFields()
					if d.Decode(&envelope) != nil || envelope.SaveToSentItems == nil || *envelope.SaveToSentItems {
						t.Fatal("unexpected fields or saved sent mail")
					}
					m := envelope.Message
					if len(m.ToRecipients) != 1 || m.ToRecipients[0].EmailAddress.Address != address || m.Body.ContentType != "HTML" {
						t.Fatal("expected HTML for one recipient")
					}
					body := m.Body.Content
					for _, s := range []string{`lang="` + lang + `"`, "<h1", "RYFT", m.Subject} {
						if s == "" || !strings.Contains(body, s) {
							t.Fatal("missing localized content")
						}
					}
					for _, s := range []string{"<img", "<script", "<form", "src=", "url(", address, "?token"} {
						if strings.Contains(body, s) {
							t.Fatal("unexpected content")
						}
					}
					if sends == 1 {
						checkLinks(t, body, "https://api.ryftlab.de/waitlist/confirm?lang="+lang+"#"+confirm, "https://api.ryftlab.de/waitlist/remove?lang="+lang+"#"+remove)
						if !strings.Contains(body, map[string]string{"en": "24 hours", "de": "24 Stunden"}[lang]) {
							t.Fatal("missing expiry")
						}
					} else {
						checkLinks(t, body, flight)
						if !strings.Contains(body, map[string]string{"en": "Open in TestFlight", "de": "In TestFlight öffnen"}[lang]) {
							t.Fatal("missing launch action")
						}
					}
					return response(http.StatusAccepted, ""), nil
				default:
					t.Fatal("unexpected destination")
					return nil, nil
				}
			})
			if err := c.Confirmation(t.Context(), address, lang, confirm, remove); err != nil {
				t.Fatal(err)
			}
			if err := c.Launch(t.Context(), address, lang, flight); err != nil {
				t.Fatal(err)
			}
			if logins != 1 || sends != 2 {
				t.Fatal("expected one cached grant and two submissions")
			}
		})
	}
}

func checkLinks(t *testing.T, body string, urls ...string) {
	t.Helper()
	if strings.Count(body, "href=") != len(urls) {
		t.Fatal("unexpected link count")
	}
	for _, u := range urls {
		if !strings.Contains(body, `href="`+u+`"`) {
			t.Fatal("missing action link")
		}
	}
}

func TestInvalidSenderObjectID(t *testing.T) {
	const directory = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	const application = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	for _, id := range []string{
		"", address, "00000000-0000-0000-0000-000000000000",
		strings.ToUpper(directory), strings.ToUpper(application),
		" " + sender, sender + "\n", "{" + sender + "}", strings.ReplaceAll(sender, "-", ""),
		sender + "/../me", sender + "%2F", sender + "?x", sender + "#x", "g" + sender[1:],
	} {
		c, err := New(directory, application, "synthetic", id)
		if c != nil || err == nil || err.Error() != "waitlistmail: invalid configuration" {
			t.Fatal("expected opaque sender configuration failure")
		}
	}
}

func TestInvalidInputNeverLeavesProcess(t *testing.T) {
	for _, args := range [][3]string{{"common", appID, "x"}, {tenant + "/../", appID, "x"}, {tenant, "", "x"}, {tenant, appID, "  "}} {
		if _, err := New(args[0], args[1], args[2], sender); err == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
	c := fakeClient(t, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected network request"); return nil, nil })
	for _, a := range []string{"", "x", address + "\r\nBcc: " + address, address + "," + address, "Name <" + address + ">", " " + address, address + " (name)"} {
		if c.Launch(t.Context(), a, "en", flight) == nil {
			t.Fatal("accepted invalid recipient")
		}
	}
	for _, u := range []string{"", flight + "?tracking", flight + "#fragment", flight + "/..", "https://testflight.apple.com@evil.invalid/join/Example1", "http://testflight.apple.com/join/Example1"} {
		if c.Launch(t.Context(), address, "en", u) == nil {
			t.Fatal("accepted invalid link")
		}
	}
	for _, tok := range []string{"", confirm, remove + "?q", remove + "#", "bad"} {
		if c.Confirmation(t.Context(), address, "de", confirm, tok) == nil {
			t.Fatal("accepted invalid tokens")
		}
	}
	if c.Confirmation(t.Context(), address, "fr", confirm, remove) == nil {
		t.Fatal("accepted invalid language")
	}
}

func TestFailureIsOpaqueAndNeverReplayed(t *testing.T) {
	for _, stage := range []string{login, graph} {
		for _, code := range []int{0, 200, 307, 401, 429, 500} {
			var calls int
			c := fakeClient(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() == login && stage == graph {
					return response(http.StatusOK, grant), nil
				}
				if r.URL.String() != stage {
					t.Fatal("followed redirect or sent without grant")
				}
				if code == 0 {
					return nil, errors.New(address)
				}
				res := response(code, address)
				res.Header.Set("Location", "https://other.invalid/")
				return res, nil
			})
			err := c.Launch(t.Context(), address, "en", flight)
			if Retryable(err) != (stage == login) {
				t.Fatal("wrong submission boundary")
			}
			if err == nil || strings.Contains(err.Error(), address) || strings.Contains(err.Error(), sender) || errors.Unwrap(err) != nil {
				t.Fatal("expected sanitized failure")
			}
			if calls != map[string]int{login: 1, graph: 2}[stage] {
				t.Fatal("replayed request")
			}
		}
	}
}

func TestPlainAlternative(t *testing.T) {
	for _, lang := range []string{"en", "de"} {
		for _, msg := range []letter{
			{copyText: confirmation[lang], Lang: lang, ActionURL: "https://example.invalid/confirm", RemoveURL: "https://example.invalid/remove"},
			{copyText: launch[lang], Lang: lang, ActionURL: flight},
		} {
			kind, html := msg.body()
			plain := msg.plain()
			if kind != "HTML" || strings.ContainsAny(plain, "<>") {
				t.Fatal("incorrect body format")
			}
			for _, s := range []string{"RYFT", msg.Subject, msg.Intro, msg.Action, msg.ActionURL, msg.Note, msg.Remove, msg.RemoveURL,
				"RYFT Lab UG (haftungsbeschränkt)", "Feldwieser Straße 52, 83236 Übersee",
				map[string]string{"de": "Geschäftsführer Tim Krebs", "en": "Managing director Tim Krebs"}[lang],
				"Amtsgericht Traunstein · HRB 36005", "support@ryftlab.de"} {
				if !strings.Contains(plain, s) || !strings.Contains(html, s) {
					t.Fatal("inconsistent alternatives")
				}
			}
		}
	}
}

func TestInvalidGrantStopsBeforeGraph(t *testing.T) {
	for _, body := range []string{
		grant + " trailing",
		strings.Replace(grant, "Bearer", "Basic", 1),
		strings.Replace(grant, "3600", "0", 1),
		strings.Replace(grant, "synthetic", "", 1),
		strings.Replace(grant, "synthetic", `bad\r\nvalue`, 1),
		strings.Replace(grant, "synthetic", strings.Repeat("x", 65536), 1),
	} {
		c := fakeClient(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != login {
				t.Fatal("unexpected submission")
			}
			return response(http.StatusOK, body), nil
		})
		if !errors.Is(c.Launch(t.Context(), address, "de", flight), errAuth) {
			t.Fatal("expected opaque authorization error")
		}
	}
}

func TestUnauthorizedRefreshesOnlyForNextMessage(t *testing.T) {
	var grants, sends int
	c := fakeClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == login {
			grants++
			return response(http.StatusOK, grant), nil
		}
		sends++
		if sends == 1 {
			return response(http.StatusUnauthorized, ""), nil
		}
		return response(http.StatusAccepted, ""), nil
	})
	if c.Launch(t.Context(), address, "de", flight) == nil || sends != 1 || grants != 1 {
		t.Fatal("refusal must not cause retry")
	}
	if c.Launch(t.Context(), "second@example.invalid", "en", flight) != nil || sends != 2 || grants != 2 {
		t.Fatal("expected fresh grant")
	}
}

func TestCutoffDuringAuthorization(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := fakeClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != login {
			t.Fatal("attempted submission after cutoff")
		}
		cancel()
		return response(http.StatusOK, grant), nil
	})
	if !Retryable(c.Launch(ctx, address, "en", flight)) {
		t.Fatal("no submission was attempted")
	}
	if !Retryable(c.Confirmation(ctx, address, "de", confirm, remove)) {
		t.Fatal("cancelled context with cached grant")
	}
	for _, err := range []error{nil, errors.New("waitlistmail: authorization failed"), context.DeadlineExceeded, errSend, errors.Join(errAuth, errSend)} {
		if Retryable(err) {
			t.Fatal("unknown or ambiguous outcome marked retryable")
		}
	}
}
