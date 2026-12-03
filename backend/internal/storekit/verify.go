package storekit

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
)

// Apple Root CA - G3 (D363).
//
//go:embed apple_root_g3.pem
var rootPEM []byte

type refusal string

func (e refusal) Error() string { return string(e) }

// Step returns a bounded verification failure label.
func Step(err error) string {
	if err == nil {
		return ""
	}
	var step refusal
	if errors.As(err, &step) {
		return string(step)
	}
	return "malformed"
}

func appleRoot() (*x509.Certificate, error) {
	block, _ := pem.Decode(rootPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, refusal("chain")
	}
	return x509.ParseCertificate(block.Bytes)
}

// Verifier checks signed data against one pinned root and app identity.
type Verifier struct {
	root     *x509.Certificate
	roots    *x509.CertPool
	bundle   string
	products []string
}

// New opens the verifier with Apple Root CA - G3.
func New(bundle string, products []string) (*Verifier, error) {
	root, err := appleRoot()
	if err != nil {
		return nil, err
	}
	return WithRoot(root, bundle, products), nil
}

// WithRoot sets the root explicitly for tests with ephemeral certificate chains.
func WithRoot(root *x509.Certificate, bundle string, products []string) *Verifier {
	pool := x509.NewCertPool()
	pool.AddCert(root)
	return &Verifier{root, pool, bundle, slices.Clone(products)}
}

// Transaction holds the allowed facts from an App Store transaction.
type Transaction struct {
	ID             string `json:"transactionId"`
	OriginalID     string `json:"originalTransactionId"`
	Bundle         string `json:"bundleId"`
	Environment    string `json:"environment"`
	Product        string `json:"productId"`
	Type           string `json:"type"`
	Ownership      string `json:"inAppOwnershipType"`
	Token          string `json:"appAccountToken"`
	SignedDate     int64  `json:"signedDate"`
	PurchaseDate   int64  `json:"purchaseDate"`
	ExpiresDate    int64  `json:"expiresDate"`
	RevocationDate int64  `json:"revocationDate"`
}

// Renewal holds the allowed facts from App Store renewal information.
type Renewal struct {
	OriginalID      string `json:"originalTransactionId"`
	Environment     string `json:"environment"`
	Product         string `json:"productId"`
	AutoRenewStatus *int   `json:"autoRenewStatus"`
	BillingRetry    bool   `json:"isInBillingRetryPeriod"`
	GraceEnd        int64  `json:"gracePeriodExpiresDate"`
	SignedDate      int64  `json:"signedDate"`
}

// Identity identifies the app and environment in the signed data.
type Identity struct {
	Bundle      string `json:"bundleId"`
	Environment string `json:"environment"`
}

// Notification holds the verified outer envelope until its inner objects are checked.
type Notification struct {
	ID         string `json:"notificationUUID"`
	Type       string `json:"notificationType"`
	Subtype    string `json:"subtype"`
	Version    string `json:"version"`
	SignedDate int64  `json:"signedDate"`
	Data       *struct {
		Identity
		Transaction string `json:"signedTransactionInfo"`
		Renewal     string `json:"signedRenewalInfo"`
	} `json:"data"`
	Summary  *Identity `json:"summary"`
	AppData  *Identity `json:"appData"`
	External *struct {
		Bundle string `json:"bundleId"`
		Token  string `json:"externalPurchaseId"`
	} `json:"externalPurchaseToken"`
	Environment string `json:"-"`
}

// Transaction verifies a signed transaction for a configured Plus product.
func (v *Verifier) Transaction(jws string, now time.Time) (Transaction, error) {
	tx, err := v.Purchase(jws, now)
	if err == nil && !v.HasProduct(tx.Product) {
		err = refusal("product")
	}
	return tx, err
}

// Purchase verifies even non-Plus products for order lookup. Callers must filter by HasProduct.
func (v *Verifier) Purchase(jws string, now time.Time) (Transaction, error) {
	var tx Transaction
	if err := v.verify(jws, now, &tx); err != nil {
		return tx, err
	}
	if tx.ID == "" || tx.OriginalID == "" || tx.Bundle == "" || tx.Type == "" || tx.Ownership == "" || tx.Product == "" || tx.PurchaseDate <= 0 || (tx.Type == "Auto-Renewable Subscription" && tx.ExpiresDate <= 0) {
		return tx, refusal("kind")
	}
	return tx, v.identity(Identity{tx.Bundle, tx.Environment})
}

// HasProduct reports whether an offered or retired Plus product is configured.
func (v *Verifier) HasProduct(product string) bool { return slices.Contains(v.products, product) }

// Renewal verifies optional renewal information and checks its transaction identity.
func (v *Verifier) Renewal(jws string, tx Transaction, now time.Time) (*Renewal, error) {
	ri, err := v.PurchaseRenewal(jws, tx, now)
	if err == nil && ri != nil && !v.HasProduct(ri.Product) {
		return nil, refusal("product")
	}
	return ri, err
}

