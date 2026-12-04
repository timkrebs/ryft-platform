package appstoreapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/storekit"
	"github.com/timkrebs/ryft/internal/storekit/storekittest"
)

func TestServerAPI(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	verifier := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	tx := chain.Sign(t, storekittest.Transaction(now))
	renewal := chain.Sign(t, storekittest.Renewal(now))
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		if len(token) != 3 {
			t.Error("missing JWT")
			return
		}
		signature, err := base64.RawURLEncoding.DecodeString(token[2])
		hash := sha256.Sum256([]byte(token[0] + "." + token[1]))
		if err != nil || len(signature) != 64 || !ecdsa.Verify(&key.PublicKey, hash[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
			t.Error("bad JWT signature")
		}
		claims, _ := base64.RawURLEncoding.DecodeString(token[1])
		if !strings.Contains(string(claims), `"aud":"appstoreconnect-v1"`) || !strings.Contains(string(claims), `"bid":"dev.timkrebs.ryft"`) {
			t.Error("bad claims")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /inApps/v1/subscriptions/1":
			fmt.Fprintf(w, `{"data":[{"lastTransactions":[{"originalTransactionId":"1","status":1,"signedTransactionInfo":%q,"signedRenewalInfo":%q}]}]}`, tx, renewal)
		case "GET /inApps/v1/lookup/MQ00000001":
			fmt.Fprintf(w, `{"status":0,"signedTransactions":[%q]}`, tx)
		case "PUT /inApps/v1/transactions/1/appAccountToken":
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["appAccountToken"] != "00000000-0000-4000-8000-000000000001" {
				t.Error("wrong token")
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	c := New("issuer", "key", "dev.timkrebs.ryft", key, verifier)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		local := &httptest.Server{Listener: listener, Config: &http.Server{Handler: server}}
		local.Start()
		t.Cleanup(local.Close)
		c.production = local.URL
	} else {
		c.http.Transport = recorderTransport{server}
	}
	status, err := c.Status(t.Context(), "Production", "1")
	if err != nil || status.State != 1 || status.Transaction.ID != "2" || status.Renewal == nil {
		t.Fatalf("status: %v", err)
	}
	items, err := c.Lookup(t.Context(), "MQ00000001")
	if err != nil || len(items) != 1 || items[0].ID != "2" {
		t.Fatalf("lookup: %v", err)
	}
	if err = c.SetToken(t.Context(), "Production", "1", "00000000-0000-4000-8000-000000000001"); err != nil {
		t.Fatal(err)
	}
	if err = c.SetToken(t.Context(), "Production", "2", ""); !errors.Is(err, ErrRefused) {
		t.Fatalf("definite refusal: %v", err)
	}
}

// Every answer that is not a verified, unique Plus period is ErrNotFound or ErrUnavailable, never a status.
func TestServerAPIRefusals(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	verifier := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	tx := chain.Sign(t, storekittest.Transaction(now))
	other := storekittest.Transaction(now)
	other["productId"] = "other"
	otherTx := chain.Sign(t, other)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	item := func(original string, status int, jws string) string {
		return fmt.Sprintf(`{"originalTransactionId":%q,"status":%d,"signedTransactionInfo":%q}`, original, status, jws)
	}
	statuses := func(items ...string) string {
		return `{"data":[{"lastTransactions":[` + strings.Join(items, ",") + `]}]}`
	}
	for _, tc := range []struct {
		name, body string
		code       int
		lookup     bool
		want       error
	}{
		// RFT-144 Codex r2 finding 8: only Apple's explicit transaction-not-found codes are an answer about the
		// purchase; an app-level code or a 404 Apple did not explain is a failure to ask, never a terminal answer.
		{name: "status 404 without a body", code: http.StatusNotFound, want: ErrUnavailable},
		{name: "status 404 with a truncated body", code: http.StatusNotFound, body: `{"errorCode":40400`, want: ErrUnavailable},
		{name: "status 404 with a definite code", code: http.StatusNotFound, body: `{"errorCode":4040010,"errorMessage":"Transaction id not found."}`, want: ErrNotFound},
		{name: "status 404 original transaction not found", code: http.StatusNotFound, body: `{"errorCode":4040005}`, want: ErrNotFound},
		{name: "status 404 app not found", code: http.StatusNotFound, body: `{"errorCode":4040003,"errorMessage":"App not found."}`, want: ErrUnavailable},
		{name: "status 404 account not found", code: http.StatusNotFound, body: `{"errorCode":4040001}`, want: ErrUnavailable},
		{name: "status 404 with a code that is not a number", code: http.StatusNotFound, body: `{"errorCode":"4040010"}`, want: ErrUnavailable},
		{name: "lookup 404 without a body", lookup: true, code: http.StatusNotFound, want: ErrUnavailable},
		{name: "status 404 account not found, retryable", code: http.StatusNotFound, body: `{"errorCode":4040002}`, want: ErrUnavailable},
		{name: "status 404 app not found, retryable", code: http.StatusNotFound, body: `{"errorCode":4040004}`, want: ErrUnavailable},
		{name: "status 404 original transaction not found, retryable", code: http.StatusNotFound, body: `{"errorCode":4040006,"errorMessage":"Original transaction id not found. Please try again later."}`, want: ErrUnavailable},
		{name: "lookup 404 retryable", lookup: true, code: http.StatusNotFound, body: `{"errorCode":4040006}`, want: ErrUnavailable},
		{name: "status 500", code: http.StatusInternalServerError, want: ErrUnavailable},
		{name: "status not JSON", body: "{", want: ErrUnavailable},
		{name: "status only another purchase", body: statuses(item("9", 1, chain.Sign(t, func() map[string]any {
			p := storekittest.Transaction(now)
			p["originalTransactionId"] = "9"
			return p
		}()))), want: ErrNotFound},
		{name: "status unsigned", body: statuses(item("1", 1, "x.y.z")), want: ErrUnavailable},
		{name: "status mismatched original", body: statuses(item("8", 1, tx)), want: ErrUnavailable},
		{name: "status out of range", body: statuses(item("1", 0, tx)), want: ErrUnavailable},
		{name: "status other product", body: statuses(item("1", 1, otherTx)), want: ErrUnavailable},
		{name: "status twice", body: statuses(item("1", 1, tx), item("1", 2, tx)), want: ErrUnavailable},
		{name: "lookup without status", lookup: true, body: `{}`, want: ErrUnavailable},
		{name: "lookup invalid order", lookup: true, body: `{"status":1}`, want: ErrNotFound},
		{name: "lookup unsigned", lookup: true, body: `{"status":0,"signedTransactions":["x.y.z"]}`, want: ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("issuer", "key", "dev.timkrebs.ryft", key, verifier)
			c.http.Transport = recorderTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.code != 0 {
					w.WriteHeader(tc.code)
				}
				fmt.Fprint(w, tc.body)
			})}
			if tc.lookup {
				_, err = c.Lookup(t.Context(), "MQ00000001")
			} else {
				_, err = c.Status(t.Context(), "Production", "1")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}

	// A sandbox request goes to the sandbox host; an order's other products are dropped, not refused.
	c := New("issuer", "key", "dev.timkrebs.ryft", key, verifier)
	var host string
	c.http.Transport = recorderTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host = r.Host
		fmt.Fprintf(w, `{"status":0,"signedTransactions":[%q]}`, otherTx)
	})}
	if items, err := c.Lookup(t.Context(), "MQ00000001"); err != nil || len(items) != 0 {
		t.Fatalf("lookup of another product: %v %v", items, err)
	}
	if err := c.SetToken(t.Context(), "Sandbox", "1", "00000000-0000-4000-8000-000000000001"); err != nil || !strings.Contains(host, "sandbox") {
		t.Fatalf("sandbox host %q: %v", host, err)
	}
}

