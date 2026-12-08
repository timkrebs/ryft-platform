package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/timkrebs/ryft/internal/apple"
)

// The two APNs environments; a token is valid in the one the app was built for.
const (
	Production = "production"
	Sandbox    = "sandbox"
)

var hosts = map[string]string{
	Production: "https://api.push.apple.com",
	Sandbox:    "https://api.sandbox.push.apple.com",
}

// Config is the developer-account side of APNs.
type Config struct {
	KeyID, TeamID string // the APNs key's 10-character ID, the team ID
	PrivateKey    string // the AuthKey_<key id>.p8, PEM or base64 PEM
	Topic         string // the app's bundle id
	// URLs replaces the hosts per environment (tests).
	URLs map[string]string
}

// Client sends notifications. Safe for concurrent use.
type Client struct {
	cfg  Config
	key  *ecdsa.PrivateKey
	http *http.Client
	now  func() time.Time

	mu       sync.Mutex
	bearer   string
	bearerAt time.Time
}

// New checks the config and parses the key. A nil client gets one with HTTP/2
// and a 10-second timeout.
func New(c Config, client *http.Client) (*Client, error) {
	if len(c.KeyID) != 10 || c.TeamID == "" || c.Topic == "" {
		return nil, errors.New("apns: APNS_KEY_ID (10 characters), APNS_TEAM_ID and APNS_TOPIC are required")
	}
	key, err := apple.ParseKey(c.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("apns: %w", err)
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
			IdleConnTimeout:   5 * time.Minute,
		}}
	}
	return &Client{cfg: c, key: key, http: client, now: time.Now}, nil
}

// bearerEvery is how long a provider token is reused: Apple refuses tokens
// older than an hour and refreshing more often than every 20 minutes.
const bearerEvery = 40 * time.Minute

func (c *Client) token(refresh bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !refresh && c.bearer != "" && now.Sub(c.bearerAt) < bearerEvery {
		return c.bearer, nil
	}
	t := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"iss": c.cfg.TeamID, "iat": now.Unix()})
	t.Header["kid"] = c.cfg.KeyID
	signed, err := t.SignedString(c.key)
	if err != nil {
		return "", err
	}
	c.bearer, c.bearerAt = signed, now
	return signed, nil
}

// Push types and priorities (apns-push-type, apns-priority).
const (
	PushAlert      = "alert"
	PushBackground = "background"
)

// Immediately as a Notification's Expiration sends apns-expiration 0: APNs
// tries the device once and does not store the notification for a device that
// is offline (deliver now or never, D327).
var Immediately = time.Unix(0, 0)

// Notification is one request to one device.
type Notification struct {
	Token      string // device token, hex
	Env        string // Production or Sandbox
	PushType   string // PushAlert or PushBackground
	Payload    []byte // the JSON body ({"aps": …})
	CollapseID string // replaces an undelivered earlier notification with the same id
	// Expiration is when APNs stops trying a device that is offline; zero sends
	// no header (APNs' default), Immediately sends 0.
	Expiration time.Time
	// BeforeResend, when set, runs before the request goes again after
	// ExpiredProviderToken. Its error stops the resend; Send returns it with
	// APNs' 403 (notify re-reads the device's binding here, D327).
	BeforeResend func(context.Context) error
	// BeforeWrite acquires a permit after token and connection preparation, for
	// each attempt. Its release runs when the request write ends. An error
	// closes the connection before any notification headers or body are sent.
	BeforeWrite func(context.Context) (release func(), err error)
}

// Result is APNs' answer.
type Result struct {
	Status int
	Reason string // e.g. BadDeviceToken, Unregistered (empty on 200)
	ID     string // apns-id
	// InvalidSince is a 410's timestamp: when APNs last confirmed the token
	// invalid. A binding registered after it may be valid again. Zero when the
	// answer carries none or one that is not a positive number of milliseconds.
	InvalidSince time.Time
}

// OK says APNs accepted the notification.
func (r Result) OK() bool { return r.Status == http.StatusOK }

// Gone says the token will never work again: drop it (410, or a token that is
// malformed or not for this app).
func (r Result) Gone() bool {
	return r.Status == http.StatusGone ||
		(r.Status == http.StatusBadRequest && (r.Reason == "BadDeviceToken" || r.Reason == "DeviceTokenNotForTopic"))
}

