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