// The token write: a 400 or a transaction-not-found 404 is Apple's refusal; any other 404 (Apple's data is not ready,
// an app-level code, no readable body) is not an answer, so the link is retried, not failed (B2 review CR11, Codex r2
// finding 8).
func TestSetTokenMapsRetryable404ToUnavailable(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		code       int
		want       error
	}{
		{"bad request", `{"errorCode":4000001}`, http.StatusBadRequest, ErrRefused},
		{"definite 404", `{"errorCode":4040010}`, http.StatusNotFound, ErrRefused},
		{"404 without a body", ``, http.StatusNotFound, ErrUnavailable}, // Codex r2 finding 8: not Apple's answer
		{"app not found", `{"errorCode":4040003}`, http.StatusNotFound, ErrUnavailable},
		{"original transaction not found, retryable", `{"errorCode":4040006}`, http.StatusNotFound, ErrUnavailable},
		{"account not found, retryable", `{"errorCode":4040002}`, http.StatusNotFound, ErrUnavailable},
		{"app not found, retryable", `{"errorCode":4040004}`, http.StatusNotFound, ErrUnavailable},
		{"server error", ``, http.StatusInternalServerError, ErrUnavailable},
		{"ok", ``, http.StatusOK, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("issuer", "key", "dev.timkrebs.ryft", key, nil)
			c.http.Transport = recorderTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			})}
			if err := c.SetToken(t.Context(), "Production", "1", "00000000-0000-4000-8000-000000000001"); !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestNotConfigured(t *testing.T) {
	c := New("", "", "", nil, nil)
	if _, err := c.Lookup(t.Context(), "MQ00000001"); !errors.Is(err, ErrNotConfigured) {
		t.Fatal(err)
	}
}

// Exercise the complete HTTP exchange without a socket, including in sandboxes.
type recorderTransport struct{ handler http.Handler }

func (t recorderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, req)
	return w.Result(), nil
}
