package plus

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// TestEntitlementRulesD362 has one row per line of plan 15.4. Some rows are decided before the facts reach this
// function (D377, "Where the order of versions lives"), so here they only show that the stored result yields the
// right Plus. Their behaviour is pinned elsewhere:
//   - duplicate: cmd/api TestPlusWebhookCommitPrivacyAndProcessing (notificationUUID).
//   - out of order, refund reversed: store TestPlusRefundReversalSurvivesRestoreOfTheRevocation (versions by signedDate).
//   - restore re-signs old transaction: store TestPlusTokenAndAtomicBinding (an old period never moves a binding).
//   - unknown type: cmd/api TestPlusWebhookInvalidUnknownDBAndLogPrivacy (stored as ignored, no facts).
//   - unlinked: cmd/api TestPlusTransactionsVerifyAndStoreBeforeOwnerAnswer (409 plus_unlinked, no binding).
//   - no history Apple refunded: cmd/api TestPlusNoHistoryAndProvisionalExpiry.
//   - sandbox rollout only: cmd/api TestPlusSandboxAllowlistAndReadIsolation (the sandbox tester table decides).
//   - merge, deletion: store TestPlusLifecycleMergeDeleteAndOperatorExport.
func TestEntitlementRulesD362(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	later := now.Add(time.Hour)
	base := model.PlusPeriod{ID: "2", PurchaseAt: now.Add(-time.Hour), SignedAt: now, ExpiresAt: &later, Ownership: "PURCHASED", Environment: "production", Product: "plus", Confirmed: true, RenewalConfirmed: true}
	expired := now
	longGrant := now.Add(24 * time.Hour)
	for _, tc := range []struct {
		name                 string
		change               func(*model.PlusPeriod, *model.PlusRenewal, *Settings)
		grant                *time.Time
		active, grace, renew bool
		source               string
	}{
		{name: "purchase", active: true, renew: true, source: "app_store"},
		{name: "renewal", active: true, renew: true, source: "app_store"},
		{name: "resubscribe", active: true, renew: true, source: "app_store"},
		{name: "grace", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) {
			p.ExpiresAt = &expired
			r.GraceEnd = &later
			r.WillRenew = true
			r.BillingRetry = true
		}, active: true, grace: true, renew: true, source: "app_store"},
		{name: "grace end", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) {
			p.ExpiresAt = &expired
			r.GraceEnd = &expired
			r.BillingRetry = true
		}},
		{name: "sandbox accepted locally", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) {
			p.Environment = "sandbox"
			s.Sandbox = "accept"
		}, active: true, renew: true, source: "app_store"},
		{name: "billing retry without grace", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { r.BillingRetry = true }},
		{name: "one second before expiry", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) {
			end := now.Add(time.Second)
			p.ExpiresAt = &end
		}, active: true, renew: true, source: "app_store"},
		{name: "expiry at exact instant", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.ExpiresAt = &expired }},
		{name: "refund", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.RevokedAt = &expired }},
		{name: "refund reversed", active: true, renew: true, source: "app_store"},
		{name: "revoke all types", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.RevokedAt = &expired }},
		{name: "auto renew off", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { r.SignedAt = now }, active: true, source: "app_store"},
		{name: "renewal unknown", active: true, renew: true, source: "app_store"},
		{name: "family sharing", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.Ownership = "FAMILY_SHARED" }},
		{name: "assigned", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.Ownership = "ASSIGNED" }},
		{name: "sandbox refused", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) {
			p.Environment = "sandbox"
			s.Sandbox = "refuse"
			s.Listed = true
		}},
		{name: "sandbox allowlisted", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) {
			p.Environment = "sandbox"
			s.Listed = true
		}, active: true, renew: true, source: "app_store"},
		{name: "sandbox off list", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.Environment = "sandbox" }},
		{name: "sandbox rollout only", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.Environment = "sandbox" }},
		{name: "production unaffected", active: true, renew: true, source: "app_store"},
		{name: "unlinked"},
		{name: "no history Apple refunded", change: func(p *model.PlusPeriod, r *model.PlusRenewal, s *Settings) { p.Status = 5 }},
		{name: "unknown type", active: true, renew: true, source: "app_store"},
		{name: "duplicate", active: true, renew: true, source: "app_store"},
		{name: "out of order", active: true, renew: true, source: "app_store"},
		{name: "restore re-signs old transaction", active: true, renew: true, source: "app_store"},
		{name: "grant", grant: &longGrant, active: true, source: "grant"},
		{name: "grant and purchase", grant: &longGrant, active: true, renew: true, source: "app_store"},
		{name: "merge", grant: &longGrant, active: true, renew: true, source: "app_store"},
		{name: "deletion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, r, s := base, model.PlusRenewal{}, Settings{Sandbox: "allowlist"}
			if tc.change != nil {
				tc.change(&p, &r, &s)
			}
			periods := []model.PlusPeriod{p}
			switch tc.name {
			case "grant", "deletion", "unlinked":
				periods = nil
			case "renewal", "resubscribe", "restore re-signs old transaction":
				old := p
				old.ID = "1"
				old.PurchaseAt = p.PurchaseAt.Add(-time.Hour)
				old.SignedAt = now.Add(time.Minute)
				old.RevokedAt = &expired
				periods = append(periods, old)
			case "refund reversed", "out of order":
				old := p
				old.SignedAt = now.Add(-time.Minute)
				old.RevokedAt = &expired
				periods = append(periods, old)
			case "duplicate":
				periods = append(periods, p)
			}
			got := Entitlement([]model.PlusPurchase{{Periods: periods, Renewal: r}}, tc.grant, s, now)
			if got.Active != tc.active || got.InGrace != tc.grace || got.WillRenew != tc.renew || (got.Source != nil && *got.Source != tc.source) || (got.Source == nil && tc.source != "") {
				t.Fatalf("unexpected entitlement %+v", got)
			}
			if tc.active {
				want := later
				if tc.grant != nil {
					want = *tc.grant
				}
				if tc.name == "one second before expiry" {
					want = now.Add(time.Second)
				}
				if got.ExpiresAt == nil || !got.ExpiresAt.Equal(want) {
					t.Fatalf("expiry %v, want %v", got.ExpiresAt, want)
				}
			}
		})
	}
}

