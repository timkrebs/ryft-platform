package waitlistmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	guid       = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	testFlight = regexp.MustCompile(`^https://testflight\.apple\.com/join/[A-Za-z0-9]{1,64}$`)
	errStopped = errors.New("waitlistmail: stopped before submission")
	errInput   = errors.New("waitlistmail: invalid message")
	errAuth    = errors.New("waitlistmail: authorization failed")
	errSend    = errors.New("waitlistmail: submission unconfirmed")
)

// Retryable reports whether a direct Confirmation or Launch result proves
// no Graph submission was attempted. Unknown, wrapped or joined errors fail
// closed. The caller must still check consent, expiry and rate limits.
func Retryable(err error) bool {
	switch err {
	case errInput, errAuth, errStopped: //nolint:errorlint // errors.Is would accept an ambiguous errors.Join result.
		return true
	}
	return false
}

// Client is safe to share between requests. Its sender is fixed at construction.
type Client struct {
	http     *http.Client
	tokenURL string
	sendURL  string
	form     string

	mu        sync.Mutex
	bearer    string
	refreshAt time.Time
}

// New binds delivery to the mailbox ExternalDirectoryObjectId scoped in Exchange.
// It performs no directory lookup and accepts no SMTP address or UPN.
func New(tenantID, clientID, clientSecret, senderObjectID string) (*Client, error) {
	if !guid.MatchString(tenantID) || !guid.MatchString(clientID) || strings.TrimSpace(clientSecret) == "" ||
		!guid.MatchString(senderObjectID) || senderObjectID == "00000000-0000-0000-0000-000000000000" ||
		strings.EqualFold(senderObjectID, tenantID) || strings.EqualFold(senderObjectID, clientID) {
		return nil, errors.New("waitlistmail: invalid configuration")
	}
	return &Client{
		http: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		tokenURL: "https://login.microsoftonline.com/" + tenantID + "/oauth2/v2.0/token",
		sendURL:  "https://graph.microsoft.com/v1.0/users/" + senderObjectID + "/sendMail",
		form: url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {clientID},
			"client_secret": {clientSecret},
			"scope":         {"https://graph.microsoft.com/.default"},
		}.Encode(),
	}, nil
}

func validToken(s string) bool {
	if len(s) != 43 || strings.ContainsAny(s, "\r\n") {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil
}

// Confirmation sends independent confirmation and withdrawal capabilities as URL fragments.
func (c *Client) Confirmation(ctx context.Context, address, locale, confirmToken, removeToken string) error {
	if !validToken(confirmToken) || !validToken(removeToken) || confirmToken == removeToken {
		return errInput
	}
	return c.send(ctx, address, letter{
		copyText: confirmation[locale], Lang: locale,
		ActionURL: "https://api.ryftlab.de/waitlist/confirm?lang=" + locale + "#" + confirmToken,
		RemoveURL: "https://api.ryftlab.de/waitlist/remove?lang=" + locale + "#" + removeToken,
	})
}

// Launch submits the public TestFlight invitation without any recipient identifier in the link.
func (c *Client) Launch(ctx context.Context, address, locale, testFlightURL string) error {
	if !testFlight.MatchString(testFlightURL) {
		return errInput
	}
	return c.send(ctx, address, letter{copyText: launch[locale], Lang: locale, ActionURL: testFlightURL})
}

func (c *Client) send(ctx context.Context, address string, l letter) error {
	a, err := mail.ParseAddress(address)
	if err != nil || len(address) > 254 || a.Address != address || a.Name != "" || l.Subject == "" {
		return errInput
	}
	kind, content := l.body()
	payload, err := json.Marshal(map[string]any{
		"saveToSentItems": false,
		"message": map[string]any{
			"subject":      l.Subject,
			"body":         map[string]string{"contentType": kind, "content": content},
			"toRecipients": []map[string]any{{"emailAddress": map[string]string{"address": address}}},
		},
	})
	if err != nil {
		return errInput
	}
	if ctx.Err() != nil {
		return errStopped
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.sendURL, bytes.NewReader(payload))
	if err != nil {
		return errInput
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	// Authorization may have consumed the remaining time before the cutoff.
	deadline, timed := ctx.Deadline()
	if ctx.Err() != nil || (timed && !time.Now().Before(deadline)) {
		return errStopped
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errSend
	}
	defer resp.Body.Close()
	// Even a timeout can follow acceptance. Never replay a submission.
	if resp.StatusCode == http.StatusUnauthorized {
		c.mu.Lock()
		if c.bearer == token {
			c.bearer = ""
		}
		c.mu.Unlock()
	}
	if resp.StatusCode != http.StatusAccepted {
		return errSend
	}
	return nil
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.bearer != "" && now.Before(c.refreshAt) {
		return c.bearer, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(c.form))
	if err != nil {
		return "", errAuth
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errAuth
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errAuth
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var grant struct {
		Token   string `json:"access_token"`
		Type    string `json:"token_type"`
		Seconds int    `json:"expires_in"`
	}
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &grant) != nil ||
		!strings.EqualFold(grant.Type, "Bearer") || grant.Token == "" ||
		strings.ContainsAny(grant.Token, " \r\n\t") || grant.Seconds <= 0 {
		return "", errAuth
	}
	c.bearer = grant.Token
	c.refreshAt = now.Add(time.Duration(min(grant.Seconds, 3600))*time.Second - time.Minute)
	return c.bearer, nil
}
