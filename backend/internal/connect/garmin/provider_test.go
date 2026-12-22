package garmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/providertest"
	"github.com/timkrebs/ryft/internal/model"
)

func serverConfig(t *testing.T, h http.HandlerFunc) Config {
	t.Helper()
	srv := providertest.Server(t, h)
	return Config{
		ClientID: "app", ClientSecret: "private-client", Client: srv.Client(),
		AuthorizeURL: srv.URL + "/authorize", TokenURL: srv.URL + "/token",
		UserIDURL: srv.URL + "/identity", PermissionsURL: srv.URL + "/permissions", RegistrationURL: srv.URL + "/registration",
	}
}

const fullToken = `{"access_token":"first","refresh_token":"original","expires_in":86400,"token_type":"Bearer","refresh_token_expires_in":7776000,"scope":"ignored","jti":"ignored"}`
const identity = `{"userId":"synthetic"}`
const granted = `{"permissions":["HEALTH_EXPORT","ACTIVITY_EXPORT"]}`

func TestProviderContract(t *testing.T) {
	var deletes atomic.Int32
	cfg := serverConfig(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Error("unexpected query")
		}
		switch r.URL.Path {
		case "/token":
			id, secret, ok := r.BasicAuth()
			if r.Method != http.MethodPost || !ok || id != "app" || secret != "private-client" || r.ParseForm() != nil || r.PostForm.Has("client_id") || r.PostForm.Has("client_secret") {
				t.Error("missing client authentication")
			}
			switch r.PostFormValue("grant_type") {
			case "authorization_code":
				if r.PostFormValue("code") != "accepted" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":"invalid_grant"}`)
					return
				}
				if !regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`).MatchString(r.PostFormValue("code_verifier")) || !strings.HasSuffix(r.PostFormValue("redirect_uri"), "/callback") {
					t.Error("missing exchange parameters")
				}
				fmt.Fprint(w, fullToken)
			case "refresh_token":
				if r.PostFormValue("refresh_token") != "original" {
					t.Error("wrong refresh token")
				}
				fmt.Fprint(w, `{"access_token":"second","refresh_token":"rotated","expires_in":86400}`)
			default:
				t.Error("wrong grant type")
			}
		case "/identity", "/permissions":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer first" {
				t.Error("missing bearer")
			}
			if r.URL.Path == "/identity" {
				fmt.Fprint(w, identity)
			} else {
				fmt.Fprint(w, granted)
			}
		case "/registration":
			if r.Method != http.MethodDelete || r.Header.Get("Authorization") != "Bearer second" {
				t.Error("wrong deregistration")
			}
			if deletes.Add(1) > 1 {
				w.WriteHeader(http.StatusForbidden)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			t.Error("unexpected endpoint")
		}
	})
	redirect := cfg.AuthorizeURL + "/callback"
	cfg.AuthorizeURL += "?scope=ignored&extra=ignored"
	providertest.Run(t, New(cfg), redirect, func(u *url.URL) string {
		q := u.Query()
		if len(q) != 6 || q.Get("client_id") != "app" || q.Get("response_type") != "code" || q.Get("redirect_uri") != redirect || q.Has("scope") || q.Has("client_secret") {
			t.Fatal("wrong authorization parameters")
		}
		return "accepted"
	}, []byte(`{"permissions":["HEALTH_EXPORT"]}`))
}

func TestRefreshDueAndRotation(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	cfg := serverConfig(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/identity":
			fmt.Fprint(w, identity)
		case "/permissions":
			fmt.Fprint(w, granted)
		default:
			switch r.PostFormValue("refresh_token") {
			case "":
				fmt.Fprint(w, fullToken)
			case "missing":
				fmt.Fprint(w, `{"access_token":"second","expires_in":86400}`)
			default:
				fmt.Fprintf(w, `{"access_token":"second","refresh_token":"replacement","expires_in":86400,"refresh_token_expires_in":%s}`, r.PostFormValue("refresh_token"))
			}
		}
	})
	cfg.Now = func() time.Time { return now }
	p := New(cfg)
	g, err := p.Exchange(t.Context(), "accepted", "v", "redirect")
	if err != nil || !g.AccessExpires.Equal(now.Add(day)) || !g.RefreshDue.Equal(now.Add(7*day)) || g.ProviderUserID != "synthetic" {
		t.Fatal("unexpected initial grant")
	}
	now = g.RefreshDue
	for _, tc := range []struct{ life, want time.Duration }{{90 * day, 7 * day}, {32 * day, 2 * day}, {30 * day, time.Hour}, {day, time.Hour}} {
		g, err := p.Refresh(t.Context(), fmt.Sprint(int64(tc.life/time.Second)))
		if err != nil || g.Refresh != "replacement" || !g.RefreshDue.Equal(now.Add(tc.want)) {
			t.Errorf("wrong rotation at lifetime %s", tc.life)
		}
	}
	if _, err := p.Refresh(t.Context(), "missing"); err == nil {
		t.Fatal("accepted missing rotation")
	}
}

func TestProviderFailures(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body       string
		token, del error
	}{
		{400, `{"error":"invalid_grant"}`, connect.ErrInvalidGrant, nil},
		{401, `{"error":"invalid_grant"}`, connect.ErrInvalidGrant, connect.ErrInvalidGrant},
		{401, `{"error":"invalid_client"}`, nil, connect.ErrInvalidGrant},
		{400, `{"error":"access_denied"}`, connect.ErrDenied, nil},
		{403, "", nil, connect.ErrGone}, {404, "", nil, nil}, {410, "", nil, nil},
		{503, `{"error":"invalid_grant"}`, nil, nil},
	} {
		cfg := serverConfig(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) })
		p := New(cfg)
		_, err := p.Exchange(t.Context(), "code", "v", "redirect")
		check := func(err, want error) {
			t.Helper()
			if err == nil || (want != nil && !errors.Is(err, want)) || (want == nil && (errors.Is(err, connect.ErrInvalidGrant) || errors.Is(err, connect.ErrGone) || errors.Is(err, connect.ErrDenied))) {
				t.Fatalf("incorrect mapping for %d", tc.status)
			}
		}
		check(err, tc.token)
		check(p.Deregister(t.Context(), connect.Grant{Access: "test"}), tc.del)
	}
}

func TestAnswerLimits(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"/token", fullToken + strings.Repeat(" ", 65536)},
		{"/identity", identity + strings.Repeat(" ", 65536)},
		{"/permissions", granted + strings.Repeat(" ", 65536)},
		{"/identity", `{"userId":""}`}, {"/identity", `{"userId":"` + strings.Repeat("a", 129) + `"}`},
		{"/identity", `{"userId":"` + string([]byte{0xff}) + `"}`}, {"/identity", `{"userId":"\u0000"}`},
		{"/permissions", `{}`}, {"/permissions", `{"permissions":null}`},
		{"/permissions", `{"permissions":[` + strings.Repeat(`"p",`, model.MaxProviderPermissions) + `"p"]}`},
	} {
		cfg := serverConfig(t, func(w http.ResponseWriter, r *http.Request) {
			answer := map[string]string{"/identity": identity, "/permissions": granted, "/token": fullToken}[r.URL.Path]
			if r.URL.Path == tc.path {
				answer = tc.body
			}
			io.WriteString(w, answer)
		})
		if _, err := New(cfg).Exchange(t.Context(), "accepted", "v", "redirect"); err == nil {
			t.Errorf("invalid answer accepted at %s", tc.path)
		}
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("private-code private-verifier private-client private-id private-token")
}

func TestExchangeErrorRedacted(t *testing.T) {
	cfg := Config{ClientID: "private-id", ClientSecret: "private-client",
		TokenURL: "https://provider.invalid/?q=private-query", Client: &http.Client{Transport: failingTransport{}}}
	_, err := New(cfg).Exchange(t.Context(), "private-code", "private-verifier", "redirect")
	if err == nil || strings.Contains(err.Error(), "private-") {
		t.Fatal("exchange exposed request details or succeeded")
	}
}

func TestNoticesAndCoverage(t *testing.T) {
	p := New(Config{})
	if p.Name() != "garmin" || p.DisplayName() != "Garmin" || p.History() != model.ConnectionHistoryNone || !slices.IsSorted(p.Provides()) || !slices.Equal(p.Required(), []string{"HEALTH_EXPORT"}) {
		t.Fatal("provider metadata")
	}
	for _, k := range []string{model.KindHRV, model.KindSleep, model.KindWorkout, model.KindSteps, model.KindEnergy, model.KindHR} {
		if !slices.Contains(p.Provides(), k) || p.Covers(k, nil) || !p.Covers(k, []string{"HEALTH_EXPORT", "ACTIVITY_EXPORT", "WORKOUT_IMPORT", "UNKNOWN_NAME"}) || p.Covers(k, []string{health}) == (k == model.KindWorkout) || p.Covers(k, []string{"ACTIVITY_EXPORT"}) != (k == model.KindWorkout) {
			t.Errorf("wrong coverage for %s", k)
		}
	}
	if p.MaxPushBytes() != connect.MaxPushBytes || !errors.Is(p.VerifyPush(nil, nil, time.Time{}), connect.ErrUnverified) {
		t.Fatal("generic hook enabled")
	}
	if _, err := p.SplitPush(nil); !errors.Is(err, connect.ErrBadPush) {
		t.Fatal("generic push accepted")
	}
	if _, err := p.ParseRecord("sleep", nil); !errors.Is(err, connect.ErrBadRecord) {
		t.Fatal("data mapping enabled")
	}
	a, err := PermissionsItem([]byte(`{"userId":"one","summaryId":"first","permissions":[],"changeTimeInSeconds":10}`))
	b, err2 := PermissionsItem([]byte(`{"userId":"one","summaryId":"second","changeTimeInSeconds":11,"permissions":["HEALTH_EXPORT"]}`))
	if err != nil || err2 != nil || a.Version != 10 || b.Version != 11 || a.RecordID != b.RecordID || a.Kind != connect.KindPermissions || a.ProviderUserID != "one" {
		t.Fatal("notice identity or version")
	}
}

func TestCredentialsNeverFollowRedirects(t *testing.T) {
	var calls atomic.Int32
	cfg := serverConfig(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Location", "/other?private-query")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	p := New(cfg)
	if p.cfg.Client.Timeout != 10*time.Second {
		t.Fatal("missing HTTP deadline")
	}
	_, err := p.Exchange(t.Context(), "private-code", "private-verifier", "redirect")
	if err == nil || calls.Load() != 1 || strings.Contains(err.Error(), "private-") {
		t.Fatal("followed or exposed redirect")
	}
}

func TestRefreshRefusals(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		invalid bool
	}{
		{400, `{"error":"invalid_grant"}`, true},
		{503, `{"error":"invalid_grant"}`, false},
		{200, `{"access_token":"second","expires_in":86400}`, false}, // no refresh token: never keep the old one
	} {
		cfg := serverConfig(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) })
		if _, err := New(cfg).Refresh(t.Context(), "original"); err == nil || errors.Is(err, connect.ErrInvalidGrant) != tc.invalid {
			t.Errorf("wrong refresh result for %d", tc.status)
		}
	}
	// The old token echoed back is accepted (D451): refusing it would retry a refresh that keeps succeeding.
	cfg := serverConfig(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, fullToken) })
	if g, err := New(cfg).Refresh(t.Context(), "original"); err != nil || g.Refresh == "" {
		t.Error("refused an unrotated refresh answer")
	}
}

func TestExchangeCleansUpIncompleteGrant(t *testing.T) {
	for _, tc := range []struct{ name, id, permissions string }{
		{"identity unavailable", "", granted},
		{"invalid identity", `{"userId":"a\u0085b"}`, granted},
		{"permissions unavailable", identity, ""},
		{"invalid permissions", identity, `{"permissions":["bad\n"]}`},
		{"another account", identity, `{"userId":"other","permissions":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes atomic.Int32
			cfg := serverConfig(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					fmt.Fprint(w, fullToken)
				case "/registration":
					deletes.Add(1)
					if r.Method != http.MethodDelete || r.Header.Get("Authorization") != "Bearer first" {
						t.Error("cleanup did not use the issued grant")
					}
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					body := map[string]string{"/identity": tc.id, "/permissions": tc.permissions}[r.URL.Path]
					if body == "" {
						w.WriteHeader(http.StatusServiceUnavailable)
					}
					fmt.Fprint(w, body)
				}
			})
			g, err := New(cfg).Exchange(t.Context(), "accepted", "v", "redirect")
			want := "permissions"
			if strings.Contains(tc.name, "identity") {
				want = "identity"
			}
			if err == nil || !strings.Contains(err.Error(), want) || g.Access != "" || g.Refresh != "" || deletes.Load() != 1 {
				t.Fatal("incomplete exchange did not preserve the failure and attempt cleanup once")
			}
		})
	}
}

