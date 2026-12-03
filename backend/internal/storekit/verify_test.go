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
