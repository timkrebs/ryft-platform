package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// Config is the api's client. Ingest sets only the optional sleep series flags.
type Config struct {
	SleepRespiration, SleepOxygen                                      bool
	ClientID, ClientSecret                                             string
	AuthorizeURL, TokenURL, UserIDURL, PermissionsURL, RegistrationURL string
	TokenAuth                                                          string
	// Backfill are the pinned re-delivery requests by kind (connect.KindSleep, connect.KindHRV; api only). Absent:
	// that kind cannot be requested.
	Backfill map[string]BackfillEndpoint
	Client   *http.Client
	Now      func() time.Time
}

// BackfillEndpoint is one pinned re-delivery request: the method and the URL template whose {start} and {end} are
// filled with Unix seconds (the api validates it at start, config.BackfillTemplate).
type BackfillEndpoint struct{ Method, URL string }

// fill puts the half-open range's Unix seconds into the template. Only digits are inserted.
func (e BackfillEndpoint) fill(start, end int64) string {
	return strings.NewReplacer("{start}", strconv.FormatInt(start, 10), "{end}", strconv.FormatInt(end, 10)).Replace(e.URL)
}

// Provider is the Garmin adapter.
type Provider struct{ cfg Config }

var _ connect.Provider = (*Provider)(nil)

// New builds a client that never forwards credentials across a redirect.
func New(cfg Config) *Provider {
	var client http.Client
	if cfg.Client != nil {
		client = *cfg.Client
	}
	if client.Timeout <= 0 || client.Timeout > 10*time.Second {
		client.Timeout = 10 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cfg.Client = &client
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Provider{cfg: cfg}
}

// Name is the registry id.
func (*Provider) Name() string { return "garmin" }

// DisplayName is the catalog name.
func (*Provider) DisplayName() string { return "Garmin" }

// Provides lists the covered source kinds in wire order.
func (*Provider) Provides() []string { return slices.Sorted(maps.Keys(permissionFor)) }

// History is push only.
func (*Provider) History() string { return model.ConnectionHistoryNone }

// AuthorizeURL starts PKCE. Send only the six authorization parameters (D451).
func (p *Provider) AuthorizeURL(state, challenge, redirect string) (string, error) {
	u, err := url.Parse(p.cfg.AuthorizeURL)
	if err != nil || u.Host == "" {
		return "", errors.New("garmin: invalid authorization endpoint")
	}
	q := url.Values{}
	q.Set("client_id", p.cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	connect.SetPKCE(q, challenge)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

const maxAnswer = 64 << 10

// Never surface an HTTP error, URL, provider text or decoder error to callers.
func (p *Provider) request(ctx context.Context, method, endpoint, bearer string, form url.Values) (int, []byte, error) {
	var body io.Reader
	if form != nil {
		if p.cfg.TokenAuth == "form" {
			form.Set("client_id", p.cfg.ClientID)
			form.Set("client_secret", p.cfg.ClientSecret)
		}
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, errors.New("garmin: invalid request")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if p.cfg.TokenAuth != "form" {
			req.SetBasicAuth(p.cfg.ClientID, p.cfg.ClientSecret)
		}
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := p.cfg.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, errors.New("garmin: request failed")
	}
	defer res.Body.Close()
	if method == http.MethodDelete {
		return res.StatusCode, nil, nil
	}
	if res.ContentLength > maxAnswer {
		return 0, nil, errors.New("garmin: oversized response")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil || (len(raw) == maxAnswer && res.ContentLength < 0) || !utf8.Valid(raw) {
		return 0, nil, errors.New("garmin: unreadable response")
	}
	return res.StatusCode, raw, nil
}

// Exchange obtains the identity and current sharing choices before handing the grant to the api.
func (p *Provider) Exchange(ctx context.Context, code, verifier, redirect string) (connect.Grant, error) {
	g, err := p.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}})
	if err != nil {
		return connect.Grant{}, err
	}
	complete, err := p.readGrant(ctx, g)
	if err != nil {
		// The exchange succeeded but the api cannot queue an unidentified grant.
		// Make one bounded attempt even if the lookup timed out.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = p.Deregister(cleanup, g)
	}
	return complete, err
}

func (p *Provider) readGrant(ctx context.Context, g connect.Grant) (connect.Grant, error) {
	status, raw, err := p.request(ctx, http.MethodGet, p.cfg.UserIDURL, g.Access, nil)
	var id identityAnswer
	if err != nil || status/100 != 2 || json.Unmarshal(raw, &id) != nil || !validID(id.UserID) {
		return connect.Grant{}, errors.New("garmin: identity unavailable")
	}
	status, raw, err = p.request(ctx, http.MethodGet, p.cfg.PermissionsURL, g.Access, nil)
	if err != nil || status/100 != 2 {
		return connect.Grant{}, errors.New("garmin: permissions unavailable")
	}
	a, err := readPermissions(raw)
	if err != nil || (a.UserID != "" && a.UserID != id.UserID) {
		return connect.Grant{}, errors.New("garmin: invalid permissions")
	}
	g.ProviderUserID, g.Permissions = id.UserID, a.Permissions
	return g, nil
}

// Refresh returns the rotated pair immediately. Extra requests would risk losing it.
func (p *Provider) Refresh(ctx context.Context, refresh string) (connect.Grant, error) {
	return p.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
}

func (p *Provider) token(ctx context.Context, form url.Values) (connect.Grant, error) {
	status, raw, err := p.request(ctx, http.MethodPost, p.cfg.TokenURL, "", form)
	if err != nil {
		return connect.Grant{}, err
	}
	var a tokenAnswer
	if json.Unmarshal(raw, &a) != nil {
		return connect.Grant{}, errors.New("garmin: invalid token response")
	}
	if err := tokenRefusal(status, a.Error); err != nil {
		return connect.Grant{}, err
	}
	// A missing refresh token is a failure, never "keep the old one". The same one back is accepted: Garmin rotates
	// (D451), and refusing an unrotated answer would only retry a refresh that keeps succeeding.
	if status/100 != 2 || a.Error != "" || a.Access == "" || a.Refresh == "" ||
		(a.Type != "" && !strings.EqualFold(a.Type, "Bearer")) || a.Expires <= 0 || a.Expires > math.MaxInt64/int64(time.Second) {
		return connect.Grant{}, errors.New("garmin: token request failed")
	}
	now := p.cfg.Now()
	return connect.Grant{Access: a.Access, Refresh: a.Refresh, AccessExpires: now.Add(time.Duration(a.Expires) * time.Second),
		RefreshDue: now.Add(refreshDelay(a.RefreshExpires))}, nil
}

// D451: seven days at most, with thirty days in reserve and an hour between attempts.
func refreshDelay(seconds *int64) time.Duration {
	const day = 24 * time.Hour
	lifetime := 90 * day
	if seconds != nil {
		// Bound untrusted seconds before converting to nanoseconds.
		lifetime = time.Duration(min(max(*seconds, 0), int64(lifetime/time.Second))) * time.Second
	}
	return max(time.Hour, min(7*day, lifetime-30*day))
}

// Deregister ends the registration. The queue handles one refresh after a 401.
func (p *Provider) Deregister(ctx context.Context, g connect.Grant) error {
	status, _, err := p.request(ctx, http.MethodDelete, p.cfg.RegistrationURL, g.Access, nil)
	if err != nil {
		return err
	}
	return registrationResult(status)
}

// The failures of Backfill without a status: the request never left (nothing was asked), or it left and no answer
// came (the provider may or may not have queued the re-delivery).
var (
	ErrBackfillNotSent = errors.New("garmin: re-delivery request not sent")
	ErrBackfillUnknown = errors.New("garmin: re-delivery outcome unknown")
)

// maxRetryAfter bounds the Retry-After the api passes on (a day).
const maxRetryAfter = 24 * 60 * 60

// BackfillAnswer is what the api keeps of a re-delivery answer: the status and, for a 429, a bounded numeric
// Retry-After. Never the body, a header value or the URL.
type BackfillAnswer struct {
	Status     int
	RetryAfter *int
}

// BackfillConfigured says whether kind has a pinned request.
func (p *Provider) BackfillConfigured(kind string) bool {
	_, ok := p.cfg.Backfill[kind]
	return ok
}

// Backfill asks the provider once to send kind's records of [start, end) again, by the normal push. It sends the
// account's access token and nothing else of RYFT's; the body of the answer is drained up to a bound and discarded,
// never read. No retry, no redirect, the client's timeout (10 s at most). The error says only whether the request
// left (ErrBackfillNotSent, ErrBackfillUnknown); it carries no URL or provider text.
func (p *Provider) Backfill(ctx context.Context, kind string, start, end time.Time, access string) (BackfillAnswer, error) {
	t, ok := p.cfg.Backfill[kind]
	if !ok || access == "" {
		return BackfillAnswer{}, ErrBackfillNotSent
	}
	req, err := http.NewRequestWithContext(ctx, t.Method, t.fill(start.Unix(), end.Unix()), nil)
	if err != nil {
		return BackfillAnswer{}, ErrBackfillNotSent
	}
	req.Header.Set("Authorization", "Bearer "+access)
	var sent atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(i httptrace.WroteRequestInfo) {
			if i.Err == nil {
				sent.Store(true) // once sent, always sent: a later failed write never makes it "not sent"
			}
		},
	}))
	res, err := p.backfillClient().Do(req)
	if err != nil {
		if sent.Load() {
			return BackfillAnswer{}, ErrBackfillUnknown
		}
		return BackfillAnswer{}, ErrBackfillNotSent
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxAnswer))
	_ = res.Body.Close()
	a := BackfillAnswer{Status: res.StatusCode}
	if res.StatusCode == http.StatusTooManyRequests {
		if n, err := strconv.Atoi(strings.TrimSpace(res.Header.Get("Retry-After"))); err == nil && n >= 0 {
			n = min(n, maxRetryAfter)
			a.RetryAfter = &n
		}
	}
	return a, nil
}

// backfillClient is the provider's client on a fresh connection that is never reused: net/http retries an idempotent
// request (a GET) whose reused connection broke, and the re-delivery must leave at most once.
func (p *Provider) backfillClient() *http.Client {
	c := *p.cfg.Client
	switch t := c.Transport.(type) {
	case nil:
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.DisableKeepAlives = true
		c.Transport = tr
	case *http.Transport:
		tr := t.Clone()
		tr.DisableKeepAlives = true
		c.Transport = tr
	}
	return &c
}

// OwnRoutes keeps unsigned deliveries off the generic hook.
func (*Provider) OwnRoutes() bool { return true }

// MaxPushBytes is the common upper bound.
func (*Provider) MaxPushBytes() int64 { return connect.MaxPushBytes }

// VerifyPush refuses generic pushes.
func (*Provider) VerifyPush(http.Header, []byte, time.Time) error { return connect.ErrUnverified }
