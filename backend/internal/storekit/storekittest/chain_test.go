package storekittest_test

import (
	"crypto/elliptic"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/storekit"
	"github.com/timkrebs/ryft/internal/storekit/storekittest"
)

// The helper's chains and fixtures are what the verifier's, the client's and the routes' tests rely on: a default
// chain signs a notification whose inner transaction and renewal verify, and each option breaks what it names.
func TestChainAndFixtures(t *testing.T) {
	now := time.Now().UTC()
	chain := storekittest.New(t, now, storekittest.Options{})
	if len(chain.Certificates) != 3 || chain.Root == nil || chain.Key.Curve != elliptic.P256() {
		t.Fatalf("chain %d certificates, root %v", len(chain.Certificates), chain.Root)
	}
	v := storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	tx := chain.Sign(t, storekittest.Transaction(now))
	ri := chain.Sign(t, storekittest.Renewal(now))
	n, err := v.Notification(chain.Sign(t, storekittest.Notification(now, tx, ri)), now)
	if err != nil || n.Type != "DID_RENEW" || n.Environment != "Production" {
		t.Fatalf("notification %+v: %v", n, err)
	}
	got, renewal, err := v.Inner(n, now)
	if err != nil || got.ID != "2" || got.OriginalID != "1" || renewal == nil || *renewal.AutoRenewStatus != 1 {
		t.Fatalf("inner %+v %+v: %v", got, renewal, err)
	}

	for name, options := range map[string]storekittest.Options{
		"no leaf marker":         {NoLeafMarker: true},
		"no intermediate marker": {NoIntermediateMarker: true},
		"P-384 leaf":             {P384: true},
		"leaf ended":             {LeafEnd: now.Add(-time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			c := storekittest.New(t, now, options)
			v := storekit.WithRoot(c.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
			if _, err := v.Transaction(c.Sign(t, storekittest.Transaction(now)), now); storekit.Step(err) != "chain" {
				t.Fatalf("step %q, want chain", storekit.Step(err))
			}
		})
	}
}
