package auth

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
)

// Principal is the authenticated caller.
type Principal struct {
	UserID   uuid.UUID
	Email    string // empty when the token has none
	Provider string // sign-in provider, e.g. "apple"; "apikey" in apikey mode
	Name     string // user_metadata.full_name (the app stores the Apple name there)
	// What the token says about operator access. It never grants anything on its own: cmd/api's
	// admin check also needs an admin_accounts row and a recent second factor (D153). All three
	// are read leniently and stay empty when a claim has an unexpected shape (claims.go).
	AppRole string    // app_metadata.role when it is a JSON string of at most 32 bytes; else ""
	AAL     string    // exactly "aal1" or "aal2"; anything else ""
	MFAAt   time.Time // the newest amr entry with method "totp"; zero when there is none
	// Smoke marks the smoke account's Google token (D286). Its user row must already exist: the
	// service's OnAuth refuses the token instead of creating the row, so a wrong SMOKE_USER_ID
	// cannot pass by inserting an orphan.
	Smoke bool
	// IssuedAt is the access token's iat; zero when it has none (apikey mode, a token
	// without iat). The push registration orders accounts on one install by it (D327).
	IssuedAt time.Time
}

type principalKey struct{}
type userKey struct{}

// WithPrincipal stores the verified caller. Middleware calls it before OnAuth runs, so
// OnAuth and every handler see the same Principal.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the request's Principal; ok is false outside Middleware.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// WithUser stores the caller's user row (see OnAuth).
func WithUser(ctx context.Context, u model.User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserFrom returns the caller's user row stored by OnAuth.
func UserFrom(ctx context.Context) (model.User, bool) {
	u, ok := ctx.Value(userKey{}).(model.User)
	return u, ok
}

// Error is a failed authentication with the status to answer and a short,
// bounded reason for metrics and logs (never the token itself).
type Error struct {
	Status int
	Reason string
	Err    error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Reason + ": " + e.Err.Error()
	}
	return e.Reason
}

func (e *Error) Unwrap() error { return e.Err }

// jwksWarmupError distinguishes a verifier without keys from a failed refresh.
type jwksWarmupError string

func (e jwksWarmupError) Error() string { return string(e) }

// MarkExpectedUnavailable marks a verifier 503 due to warm-up or refresh throttling.
func (e *Error) MarkExpectedUnavailable(r *http.Request) {
	if e.Status != http.StatusServiceUnavailable {
		return
	}
	switch strings.TrimPrefix(e.Reason, "smoke_") {
	case "jwks_refresh_limited":
		httpx.MarkExpectedUnavailable(r)
	case "jwks_unavailable":
		var warmup jwksWarmupError
		if errors.As(e.Err, &warmup) {
			httpx.MarkExpectedUnavailable(r)
		}
	}
}

// Unauthorized rejects the token (401): the client should refresh it.
func Unauthorized(reason string, err error) *Error {
	return &Error{Status: http.StatusUnauthorized, Reason: reason, Err: err}
}

// Unavailable means the token could not be checked right now (503): retry.
func Unavailable(reason string, err error) *Error {
	return &Error{Status: http.StatusServiceUnavailable, Reason: reason, Err: err}
}

// Verifier checks a bearer token.
type Verifier interface {
	// Verify returns the principal, or an *Error.
	Verify(ctx context.Context, token string) (Principal, error)
	// Ready reports whether tokens can be verified (for /readyz).
	Ready(ctx context.Context) error
}

// OnAuth runs after a token is verified, typically to load or create the user
// row; the returned context is what handlers see. An *Error picks the status,
// any other error is a 503.
type OnAuth func(ctx context.Context, p Principal) (context.Context, error)

// Limit decides whether an authenticated request may proceed (per-user rate
// limit); class labels the metric, retryAfter goes into Retry-After.
type Limit func(r *http.Request, p Principal) (class string, ok bool, retryAfter time.Duration)