func TestTransactionAnswerOrderD365(t *testing.T) {
	now := time.Now()
	end := now.Add(-time.Second)
	period := model.PlusPeriod{Ownership: "PURCHASED", Environment: "production", ExpiresAt: &end}
	for _, tc := range []struct {
		name             string
		valid            bool
		ownership, owner string
		confirmed        bool
		want             Answer
	}{
		{"1 verify", false, "PURCHASED", "other", false, Invalid},
		{"2 family sharing", true, "FAMILY_SHARED", "", false, NoUnlock},
		{"3 other account before confirmation", true, "PURCHASED", "other", false, OtherAccount},
		{"3 unlinked", true, "PURCHASED", "", false, Unlinked},
		{"4 provisional expiry", true, "PURCHASED", "self", true, AskApple},
		{"5 bind", true, "PURCHASED", "self", true, Bind},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := period
			p.Ownership = tc.ownership
			p.Confirmed = tc.confirmed
			if tc.want == Bind {
				p.ExpiresAt = nil
			}
			if got := TransactionAnswer(tc.valid, p, model.PlusRenewal{}, Settings{}, tc.owner == "self", tc.owner != "", now); got != tc.want {
				t.Fatal(got)
			}
		})
	}
}

func TestRenewalForKeepsOnlyInfoSignedForThePeriod(t *testing.T) {
	start := time.Unix(1800000000, 0).UTC()
	grace := start.Add(time.Hour)
	p := model.PlusPeriod{PurchaseAt: start}
	for _, tc := range []struct {
		name string
		r    model.PlusRenewal
		kept bool
	}{
		{"none known", model.PlusRenewal{}, true}, // the zero renewal stays the zero renewal
		{"signed before the period", model.PlusRenewal{SignedAt: start.Add(-time.Nanosecond), WillRenew: true, BillingRetry: true, GraceEnd: &grace}, false},
		{"signed at its start", model.PlusRenewal{SignedAt: start, BillingRetry: true, GraceEnd: &grace}, true},
		{"signed during it", model.PlusRenewal{SignedAt: start.Add(time.Minute), WillRenew: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RenewalFor(p, tc.r)
			if tc.kept && (got.SignedAt != tc.r.SignedAt || got.WillRenew != tc.r.WillRenew || got.BillingRetry != tc.r.BillingRetry || got.GraceEnd != tc.r.GraceEnd) {
				t.Fatalf("renewal info of the period was dropped: %+v", got)
			}
			if !tc.kept && (!got.SignedAt.IsZero() || got.WillRenew || got.BillingRetry || got.GraceEnd != nil) {
				t.Fatalf("renewal info of an earlier period was kept: %+v", got)
			}
		})
	}
}

