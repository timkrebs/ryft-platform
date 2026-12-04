package storekit

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"testing"
)

const appleRootSHA256 = "63343abfb89a6a03ebb57e9b3f5fa7be7c4f5c756f3017b3a8c488c3653e9179"

func TestAppleRoot(t *testing.T) {
	cert, err := appleRoot()
	if err != nil {
		t.Fatal(err)
	}
	// A self-signed root verifies under its own key: a single wrong byte fails here.
	if err := cert.CheckSignatureFrom(cert); err != nil {
		t.Fatalf("the embedded root's self-signature does not verify (the PEM is wrong): %v", err)
	}
	if err := cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature); err != nil {
		t.Fatalf("self-signature: %v", err)
	}
	if cn := cert.Subject.CommonName; cn != "Apple Root CA - G3" {
		t.Errorf("subject CN %q", cn)
	}
	if o := cert.Subject.Organization; len(o) != 1 || o[0] != "Apple Inc." {
		t.Errorf("subject O %q", o)
	}
	if !bytes.Equal(cert.RawSubject, cert.RawIssuer) {
		t.Error("not self-issued")
	}
	if !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Errorf("not a CA: IsCA %v, key usage %v", cert.IsCA, cert.KeyUsage)
	}
	if cert.SerialNumber.Text(16) != "2dc5fc88d2c54b95" {
		t.Fatal("wrong root serial")
	}
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || pub.Curve != elliptic.P384() {
		t.Errorf("public key %T, want ECDSA P-384", cert.PublicKey)
	}
	sum := sha256.Sum256(cert.Raw)
	if got := hex.EncodeToString(sum[:]); got != appleRootSHA256 {
		t.Errorf("SHA-256 fingerprint %s, pinned %s", got, appleRootSHA256)
	}
}

// One changed byte in the embedded root is caught by the self-signature.
func TestAppleRootTamper(t *testing.T) {
	cert, err := appleRoot()
	if err != nil {
		t.Fatal(err)
	}
	tbs := bytes.Clone(cert.RawTBSCertificate)
	tbs[len(tbs)/2] ^= 0x01
	if err := cert.CheckSignature(cert.SignatureAlgorithm, tbs, cert.Signature); err == nil {
		t.Fatal("a flipped bit still verifies")
	}
}
