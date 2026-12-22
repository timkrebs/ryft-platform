package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// Config is the api's client. Ingest passes an empty Config and retains only the push half.
type Config struct {
	ClientID, ClientSecret                                             string
	AuthorizeURL, TokenURL, UserIDURL, PermissionsURL, RegistrationURL string
	Scope                                                              string
	Client                                                             *http.Client
	Now                                                                func() time.Time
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

// AuthorizeURL starts PKCE. The scope is optional pending owner confirmation (D454).
func (p *Provider) AuthorizeURL(state, challenge, redirect string) (string, error) {
	u, err := url.Parse(p.cfg.AuthorizeURL)
	if err != nil || u.Host == "" {
		return "", errors.New("garmin: invalid authorization endpoint")
	}
	q := u.Query()
	q.Set("client_id", p.cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	p.setScope(q)
	connect.SetPKCE(q, challenge)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

const maxAnswer = 64 << 10

// Never surface an HTTP error, URL, provider text or decoder error to callers.
func (p *Provider) request(ctx context.Context, method, endpoint, bearer string, form url.Values) (int, []byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, errors.New("garmin: invalid request")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
	p.authenticate(form)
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

// OwnRoutes keeps unsigned deliveries off the generic hook.
func (*Provider) OwnRoutes() bool { return true }

// MaxPushBytes is the common upper bound.
func (*Provider) MaxPushBytes() int64 { return connect.MaxPushBytes }

// VerifyPush refuses generic pushes.
func (*Provider) VerifyPush(http.Header, []byte, time.Time) error { return connect.ErrUnverified }

// SplitPush refuses generic pushes.
func (*Provider) SplitPush([]byte) ([]connect.PushItem, error) { return nil, connect.ErrBadPush }

// ParseRecord handles only registration and permission notices.
func (*Provider) ParseRecord(kind string, raw json.RawMessage) (connect.Records, error) {
	switch kind {
	case connect.KindDeregistration:
		return connect.Records{}, nil
	case connect.KindPermissions:
		a, err := readPermissions(raw)
		return connect.Records{Permissions: a.Permissions}, err
	}
	return connect.Records{}, connect.ErrBadRecord
}