func TestMay(t *testing.T) {
	features := map[string]bool{"coach.note": true, "coach.ask": false}
	if May(model.Plus{}, features, "coach.note") || !May(model.Plus{Active: true}, features, "coach.note") ||
		!May(model.Plus{}, features, "coach.ask") || May(model.Plus{Active: true}, features, "missing") {
		t.Fatal("wrong gate decision")
	}
}

// Renewal info counts only for the period that was current when Apple signed it (renewal SignedAt >= the
// period's PurchaseAt, RFT-144 Codex r1 X2): billing retry recorded for the period before is not this
// period's. Until renewal info for the period is known, a subscription in its period counts as renewing.
func TestRenewalInfoBelongsToItsPeriod(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	later, past := now.Add(time.Hour), now.Add(-30*time.Minute)
	t2 := model.PlusPeriod{ID: "3", PurchaseAt: now.Add(-time.Hour), SignedAt: now, ExpiresAt: &later, Ownership: "PURCHASED",
		Environment: "production", Product: "plus", Confirmed: true, RenewalConfirmed: true}
	for _, tc := range []struct {
		name    string
		renewal model.PlusRenewal
		active  bool
		status  string
	}{
		{"renewal signed before the period, grace over", model.PlusRenewal{SignedAt: t2.PurchaseAt.Add(-time.Minute), BillingRetry: true, GraceEnd: &past}, true, "active"},
		{"renewal signed before the period, no grace", model.PlusRenewal{SignedAt: t2.PurchaseAt.Add(-2 * time.Hour), BillingRetry: true}, true, "active"},
		{"renewal signed after the period start", model.PlusRenewal{SignedAt: now, BillingRetry: true}, false, "billing_retry"},
		{"renewal signed at the period start", model.PlusRenewal{SignedAt: t2.PurchaseAt, BillingRetry: true}, false, "billing_retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Settings{Sandbox: "allowlist"}
			if got := Status(t2, tc.renewal, s, now); got != tc.status {
				t.Fatalf("status %q, want %q", got, tc.status)
			}
			got := Entitlement([]model.PlusPurchase{{Periods: []model.PlusPeriod{t2}, Renewal: tc.renewal}}, nil, s, now)
			if got.Active != tc.active || got.InGrace {
				t.Fatalf("entitlement %+v, want active %v and no grace", got, tc.active)
			}
			if tc.active && !got.WillRenew {
				t.Fatalf("an earlier renewal info is ignored as if none were known: will_renew %+v", got)
			}
		})
	}
}

func TestSandboxModes(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	expires := now.Add(time.Hour)
	for _, tc := range []struct {
		mode                           string
		sandboxUnlisted, sandboxListed bool
	}{
		{"refuse", false, false},
		{"allowlist", false, true},
		{"beta", true, true},
		{"accept", true, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			for _, row := range []struct {
				environment    string
				listed, active bool
			}{
				{"production", false, true},
				{"production", true, true},
				{"sandbox", false, tc.sandboxUnlisted},
				{"sandbox", true, tc.sandboxListed},
			} {
				facts := []model.PlusPurchase{{Periods: []model.PlusPeriod{{
					ID: "1", Environment: row.environment, Ownership: "PURCHASED", Confirmed: true, ExpiresAt: &expires,
				}}}}
				got := Entitlement(facts, nil, Settings{Sandbox: tc.mode, Listed: row.listed}, now)
				if got.Active != row.active {
					t.Errorf("%s (listed = %t): active = %t, want %t", row.environment, row.listed, got.Active, row.active)
				} else if row.active && (got.Environment == nil || *got.Environment != row.environment) {
					t.Errorf("active entitlement has wrong environment: %+v", got)
				}
			}
		})
	}
}
