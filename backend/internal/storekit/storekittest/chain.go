package storekittest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"testing"
	"time"
)

// Chain contains an ephemeral root, signing chain and leaf key.
type Chain struct {
	Root         *x509.Certificate
	Certificates []string
	Key          *ecdsa.PrivateKey
}

// Options controls test chain variations.
type Options struct {
	NoLeafMarker, NoIntermediateMarker, P384 bool
	LeafEnd                                  time.Time
}

// New generates a root, intermediate and leaf for a test.
func New(t testing.TB, now time.Time, options Options) Chain {
	t.Helper()
	var chain Chain
	var parent *x509.Certificate
	var parentKey *ecdsa.PrivateKey
	for i := range 3 {
		curve := elliptic.P256()
		if i == 2 && options.P384 {
			curve = elliptic.P384()
		}
		key, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{
			SerialNumber: big.NewInt(int64(i) + 1), Subject: pkix.Name{CommonName: []string{"root", "intermediate", "leaf"}[i]},
			NotBefore: now.AddDate(0, 0, -90), NotAfter: now.AddDate(0, 0, 90),
			BasicConstraintsValid: true, IsCA: i < 2, KeyUsage: x509.KeyUsageDigitalSignature,
		}
		if cert.IsCA {
			cert.KeyUsage |= x509.KeyUsageCertSign
		}
		if i == 1 && !options.NoIntermediateMarker {
			cert.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}, Value: []byte{5, 0}}}
		}
		if i == 2 && !options.NoLeafMarker {
			cert.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}, Value: []byte{5, 0}}}
		}
		if i == 2 && !options.LeafEnd.IsZero() {
			cert.NotAfter = options.LeafEnd
		}
		if parent == nil {
			parent, parentKey = cert, key
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, parent, &key.PublicKey, parentKey)
		if err != nil {
			t.Fatal(err)
		}
		parent, err = x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		parentKey = key
		if i == 0 {
			chain.Root = parent
		}
		chain.Certificates = append([]string{base64.StdEncoding.EncodeToString(der)}, chain.Certificates...)
		chain.Key = key
	}
	return chain
}

// Sign signs a payload with the generated chain.
func (c Chain) Sign(t testing.TB, payload any) string {
	t.Helper()
	return c.SignHeader(t, map[string]any{"alg": "ES256", "x5c": c.Certificates}, payload)
}

// SignHeader signs a payload with a custom protected header.
func (c Chain) SignHeader(t testing.TB, header, payload any) string {
	t.Helper()
	encode := func(value any) string {
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	input := encode(header) + "." + encode(payload)
	hash := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, c.Key, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	size := (c.Key.Params().BitSize + 7) / 8
	sig := make([]byte, size*2)
	r.FillBytes(sig[:size])
	s.FillBytes(sig[size:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// Transaction returns the default verified-purchase fixture fields.
func Transaction(now time.Time) map[string]any {
	return map[string]any{"signedDate": now.UnixMilli(), "transactionId": "2", "originalTransactionId": "1",
		"bundleId": "dev.timkrebs.ryft", "environment": "Production", "productId": "plus.monthly",
		"type": "Auto-Renewable Subscription", "inAppOwnershipType": "PURCHASED",
		"purchaseDate": now.Add(-time.Hour).UnixMilli(), "expiresDate": now.Add(time.Hour).UnixMilli()}
}

// Renewal returns a fixture without a bundle ID.
func Renewal(now time.Time) map[string]any {
	return map[string]any{"signedDate": now.UnixMilli(), "originalTransactionId": "1", "environment": "Production",
		"productId": "plus.monthly", "autoRenewStatus": 1}
}

// Notification returns a V2 notification with the specified nested data.
func Notification(now time.Time, transaction, renewal string) map[string]any {
	return map[string]any{"signedDate": now.UnixMilli(), "notificationUUID": "00000000-0000-4000-8000-000000000001",
		"notificationType": "DID_RENEW", "version": "2.0", "data": map[string]any{"bundleId": "dev.timkrebs.ryft",
			"environment": "Production", "signedTransactionInfo": transaction, "signedRenewalInfo": renewal}}
}
