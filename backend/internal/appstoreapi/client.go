package appstoreapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/timkrebs/ryft/internal/storekit"
)

var (
	// ErrNotConfigured reports that the in-app purchase key is unavailable.
	ErrNotConfigured = errors.New("app store API is not configured")
	// ErrUnavailable covers transport failures and responses that cannot be trusted.
	ErrUnavailable = errors.New("app store API unavailable")
	// ErrNotFound reports that Apple could not locate the order or subscription.
	ErrNotFound = errors.New("app store purchase not found")
	// ErrRefused reports a definite refusal to set the account token.
	ErrRefused = errors.New("app store refused the account token")
)

// Client calls the App Store Server API with an in-app purchase key.
type Client struct {
	issuer, keyID, bundle string
	key                   *ecdsa.PrivateKey
	verifier              *storekit.Verifier
	production, sandbox   string
	http                  *http.Client
}

// New creates a client with a bounded request timeout and no redirects.
func New(issuer, keyID, bundle string, key *ecdsa.PrivateKey, v *storekit.Verifier) *Client {
	return &Client{issuer: issuer, keyID: keyID, bundle: bundle, key: key, verifier: v,
		production: "https://api.storekit.apple.com", sandbox: "https://api.storekit-sandbox.apple.com",
		http: &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Configured reports whether this client can authenticate to Apple.
func (c *Client) Configured() bool { return c != nil && c.key != nil }

// Status contains the verified current period and the status Apple returned for it.
type Status struct {
	Transaction storekit.Transaction
	Renewal     *storekit.Renewal
	State       int
}

// Status reads and verifies the current subscription period in the given environment.
func (c *Client) Status(ctx context.Context, environment, id string) (Status, error) {
	var response struct {
		Data []struct {
			Last []struct {
				OriginalID  string `json:"originalTransactionId"`
				Status      int    `json:"status"`
				Transaction string `json:"signedTransactionInfo"`
				Renewal     string `json:"signedRenewalInfo"`
			} `json:"lastTransactions"`
		} `json:"data"`
	}
	if err := c.request(ctx, environment, http.MethodGet, "/inApps/v1/subscriptions/"+url.PathEscape(id), nil, &response); err != nil {
		return Status{}, err
	}
	now := time.Now()
	var result Status
	for _, group := range response.Data {
		for _, item := range group.Last {
			tx, err := c.verifier.Purchase(item.Transaction, now)
			if err != nil || tx.Environment != environment || tx.OriginalID != item.OriginalID {
				return Status{}, ErrUnavailable
			}
			ri, err := c.verifier.PurchaseRenewal(item.Renewal, tx, now)
			if err != nil {
				return Status{}, ErrUnavailable
			}
			if item.OriginalID != id {
				continue
			}
			if !c.verifier.HasProduct(tx.Product) || (ri != nil && !c.verifier.HasProduct(ri.Product)) ||
				item.Status < 1 || item.Status > 5 || result.State != 0 {
				return Status{}, ErrUnavailable
			}
			result = Status{tx, ri, item.Status}
		}
	}
	if result.State == 0 {
		return Status{}, ErrNotFound
	}
	return result, nil
}

// Lookup verifies the transactions for a production order and returns its Plus purchases.
func (c *Client) Lookup(ctx context.Context, order string) ([]storekit.Transaction, error) {
	var response struct {
		Status       *int     `json:"status"`
		Transactions []string `json:"signedTransactions"`
	}
	if err := c.request(ctx, "Production", http.MethodGet, "/inApps/v1/lookup/"+url.PathEscape(order), nil, &response); err != nil {
		return nil, err
	}
	if response.Status == nil {
		return nil, ErrUnavailable
	}
	if *response.Status != 0 {
		return nil, ErrNotFound
	}
	var out []storekit.Transaction
	now := time.Now()
	for _, jws := range response.Transactions {
		tx, err := c.verifier.Purchase(jws, now)
		if err != nil || tx.Environment != "Production" {
			return nil, ErrUnavailable
		}
		if c.verifier.HasProduct(tx.Product) {
			out = append(out, tx)
		}
	}
	return out, nil
}

// SetToken writes the owner token on the original transaction.
func (c *Client) SetToken(ctx context.Context, environment, id, token string) error {
	body, err := json.Marshal(map[string]string{"appAccountToken": token})
	if err != nil {
		return ErrUnavailable
	}
	return c.request(ctx, environment, http.MethodPut, "/inApps/v1/transactions/"+url.PathEscape(id)+"/appAccountToken", body, nil)
}

func (c *Client) request(ctx context.Context, environment, method, path string, body []byte, dst any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	base := c.production
	if environment == "Sandbox" {
		base = c.sandbox
	}
	jwt, err := c.jwt(time.Now())
	if err != nil {
		return ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound && !transactionNotFound(res.Body):
		return ErrUnavailable // not Apple's answer about this purchase: asked again, nothing recorded
	case method == http.MethodPut && (res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusNotFound):
		return ErrRefused
	case res.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case res.StatusCode != http.StatusOK:
		return ErrUnavailable
	case dst == nil:
		return nil
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, dst) != nil {
		return ErrUnavailable
	}
	return nil
}

// transactionNotFound reports whether a 404's body carries one of Apple's explicit transaction-not-found codes:
// 4040005 (OriginalTransactionIdNotFoundError) and 4040010 (TransactionIdNotFoundError). Only those are Apple's
// answer that the purchase does not exist (RFT-144 Codex r2 finding 8). Every other 404 is not: the retryable codes
// (4040002, 4040004, 4040006: Apple's data is not ready), the app- and account-level ones (4040001
// AccountNotFoundError, 4040003 AppNotFoundError: our key or app, not the purchase), any other code, and a body that
// cannot be read.
func transactionNotFound(body io.Reader) bool {
	var e struct {
		ErrorCode int `json:"errorCode"`
	}
	if json.NewDecoder(io.LimitReader(body, 4<<10)).Decode(&e) != nil {
		return false
	}
	return e.ErrorCode == 4040005 || e.ErrorCode == 4040010
}

func (c *Client) jwt(now time.Time) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": c.keyID, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": c.issuer, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "aud": "appstoreconnect-v1", "bid": c.bundle})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString
	input := enc(header) + "." + enc(claims)
	hash := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, c.key, hash[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + enc(sig), nil
}
