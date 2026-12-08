package plus

import (
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// Settings supplies the sandbox policy and the account’s sandbox tester membership (D364, amended by D414).
type Settings struct {
	Sandbox string
	Listed  bool
}

// Counts checks ownership and the sandbox policy for a period.
func (s Settings) Counts(p model.PlusPeriod) bool {
	return p.Ownership == "PURCHASED" && (p.Environment == "production" ||
		(p.Environment == "sandbox" && (s.Sandbox == "accept" || s.Sandbox == "beta" || (s.Sandbox == "allowlist" && s.Listed))))
}

// Current selects the current period by purchase date, then transaction ID.
func Current(periods []model.PlusPeriod) model.PlusPeriod {
	var current model.PlusPeriod
	for _, p := range periods {
		if current.ID == "" || p.PurchaseAt.After(current.PurchaseAt) ||
			(p.PurchaseAt.Equal(current.PurchaseAt) && (p.ID > current.ID || (p.ID == current.ID && p.SignedAt.After(current.SignedAt)))) {
			current = p
		}
	}
	return current
}

// RenewalFor returns the renewal info that describes the period p: the info Apple signed while p was current.
// Info signed before p began belongs to an earlier period (a billing retry of the one before, say), so it counts
// as unknown, the zero renewal (D365, RFT-144 Codex r1 X2).
func RenewalFor(p model.PlusPeriod, r model.PlusRenewal) model.PlusRenewal {
	if !r.SignedAt.IsZero() && r.SignedAt.Before(p.PurchaseAt) {
		return model.PlusRenewal{}
	}
	return r
}

// Status classifies a purchase period for the entitlement and the operator read.
func Status(p model.PlusPeriod, r model.PlusRenewal, s Settings, now time.Time) string {
	r = RenewalFor(p, r)
	switch {
	case !s.Counts(p):
		return "not_counted"
	case p.RevokedAt != nil || p.Status == 5:
		return "revoked"
	case !p.Confirmed:
		return "not_counted"
	case p.Status == 2:
		return "expired"
	case p.Status == 3:
		return "billing_retry"
	case p.Status == 4 && p.RenewalConfirmed && r.GraceEnd != nil && r.GraceEnd.After(now):
		return "grace"
	case p.Status == 4:
		return "expired"
	case (p.ExpiresAt == nil || p.ExpiresAt.After(now)) && !r.BillingRetry:
		return "active"
	case p.RenewalConfirmed && r.GraceEnd != nil && r.GraceEnd.After(now):
		return "grace"
	case r.BillingRetry:
		return "billing_retry"
	default:
		return "expired"
	}
}

// Entitlement computes the account’s current entitlement from the selected periods and grant.
func Entitlement(purchases []model.PlusPurchase, grant *time.Time, settings Settings, now time.Time) model.Plus {
	var result model.Plus
	source := "app_store"
	for _, purchase := range purchases {
		if purchase.TokenConflicts {
			continue
		}
		p := Current(purchase.Periods)
		r := RenewalFor(p, purchase.Renewal)
		status := Status(p, r, settings, now)
		if status != "active" && status != "grace" {
			continue
		}
		end := p.ExpiresAt
		if status == "grace" {
			end = r.GraceEnd
		}
		if result.Active && (result.ExpiresAt == nil || (end != nil && !end.After(*result.ExpiresAt))) {
			continue
		}
		result = model.Plus{Active: true, Source: &source, Product: &p.Product, Environment: &p.Environment, ExpiresAt: end,
			WillRenew: p.ExpiresAt != nil && (r.WillRenew || r.SignedAt.IsZero()), InGrace: status == "grace"}
	}
	if grant != nil && grant.After(now) {
		if !result.Active {
			source := "grant"
			return model.Plus{Active: true, Source: &source, ExpiresAt: grant}
		}
		if result.ExpiresAt != nil && grant.After(*result.ExpiresAt) {
			result.ExpiresAt = grant
		}
	}
	return result
}

// May checks whether the feature is offered and the account meets its Plus requirement.
func May(p model.Plus, features map[string]bool, feature string) bool {
	required, offered := features[feature]
	return offered && (!required || p.Active)
}

// Answer identifies the next action or response for a transaction submission.
type Answer int

// Actions in transaction answer order.
const (
	Invalid Answer = iota
	NoUnlock
	OtherAccount
	Unlinked
	AskApple
	Bind
)

// TransactionAnswer applies the ordered checks in D365 after verification and persistence.
func TransactionAnswer(valid bool, p model.PlusPeriod, r model.PlusRenewal, s Settings, own, hasOwner bool, now time.Time) Answer {
	if !valid {
		return Invalid
	}
	status := Status(p, r, s, now)
	expired := p.ExpiresAt != nil && !p.ExpiresAt.After(now)
	if !s.Counts(p) || status == "revoked" || (p.RenewalConfirmed && (status == "expired" || status == "billing_retry")) {
		return NoUnlock
	}
	if !hasOwner {
		return Unlinked
	}
	if !own {
		return OtherAccount
	}
	if !p.Confirmed || (expired && !p.RenewalConfirmed) {
		return AskApple
	}
	return Bind
}
