package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
)

type fakeVerifier struct {
	p   Principal
	err error
}

func (f fakeVerifier) Verify(context.Context, string) (Principal, error) { return f.p, f.err }
func (f fakeVerifier) Ready(context.Context) error                       { return nil }

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func serve(t *testing.T, o Options, header string) (*httptest.ResponseRecorder, *http.Request) {
	t.Helper()
	var seen *http.Request
	h := Middleware(o, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r; w.WriteHeader(http.StatusNoContent) }))
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, seen
}

func TestMiddlewareRejectsMissingOrMalformedBearer(t *testing.T) {
	o := Options{Log: discard, Verifier: fakeVerifier{}}
	for _, header := range []string{"", "Basic abc", "Bearer ", "Bearer" + strings.Repeat("x", 10)} {
		rec, seen := serve(t, o, header)
		if rec.Code != 401 || seen != nil {
			t.Errorf("%q: status %d", header, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
			t.Errorf("%q: missing WWW-Authenticate", header)
		}
	}
	if rec, _ := serve(t, o, "Bearer "+strings.Repeat("x", maxTokenLen+1)); rec.Code != 401 {
		t.Errorf("oversized token: %d", rec.Code)
	}
}

func TestMiddlewareStatusFollowsTheError(t *testing.T) {
	rec, _ := serve(t, Options{Log: discard, Verifier: fakeVerifier{err: Unauthorized("expired", nil)}}, "Bearer t")
	if rec.Code != 401 {
		t.Fatalf("401 expected, got %d", rec.Code)
	}
	rec, _ = serve(t, Options{Log: discard, Verifier: fakeVerifier{err: Unavailable("jwks_unavailable", nil)}}, "Bearer t")
	if rec.Code != 503 || rec.Header().Get("Retry-After") == "" || rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("503 with Retry-After expected, got %d %v", rec.Code, rec.Header())
	}
	// A failing user lookup (database down) must not look like a bad token.
	failing := Options{Log: discard, Verifier: fakeVerifier{p: Principal{UserID: uuid.New()}},
		OnAuth: func(ctx context.Context, _ Principal) (context.Context, error) { return ctx, errors.New("db down") }}
	if rec, _ = serve(t, failing, "bearer t"); rec.Code != 503 {
		t.Fatalf("OnAuth error must be 503, got %d", rec.Code)
	}
}

