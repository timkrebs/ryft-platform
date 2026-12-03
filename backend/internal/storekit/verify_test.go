package storekit_test

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/storekit"
	"github.com/timkrebs/ryft/internal/storekit/storekittest"
)

func TestVerifiedTransaction(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name, step string
		options    storekittest.Options
		change     func(map[string]any, map[string]any)
	}{
		{name: "valid"},
		{name: "wrong root", step: "chain"},
		{name: "two certificates", step: "limits", change: func(h, p map[string]any) { h["x5c"] = h["x5c"].([]string)[:2] }},
		{name: "expired leaf", step: "chain", options: storekittest.Options{LeafEnd: now.Add(-time.Hour)}},
		{name: "valid at signed date", options: storekittest.Options{LeafEnd: now.Add(-time.Hour)}, change: func(h, p map[string]any) { p["signedDate"] = now.Add(-2 * time.Hour).UnixMilli() }},
		{name: "bad signature", step: "signature"},
		{name: "wrong bundle", step: "bundle", change: func(h, p map[string]any) { p["bundleId"] = "other" }},
		{name: "wrong environment", step: "environment", change: func(h, p map[string]any) { p["environment"] = "Xcode" }},
		{name: "unknown product", step: "product", change: func(h, p map[string]any) { p["productId"] = "other" }},
		{name: "alg none", step: "signature", change: func(h, p map[string]any) { h["alg"] = "none" }},
		{name: "P384 leaf", step: "chain", options: storekittest.Options{P384: true}},
		{name: "header limit", step: "limits", change: func(h, p map[string]any) { h["extra"] = strings.Repeat("x", 16<<10) }},
		{name: "certificate limit", step: "limits", change: func(h, p map[string]any) {
			h["x5c"].([]string)[0] = base64.StdEncoding.EncodeToString(make([]byte, 4097))
		}},
		{name: "missing leaf marker", step: "chain", options: storekittest.Options{NoLeafMarker: true}},
		{name: "missing intermediate marker", step: "chain", options: storekittest.Options{NoIntermediateMarker: true}},
		{name: "future signed date", step: "stale", change: func(h, p map[string]any) { p["signedDate"] = now.Add(6 * time.Minute).UnixMilli() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain := storekittest.New(t, now, tc.options)
			root := chain.Root
			if tc.name == "wrong root" {
				root = storekittest.New(t, now, storekittest.Options{}).Root
			}
			v := storekit.WithRoot(root, "dev.timkrebs.ryft", []string{"plus.monthly"})
			h := map[string]any{"alg": "ES256", "x5c": chain.Certificates}
			p := storekittest.Transaction(now)
			if tc.change != nil {
				tc.change(h, p)
			}
			jws := chain.SignHeader(t, h, p)
			if tc.name == "bad signature" {
				jws = jws[:strings.LastIndexByte(jws, '.')+1] + base64.RawURLEncoding.EncodeToString(make([]byte, 64))
			}
			_, err := v.Transaction(jws, now)
			if got := storekit.Step(err); got != tc.step {
				t.Fatalf("step %q, want %q", got, tc.step)
			}
		})
	}
}

