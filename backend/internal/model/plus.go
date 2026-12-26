package model

import "time"

// FlagPlusEnabled gates the purchase surface; sandbox testers live in plus_sandbox_testers (D414).
const FlagPlusEnabled = "plus.enabled"

// Plus is the entitlement computed for one account.
type Plus struct {
	Active      bool       `json:"active"`
	Source      *string    `json:"source"`
	Product     *string    `json:"product"`
	ExpiresAt   *time.Time `json:"expires_at"`
	WillRenew   bool       `json:"will_renew"`
	InGrace     bool       `json:"in_grace"`
	Environment *string    `json:"environment"`
}

// PlusToken carries the account’s stable purchase token.
type PlusToken struct {
	Token string `json:"app_account_token"`
}

// PlusConfig describes the offered products and whether each feature requires Plus.
type PlusConfig struct {
	ProductIDs          []string        `json:"product_ids"`
	SubscriptionGroupID *string         `json:"subscription_group_id"`
	Features            map[string]bool `json:"features"`
}

// APIError is the shared HTTP error response.
type APIError struct {
	Code      *string `json:"code,omitempty"`
	Error     string  `json:"error"`
	RequestID string  `json:"request_id,omitempty"`
	// Scope and State come with CodeMaintenance only (D469): the paused scope and "paused" or "unknown".
	Scope *string `json:"scope,omitempty"`
	State *string `json:"state,omitempty"`
}

// PlusPeriod is the latest signed version of one transaction.
type PlusPeriod struct {
	ID, Product, Environment, Ownership string
	PurchaseAt, SignedAt, RecordedAt    time.Time
	ExpiresAt, RevokedAt                *time.Time
	Confirmed, RenewalConfirmed         bool
	Status                              int
}

// PlusRenewal holds the latest signed renewal state for one purchase.
type PlusRenewal struct {
	SignedAt                time.Time
	WillRenew, BillingRetry bool
	GraceEnd                *time.Time
}

// PlusPurchase groups a purchase’s periods and renewal state.
type PlusPurchase struct {
	TokenConflicts bool
	ID             string
	Periods        []PlusPeriod
	Renewal        PlusRenewal
}