func TestPermissionNoticeLimits(t *testing.T) {
	for _, id := range []string{"a\tb", "a\x7fb", "a\u0085b"} {
		raw, _ := json.Marshal(id)
		if _, err := PermissionsItem(fmt.Appendf(nil, `{"userId":%s,"summaryId":"item","changeTimeInSeconds":1,"permissions":[]}`, raw)); err == nil {
			t.Error("accepted a control character in an id")
		}
	}
	for _, p := range []string{"", "a\tb", "a\u007fb", "café", strings.Repeat("x", 65), " ~" + strings.Repeat("x", 62)} {
		raw, _ := json.Marshal([]string{p})
		_, err := PermissionsItem(fmt.Appendf(nil, `{"userId":"one","summaryId":"item","changeTimeInSeconds":1,"permissions":%s}`, raw))
		if (err == nil) != (len(p) == 64) {
			t.Error("expected only the 64-byte printable ASCII permission to pass")
		}
	}
}

func TestTokenAuthentication(t *testing.T) {
	for _, mode := range []string{"", "basic", "form"} {
		t.Run(mode, func(t *testing.T) {
			const id, secret = "app+id", "private-+&:test"
			var calls atomic.Int32
			cfg := serverConfig(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.ParseForm() != nil || r.URL.RawQuery != "" {
					t.Error("expected a form POST")
				}
				if r.PostForm.Get("grant_type") == "authorization_code" && r.PostForm.Get("redirect_uri") != "redirect" {
					t.Error("missing redirect")
				}
				if mode == "form" {
					if r.Header.Get("Authorization") != "" || r.PostForm.Get("client_id") != id || r.PostForm.Get("client_secret") != secret {
						t.Error("wrong form authentication")
					}
				} else if user, pass, ok := r.BasicAuth(); !ok || user != id || pass != secret || r.PostForm.Has("client_id") || r.PostForm.Has("client_secret") {
					t.Error("wrong Basic authentication")
				}
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"error":"invalid_client","error_description":%q}`, secret)
			})
			cfg.ClientID, cfg.ClientSecret, cfg.TokenAuth = id, secret, mode
			p := New(cfg)
			_, exchangeErr := p.Exchange(t.Context(), "code", "verifier", "redirect")
			_, refreshErr := p.Refresh(t.Context(), "refresh")
			if calls.Load() != 2 {
				t.Fatal("expected one exchange and one refresh")
			}
			for _, err := range []error{exchangeErr, refreshErr} {
				if err == nil || strings.Contains(err.Error(), secret) {
					t.Fatal("failed to redact authentication error")
				}
			}
		})
	}
}

func TestUnknownPermissions(t *testing.T) {
	p := New(Config{})
	a, err := readPermissions([]byte(`{"permissions":["WORKOUT_IMPORT","COURSE_IMPORT","MCT_EXPORT","HISTORICAL_DATA_EXPORT","FUTURE_EXPORT"]}`))
	if err != nil || len(a.Permissions) != 5 {
		t.Fatal("open permission list refused")
	}
	for _, kind := range append(p.Provides(), connect.KindActivity, connect.KindDaily) {
		if p.Covers(kind, a.Permissions) {
			t.Error("unrelated permission granted access", kind)
		}
	}
	if !p.Covers(connect.KindDaily, append(a.Permissions, health)) || !p.Covers(connect.KindActivity, append(a.Permissions, activity)) {
		t.Error("known permissions ignored")
	}
}