// Send posts n. A transport failure is an error; APNs' refusals are a Result.
// An expired provider token is renewed and the request sent once more, after
// n.BeforeResend allows it.
func (c *Client) Send(ctx context.Context, n Notification) (Result, error) {
	base, ok := c.cfg.URLs[n.Env]
	if !ok {
		if base, ok = hosts[n.Env]; !ok {
			return Result{}, fmt.Errorf("apns: unknown environment %q", n.Env)
		}
	}
	res, err := c.send(ctx, base, n, false)
	if err == nil && res.Status == http.StatusForbidden && res.Reason == "ExpiredProviderToken" {
		if n.BeforeResend != nil {
			if err := n.BeforeResend(ctx); err != nil {
				return res, err
			}
		}
		retried, retryErr := c.send(ctx, base, n, true)
		if retryErr != nil && retried.Status == 0 && n.BeforeWrite != nil {
			return res, retryErr
		}
		return retried, retryErr
	}
	return res, err
}

func (c *Client) send(ctx context.Context, base string, n Notification, refresh bool) (Result, error) {
	bearer, err := c.token(refresh)
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/3/device/"+n.Token, bytes.NewReader(n.Payload))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("apns-topic", c.cfg.Topic)
	req.Header.Set("apns-push-type", n.PushType)
	priority := "10"
	if n.PushType == PushBackground {
		priority = "5" // Apple requires 5 for background pushes
	}
	req.Header.Set("apns-priority", priority)
	if n.CollapseID != "" {
		req.Header.Set("apns-collapse-id", n.CollapseID)
	}
	if !n.Expiration.IsZero() {
		req.Header.Set("apns-expiration", strconv.FormatInt(n.Expiration.Unix(), 10))
	}
	resp, err := c.post(req, n.BeforeWrite)
	if err != nil {
		// net/http's error quotes the URL, and the URL holds the device token:
		// keep only the cause, which notify logs and the broker's retry carries.
		var ue *url.Error
		if errors.As(err, &ue) {
			return Result{}, fmt.Errorf("apns: %s: %w", ue.Op, ue.Err)
		}
		return Result{}, fmt.Errorf("apns: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	res := Result{Status: resp.StatusCode, ID: resp.Header.Get("apns-id")}
	if resp.StatusCode != http.StatusOK {
		var body struct {
			Reason    string          `json:"reason"`
			Timestamp json.RawMessage `json:"timestamp"` // raw: an odd one must not lose the reason
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		// Logged by notify: APNs reasons are CamelCase words (BadDeviceToken);
		// anything else is the server's free text.
		res.Reason = "unrecognised"
		if reasonPattern.MatchString(body.Reason) {
			res.Reason = body.Reason
		}
		var ms int64
		if resp.StatusCode == http.StatusGone && json.Unmarshal(body.Timestamp, &ms) == nil && ms > 0 {
			res.InvalidSince = time.UnixMilli(ms)
		}
	}
	return res, nil
}

// post isolates a guarded attempt's connection, so canceling a refused or
// interrupted write can close the socket without affecting other requests.
func (c *Client) post(req *http.Request, beforeWrite func(context.Context) (func(), error)) (*http.Response, error) {
	if beforeWrite == nil {
		return c.http.Do(req)
	}
	base, ok := c.http.Transport.(*http.Transport)
	if !ok {
		return nil, errors.New("APNs guarded writes require an HTTP transport")
	}
	transport := base.Clone()
	transport.DisableKeepAlives = true
	transport.TLSNextProto = nil // use this transport's own HTTP/2 connection pool
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP2(true)
	defer transport.CloseIdleConnections()
	client := *c.http
	client.Transport = transport
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	timeout := c.http.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(req.Context(), timeout)

	var mu sync.Mutex
	var conn net.Conn
	var release func()
	var refused error
	// Close any interrupted connection before releasing the permit. Successful
	// writes release in WroteRequest, before net/http waits for the response.
	interrupt := func() {
		mu.Lock()
		defer mu.Unlock()
		if release != nil {
			_ = conn.Close()
			release()
			release = nil
		}
	}
	trace := &httptrace.ClientTrace{
		GetConn: func(string) { interrupt() }, // also handles a transport retry
		GotConn: func(info httptrace.GotConnInfo) {
			mu.Lock()
			defer mu.Unlock()
			conn = info.Conn
			release, refused = beforeWrite(ctx)
			if refused != nil {
				cancel()
				_ = conn.Close()
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil {
				interrupt()
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if release != nil {
				release()
				release = nil
			}
		},
	}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	interrupt()
	if refused != nil {
		cancel()
		return nil, refused
	}
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &guardedResponseBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type guardedResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *guardedResponseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

var reasonPattern = regexp.MustCompile(`^[A-Za-z]{1,64}$`)