func TestSupabaseJWKS503Telemetry(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwks := newFixtureJWKS(t, jwkOf(t, "known", &key.PublicKey))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := SupabaseOptions{
		Issuer: testIssuer, JWKSURL: "https://example.test/keys", UnknownKIDEvery: time.Hour,
		Client: &http.Client{Transport: jwks},
	}
	warm, err := NewSupabase(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := warm.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	jwks.down.Store(true)
	cold, err := NewSupabase(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	checkJWKS503(t, cold, sign(t, key, "known", claims()), "jwks_unavailable", true)
	checkJWKS503(t, warm, sign(t, key, "unknown-first", claims()), "jwks_unavailable", false)
	checkJWKS503(t, warm, sign(t, key, "unknown-second", claims()), "jwks_refresh_limited", true)
	checkJWKS503(t, fakeVerifier{err: errors.New("fixture dependency unavailable")}, "fixture", "internal", false)
}

func TestSmokeJWKS503Telemetry(t *testing.T) {
	key := newRSAKey(t)
	id := newPushIdentity()
	jwks := newFixtureJWKS(t, rsaJWK("known", &key.PublicKey))
	opts := GoogleOIDCOptions{
		Audience: id.audience, Email: id.email, Subject: id.subject, JWKSURL: "https://example.test/keys",
		UnknownKIDEvery: time.Hour, Client: &http.Client{Transport: jwks},
	}
	warm := newGoogleVerifierWith(t, opts)
	if err := warm.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	jwks.down.Store(true)
	cold := newGoogleVerifierWith(t, opts)
	user := uuid.New()
	token := func(kid string) string { return signRS(t, jwt.SigningMethodRS256, key, kid, id.claims()) }
	checkJWKS503(t, newSmoke(fakeVerifier{}, nil, user), token("known"), "smoke_jwks_unavailable", true)
	checkJWKS503(t, newSmoke(fakeVerifier{}, cold, user), token("known"), "smoke_jwks_unavailable", true)
	v := newSmoke(fakeVerifier{}, warm, user)
	checkJWKS503(t, v, token("unknown-first"), "smoke_jwks_unavailable", false)
	checkJWKS503(t, v, token("unknown-second"), "smoke_jwks_refresh_limited", true)
}

func checkJWKS503(t *testing.T, verifier Verifier, token, reason string, wantMarked bool) {
	t.Helper()
	h := Middleware(Options{Log: discard, Verifier: verifier}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("unverified request reached the route")
	}))
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	ctx, fields := logx.NewContext(req.Context())
	marked := false
	req = req.WithContext(httpx.WithExpectedUnavailable(ctx, func() { marked = true }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "5" ||
		w.Body.String() != "{\"error\":\"authentication temporarily unavailable\"}\n" || fields.Code != reason {
		t.Errorf("response %d %v %q, reason = %q, want 503 and %q", w.Code, w.Header(), w.Body, fields.Code, reason)
	}
	if marked != wantMarked {
		t.Errorf("%s marked expected = %t, want %t", reason, marked, wantMarked)
	}
}

type fixtureJWKS struct {
	body string
	down atomic.Bool
}

func newFixtureJWKS(t *testing.T, key map[string]string) *fixtureJWKS {
	t.Helper()
	body, err := json.Marshal(map[string][]map[string]string{"keys": {key}})
	if err != nil {
		t.Fatal(err)
	}
	return &fixtureJWKS{body: string(body)}
}

func (j *fixtureJWKS) RoundTrip(*http.Request) (*http.Response, error) {
	if j.down.Load() {
		return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(j.body))}, nil
}

func TestMiddlewarePutsPrincipalAndUserInContext(t *testing.T) {
	id := uuid.New()
	o := Options{Log: discard, Verifier: fakeVerifier{p: Principal{UserID: id, Email: "a@b.c"}},
		OnAuth: LoadUser(func(_ context.Context, p Principal) (model.User, error) {
			return model.User{ID: p.UserID, TZ: "Europe/Berlin"}, nil
		})}
	rec, seen := serve(t, o, "Bearer good")
	if rec.Code != 204 || seen == nil {
		t.Fatalf("status %d", rec.Code)
	}
	p, ok := FromContext(seen.Context())
	u, uok := UserFrom(seen.Context())
	if !ok || !uok || p.UserID != id || u.ID != id || u.TZ != "Europe/Berlin" {
		t.Fatalf("principal %+v user %+v", p, u)
	}
}

func TestMiddlewareRateLimitsBeforeTheUserLookup(t *testing.T) {
	looked := false
	o := Options{Log: discard, Verifier: fakeVerifier{p: Principal{UserID: uuid.New()}},
		Limit: func(*http.Request, Principal) (string, bool, time.Duration) {
			return "default", false, 1500 * time.Millisecond
		},
		OnAuth: func(ctx context.Context, _ Principal) (context.Context, error) { looked = true; return ctx, nil }}
	rec, seen := serve(t, o, "Bearer t")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "2" || seen != nil {
		t.Fatalf("status %d Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if looked {
		t.Fatal("a throttled request must not cost a database lookup")
	}
}

func TestAPIKey(t *testing.T) {
	def := uuid.New()
	a := NewAPIKey("0123456789abcdef", def)
	if p, err := a.Verify(context.Background(), "0123456789abcdef"); err != nil || p.UserID != def || p.Provider != "apikey" {
		t.Fatalf("key alone acts as the configured user: %+v %v", p, err)
	}
	other := uuid.New()
	if p, err := a.Verify(context.Background(), "0123456789abcdef:"+other.String()); err != nil || p.UserID != other {
		t.Fatalf("key:uuid acts as that user: %+v %v", p, err)
	}
	for _, bad := range []string{"wrong", "0123456789abcdeX", "0123456789abcdef:not-a-uuid", ":" + other.String()} {
		if _, err := a.Verify(context.Background(), bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}