// Options configure Middleware.
type Options struct {
	Log      *slog.Logger
	Verifier Verifier
	Limit    Limit  // optional; checked before OnAuth so throttled requests cost no database query
	OnAuth   OnAuth // optional
	// SmokeAllow says which requests the smoke principal (D286) may make. Checked right after Verify,
	// before Limit and OnAuth: nil, or false, is a 403 smoke_route. Only the routes the production
	// smoke needs belong on it; an app user's request never reaches it.
	SmokeAllow func(*http.Request) bool
}

// maxTokenLen bounds the work an attacker can make us do per request.
const maxTokenLen = 8 << 10

// Middleware authenticates every request it wraps.
func Middleware(o Options, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		token, ok := bearer(r)
		if !ok {
			fail(w, r, o.Log, Unauthorized("missing_token", nil))
			return
		}
		if len(token) > maxTokenLen {
			fail(w, r, o.Log, Unauthorized("malformed", nil))
			return
		}
		p, err := o.Verifier.Verify(ctx, token)
		if err != nil {
			fail(w, r, o.Log, err)
			return
		}
		if ri := httpx.Info(ctx); ri != nil {
			ri.UserID = p.UserID.String()
		}
		if p.Smoke && (o.SmokeAllow == nil || !o.SmokeAllow(r)) {
			fail(w, r, o.Log, forbidden("smoke_route"))
			return
		}
		if o.Limit != nil {
			if class, ok, wait := o.Limit(r, p); !ok {
				metrics.RateLimited.WithLabelValues(class).Inc()
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
				httpx.WriteError(w, http.StatusTooManyRequests, "too many requests")
				return
			}
		}
		ctx = WithPrincipal(ctx, p)
		if o.OnAuth != nil {
			if ctx, err = o.OnAuth(ctx, p); err != nil {
				fail(w, r, o.Log, err)
				return
			}
		}
		httpx.MarkVerified(r)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Bearer is the token of "Authorization: Bearer <token>" for callers outside Middleware (the
// operator routes); the scheme is case-insensitive.
func Bearer(r *http.Request) (string, bool) { return bearer(r) }

// bearer extracts the token from "Authorization: Bearer <token>" (the scheme
// is case-insensitive per RFC 7235).
func bearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

// forbidden refuses an authenticated principal a route it may not use (403).
func forbidden(reason string) *Error { return &Error{Status: http.StatusForbidden, Reason: reason} }

func fail(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	var ae *Error
	if !errors.As(err, &ae) {
		ae = Unavailable("internal", err)
	}
	metrics.AuthFailures.WithLabelValues(ae.Reason).Inc()
	httpx.SetCode(r, ae.Reason)
	if ae.Status == http.StatusForbidden {
		log.InfoContext(r.Context(), "auth refused", "reason", ae.Reason)
		httpx.WriteError(w, http.StatusForbidden, "forbidden") // no body code: it is no part of the app's contract (docs/API.md); the reason is the access line's code
		return
	}
	if ae.Status == http.StatusUnauthorized {
		log.InfoContext(r.Context(), "auth rejected", "reason", ae.Reason, "err", errString(ae.Err))
		w.Header().Set("WWW-Authenticate", `Bearer realm="ryft", error="invalid_token"`)
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	log.WarnContext(r.Context(), "auth unavailable", "reason", ae.Reason, "err", errString(ae.Err))
	ae.MarkExpectedUnavailable(r)
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, ae.Status, "authentication temporarily unavailable")
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// LoadUser adapts a "find or create the user row" function into an OnAuth
// that stores the row in the context (see UserFrom). Its errors are 503s
// unless it returns an *Error.
func LoadUser(load func(ctx context.Context, p Principal) (model.User, error)) OnAuth {
	return func(ctx context.Context, p Principal) (context.Context, error) {
		u, err := load(ctx, p)
		if err != nil {
			return ctx, err
		}
		return WithUser(ctx, u), nil
	}
}