// PurchaseRenewal verifies the pair's identity even for another product in
// a status response. The caller filters the product before it applies facts.
func (v *Verifier) PurchaseRenewal(jws string, tx Transaction, now time.Time) (*Renewal, error) {
	if jws == "" {
		return nil, nil
	}
	var ri Renewal
	if err := v.verify(jws, now, &ri); err != nil {
		return nil, err
	}
	if ri.OriginalID == "" || ri.Product == "" || ri.AutoRenewStatus == nil ||
		(*ri.AutoRenewStatus != 0 && *ri.AutoRenewStatus != 1) || ri.OriginalID != tx.OriginalID {
		return nil, refusal("kind")
	}
	if ri.Environment != tx.Environment {
		return nil, refusal("environment")
	}
	return &ri, nil
}

// Notification verifies the outer App Store notification.
func (v *Verifier) Notification(jws string, now time.Time) (Notification, error) {
	var n Notification
	if err := v.verify(jws, now, &n); err != nil {
		return n, err
	}
	if n.Type == "" || n.ID == "" || n.Version != "2.0" {
		return n, refusal("kind")
	}
	var identity Identity
	switch {
	case n.Data != nil:
		identity = n.Data.Identity
	case n.Summary != nil:
		identity = *n.Summary
	case n.AppData != nil:
		identity = *n.AppData
	case n.External != nil && n.External.Token != "":
		environment := "Production"
		if strings.HasPrefix(n.External.Token, "SANDBOX") {
			environment = "Sandbox"
		}
		identity = Identity{n.External.Bundle, environment}
	default:
		return n, refusal("kind")
	}
	n.Environment = identity.Environment
	return n, v.identity(identity)
}

// Inner verifies the nested objects and checks that they belong to the same purchase.
func (v *Verifier) Inner(n Notification, now time.Time) (Transaction, *Renewal, error) {
	if n.Data == nil {
		return Transaction{}, nil, nil
	}
	if n.Data.Transaction == "" && n.Data.Renewal == "" {
		return Transaction{}, nil, nil
	}
	tx, err := v.Transaction(n.Data.Transaction, now)
	if err != nil {
		return tx, nil, err
	}
	if tx.Environment != n.Environment {
		return Transaction{}, nil, refusal("environment")
	}
	ri, err := v.Renewal(n.Data.Renewal, tx, now)
	return tx, ri, err
}

func (v *Verifier) identity(id Identity) error {
	if id.Bundle != v.bundle {
		return refusal("bundle")
	}
	if id.Environment != "Production" && id.Environment != "Sandbox" {
		return refusal("environment")
	}
	return nil
}

var leafMarker = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
var intermediateMarker = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}

func marked(cert *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, extension := range cert.Extensions {
		if extension.Id.Equal(oid) {
			return true
		}
	}
	return false
}

func (v *Verifier) verify(jws string, now time.Time, dst any) error {
	headerPart, rest, ok := strings.Cut(jws, ".")
	payloadPart, sigPart, split := strings.Cut(rest, ".")
	if !ok || !split || strings.Contains(sigPart, ".") {
		return refusal("malformed")
	}
	const headerLimit = 16 << 10
	const certLimit = 4 << 10
	if base64.RawURLEncoding.DecodedLen(len(headerPart)) > headerLimit {
		return refusal("limits")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(headerPart)
	var header struct {
		Alg   string   `json:"alg"`
		Chain []string `json:"x5c"`
	}
	if err != nil || json.Unmarshal(headerBytes, &header) != nil {
		return refusal("malformed")
	}
	if header.Alg != "ES256" {
		return refusal("signature")
	}
	if len(header.Chain) != 3 {
		return refusal("limits")
	}
	var certs [3]*x509.Certificate
	for i, part := range header.Chain {
		if len(part) > base64.StdEncoding.EncodedLen(certLimit) {
			return refusal("limits")
		}
		der, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			return refusal("chain")
		}
		if len(der) > certLimit {
			return refusal("limits")
		}
		certs[i], err = x509.ParseCertificate(der)
		if err != nil {
			return refusal("chain")
		}
	}
	leaf, intermediate := certs[0], certs[1]
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() || !bytes.Equal(certs[2].Raw, v.root.Raw) || !marked(leaf, leafMarker) || !marked(intermediate, intermediateMarker) {
		return refusal("chain")
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadPart)
	var dates struct {
		Signed int64 `json:"signedDate"`
	}
	if err != nil || json.Unmarshal(payload, &dates) != nil || dates.Signed <= 0 {
		return refusal("malformed")
	}
	signedAt := time.UnixMilli(dates.Signed)
	pool := x509.NewCertPool()
	pool.AddCert(intermediate)
	chains, err := leaf.Verify(x509.VerifyOptions{Roots: v.roots, Intermediates: pool, CurrentTime: signedAt, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
	if err != nil || !slices.ContainsFunc(chains, func(c []*x509.Certificate) bool { return len(c) == 3 && c[1].Equal(intermediate) }) {
		return refusal("chain")
	}
	if len(sigPart) != base64.RawURLEncoding.EncodedLen(64) {
		return refusal("signature")
	}
	// The decoder skips line breaks, so the encoded length does not fix the decoded one: check it before slicing.
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil || len(sig) != 64 {
		return refusal("signature")
	}
	digest := sha256.Sum256([]byte(headerPart + "." + payloadPart))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return refusal("signature")
	}
	if signedAt.After(now.Add(5 * time.Minute)) {
		return refusal("stale")
	}
	if json.Unmarshal(payload, dst) != nil {
		return refusal("kind")
	}
	return nil
}