// An attacker's CA carrying Apple's intermediate marker, sent as x5c[1] with the pinned root's exact bytes as
// x5c[2]: the root bytes match, but the chain does not verify to it (B2 review SR7).
func TestForeignIntermediateUnderThePinnedRoot(t *testing.T) {
	now := time.Now().UTC()
	pinned := storekittest.New(t, now, storekittest.Options{})
	attacker := storekittest.New(t, now, storekittest.Options{})
	v := storekit.WithRoot(pinned.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	x5c := []string{attacker.Certificates[0], attacker.Certificates[1], pinned.Certificates[2]}
	jws := attacker.SignHeader(t, map[string]any{"alg": "ES256", "x5c": x5c}, storekittest.Transaction(now))
	if _, err := v.Transaction(jws, now); storekit.Step(err) != "chain" {
		t.Fatalf("foreign intermediate: %v", err)
	}
}

func TestKindsAndRenewalIdentity(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	v := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	tx := chain.Sign(t, storekittest.Transaction(now))
	renewal := storekittest.Renewal(now)
	ri := chain.Sign(t, renewal)
	outer := chain.Sign(t, storekittest.Notification(now, tx, ri))
	n, err := v.Notification(outer, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = v.Inner(n, now); err != nil {
		t.Fatal(err)
	}
	if _, err = v.Transaction(outer, now); storekit.Step(err) != "kind" {
		t.Fatal(err)
	}
	if _, err = v.Notification(tx, now); storekit.Step(err) != "kind" {
		t.Fatal(err)
	}
	n.Data.Transaction = ri
	if _, _, err = v.Inner(n, now); storekit.Step(err) != "kind" {
		t.Fatal(err)
	}
	n.Data.Transaction = tx
	renewal["environment"] = "Sandbox"
	n.Data.Renewal = chain.Sign(t, renewal)
	if _, _, err = v.Inner(n, now); storekit.Step(err) != "environment" {
		t.Fatal(err)
	}
}

// The outer envelope's identity comes from data, summary, appData or an external purchase token, in that order,
// and an envelope with none of them, or with another version, is the wrong kind.
func TestNotificationEnvelopes(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	v := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	base := func() map[string]any {
		n := storekittest.Notification(now, "", "")
		delete(n, "data")
		return n
	}
	identity := map[string]any{"bundleId": "dev.timkrebs.ryft", "environment": "Sandbox"}
	for _, tc := range []struct {
		name, step, environment string
		change                  func(map[string]any)
	}{
		{name: "summary", environment: "Sandbox", change: func(n map[string]any) { n["summary"] = identity }},
		{name: "app data", environment: "Sandbox", change: func(n map[string]any) { n["appData"] = identity }},
		{name: "external sandbox", environment: "Sandbox", change: func(n map[string]any) {
			n["externalPurchaseToken"] = map[string]any{"bundleId": "dev.timkrebs.ryft", "externalPurchaseId": "SANDBOX_1"}
		}},
		{name: "external production", environment: "Production", change: func(n map[string]any) {
			n["externalPurchaseToken"] = map[string]any{"bundleId": "dev.timkrebs.ryft", "externalPurchaseId": "1"}
		}},
		{name: "external without a token", step: "kind", change: func(n map[string]any) {
			n["externalPurchaseToken"] = map[string]any{"bundleId": "dev.timkrebs.ryft"}
		}},
		{name: "no identity", step: "kind", change: func(map[string]any) {}},
		{name: "version 1", step: "kind", change: func(n map[string]any) { n["summary"] = identity; n["version"] = "1.0" }},
		{name: "other bundle", step: "bundle", change: func(n map[string]any) {
			n["summary"] = map[string]any{"bundleId": "other", "environment": "Sandbox"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base()
			tc.change(p)
			n, err := v.Notification(chain.Sign(t, p), now)
			if got := storekit.Step(err); got != tc.step {
				t.Fatalf("step %q, want %q", got, tc.step)
			}
			if err == nil && n.Environment != tc.environment {
				t.Fatalf("environment %q, want %q", n.Environment, tc.environment)
			}
			if err == nil {
				if tx, ri, err := v.Inner(n, now); err != nil || tx.ID != "" || ri != nil {
					t.Fatalf("an envelope without data has no inner objects: %+v %+v %v", tx, ri, err)
				}
			}
		})
	}
}

// Inner without signed objects, a transaction from the other environment, and the renewal's own checks.
func TestInnerAndRenewalChecks(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	v := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	n, err := v.Notification(chain.Sign(t, storekittest.Notification(now, "", "")), now)
	if err != nil {
		t.Fatal(err)
	}
	if tx, ri, err := v.Inner(n, now); err != nil || tx.ID != "" || ri != nil {
		t.Fatalf("empty data: %+v %+v %v", tx, ri, err)
	}
	sandbox := storekittest.Transaction(now)
	sandbox["environment"] = "Sandbox"
	n.Data.Transaction = chain.Sign(t, sandbox)
	if _, _, err := v.Inner(n, now); storekit.Step(err) != "environment" {
		t.Fatalf("a sandbox transaction in a production envelope: %v", err)
	}
	n.Data.Transaction = chain.Sign(t, storekittest.Transaction(now))
	if tx, ri, err := v.Inner(n, now); err != nil || tx.ID != "2" || ri != nil {
		t.Fatalf("a transaction without renewal: %+v %+v %v", tx, ri, err)
	}

	tx, err := v.Transaction(chain.Sign(t, storekittest.Transaction(now)), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, step string
		change     func(map[string]any)
	}{
		{name: "other product", step: "product", change: func(r map[string]any) { r["productId"] = "other" }},
		{name: "auto-renew status 2", step: "kind", change: func(r map[string]any) { r["autoRenewStatus"] = 2 }},
		{name: "no auto-renew status", step: "kind", change: func(r map[string]any) { delete(r, "autoRenewStatus") }},
		{name: "other purchase", step: "kind", change: func(r map[string]any) { r["originalTransactionId"] = "9" }},
		{name: "valid", change: func(map[string]any) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := storekittest.Renewal(now)
			tc.change(r)
			ri, err := v.Renewal(chain.Sign(t, r), tx, now)
			if got := storekit.Step(err); got != tc.step {
				t.Fatalf("step %q, want %q", got, tc.step)
			}
			if err == nil && (ri == nil || ri.OriginalID != "1") {
				t.Fatalf("renewal %+v", ri)
			}
		})
	}
	other := storekittest.Renewal(now)
	other["productId"] = "other"
	if ri, err := v.PurchaseRenewal(chain.Sign(t, other), tx, now); err != nil || ri == nil || ri.Product != "other" {
		t.Fatalf("PurchaseRenewal keeps another product for the caller to filter: %+v %v", ri, err)
	}
	if _, err := v.Renewal("x.y", tx, now); storekit.Step(err) != "malformed" {
		t.Fatalf("a malformed renewal: %v", err)
	}

	p := storekittest.Transaction(now)
	p["productId"] = "lifetime.other"
	if got, err := v.Purchase(chain.Sign(t, p), now); err != nil || v.HasProduct(got.Product) {
		t.Fatalf("Purchase verifies another product and HasProduct refuses it: %+v %v", got, err)
	}
	delete(p, "purchaseDate")
	if _, err := v.Purchase(chain.Sign(t, p), now); storekit.Step(err) != "kind" {
		t.Fatalf("a transaction without a purchase date: %v", err)
	}
	if storekit.Step(nil) != "" {
		t.Fatal("Step(nil)")
	}
}

// New pins Apple Root CA - G3: an ephemeral chain does not verify under it.
func TestNewUsesThePinnedRoot(t *testing.T) {
	now := time.Now()
	v, err := storekit.New("dev.timkrebs.ryft", []string{"plus.monthly"})
	if err != nil {
		t.Fatal(err)
	}
	chain := storekittest.New(t, now, storekittest.Options{})
	if _, err := v.Transaction(chain.Sign(t, storekittest.Transaction(now)), now); storekit.Step(err) != "chain" {
		t.Fatalf("an ephemeral chain under the pinned root: %v", err)
	}
}

// A signature segment of the 86 characters a 64-byte signature takes, which decodes to fewer bytes because
// base64 decoding skips line breaks, is a refused signature and never a slice out of range (RFT-144 Codex r1 X5).
func TestShortDecodedSignatureIsRefusedNotAPanic(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	v := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	transaction := chain.Sign(t, storekittest.Transaction(now))
	notification := chain.Sign(t, storekittest.Notification(now, "", ""))
	if _, err := v.Transaction(transaction, now); err != nil {
		t.Fatalf("setup: the unaltered transaction must verify: %v", err)
	}
	if _, err := v.Notification(notification, now); err != nil {
		t.Fatalf("setup: the unaltered notification must verify: %v", err)
	}
	withSignature := func(jws, sig string) string { return jws[:strings.LastIndexByte(jws, '.')+1] + sig }
	for _, tc := range []struct {
		name     string
		sig      string
		decodedN int
	}{
		{"15 bytes", strings.Repeat("A", 20) + strings.Repeat("\n", 66), 15},
		{"31 bytes", strings.Repeat("A", 42) + strings.Repeat("\n", 44), 31},
		{"no bytes", strings.Repeat("\r\n", 43), 0},
	} {
		if len(tc.sig) != base64.RawURLEncoding.EncodedLen(64) {
			t.Fatalf("setup %s: the segment is %d characters, want %d", tc.name, len(tc.sig), base64.RawURLEncoding.EncodedLen(64))
		}
		if got, err := base64.RawURLEncoding.DecodeString(tc.sig); err != nil || len(got) != tc.decodedN {
			t.Fatalf("setup %s: decodes to %d bytes (%v), want %d", tc.name, len(got), err, tc.decodedN)
		}
		for kind, verify := range map[string]func(jws string) error{
			"transaction":  func(jws string) error { _, err := v.Transaction(jws, now); return err },
			"notification": func(jws string) error { _, err := v.Notification(jws, now); return err },
		} {
			jws := transaction
			if kind == "notification" {
				jws = notification
			}
			t.Run(tc.name+" "+kind, func(t *testing.T) {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("verify panicked: %v", r)
					}
				}()
				if got := storekit.Step(verify(withSignature(jws, tc.sig))); got != "signature" {
					t.Fatalf("step %q, want %q", got, "signature")
				}
			})
		}
	}
}

func TestRevocationDateIsKeptIndependentlyOfRevocationType(t *testing.T) {
	now := time.Now()
	chain := storekittest.New(t, now, storekittest.Options{})
	v := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	for _, marker := range []any{"first", "second", "third", "fourth", nil} {
		p := storekittest.Transaction(now)
		p["revocationType"] = marker
		p["revocationDate"] = now.UnixMilli()
		result, err := v.Transaction(chain.Sign(t, p), now)
		if err != nil || result.RevocationDate != now.UnixMilli() {
			t.Fatalf("revocation date was lost with type %v: %v", marker, err)
		}
	}
}
