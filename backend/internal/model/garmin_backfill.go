package model

import "time"

// POST /v1/admin/users/{id}/garmin/backfill (docs/API.md → Admin routes → Garmin re-delivery): the owner's request
// that the provider send one kind's older records again, by the normal push. Key-only.

// GarminBackfillPost is the body. DryRun absent is true: only an explicit false calls the provider.
type GarminBackfillPost struct {
	Type   string `json:"type"` // "sleep" or "hrv"
	From   string `json:"from"` // YYYY-MM-DD, the first day, in the account's zone
	To     string `json:"to"`   // YYYY-MM-DD, the last day (inclusive)
	DryRun *bool  `json:"dry_run,omitempty"`
	Repeat bool   `json:"repeat,omitempty"` // request a range an earlier accepted request of the type overlaps
}

// The states of an answer, a closed set: ready (a dry run that would call), accepted (the provider took the request),
// a refusal before the call, or the provider's answer by its status class.
const (
	BackfillReady               = "ready"
	BackfillAccepted            = "accepted"
	BackfillNotServed           = "not_served"
	BackfillCapNotOne           = "cap_not_one"
	BackfillNotConfigured       = "not_configured"
	BackfillRangeInvalid        = "range_invalid"
	BackfillRangeTooLong        = "range_too_long"
	BackfillRangeTooOld         = "range_too_old"
	BackfillBeforeConnection    = "before_connection"
	BackfillAccountBlocked      = "account_blocked"
	BackfillPaused              = "paused"
	BackfillNotConnected        = "not_connected"
	BackfillNeedsReauth         = "needs_reauth"
	BackfillNoConsent           = "no_consent"
	BackfillNotShared           = "not_shared"
	BackfillTokenUnreadable     = "token_unreadable"
	BackfillTokenExpired        = "token_expired"
	BackfillTooSoon             = "too_soon"
	BackfillAlreadyRequested    = "already_requested"
	BackfillProviderRateLimit   = "provider_rate_limited"
	BackfillProviderDuplicate   = "provider_duplicate"
	BackfillProviderTokenFail   = "provider_token_rejected"
	BackfillProviderForbidden   = "provider_forbidden"
	BackfillProviderRefused     = "provider_refused"
	BackfillProviderUnavailable = "provider_unavailable"
	BackfillUnknownOutcome      = "unknown_outcome"
)

// BackfillStates is the closed set, in docs/API.md's order.
var BackfillStates = []string{
	BackfillReady, BackfillAccepted, BackfillNotServed, BackfillCapNotOne, BackfillNotConfigured, BackfillRangeInvalid,
	BackfillRangeTooLong, BackfillRangeTooOld, BackfillBeforeConnection, BackfillAccountBlocked, BackfillPaused,
	BackfillNotConnected, BackfillNeedsReauth, BackfillNoConsent, BackfillNotShared, BackfillTokenUnreadable,
	BackfillTokenExpired, BackfillTooSoon, BackfillAlreadyRequested, BackfillProviderRateLimit, BackfillProviderDuplicate,
	BackfillProviderTokenFail, BackfillProviderForbidden, BackfillProviderRefused, BackfillProviderUnavailable,
	BackfillUnknownOutcome,
}

// BackfillCalled are the states of a request that reached the provider (or may have): they count for the spacing.
var BackfillCalled = []string{
	BackfillAccepted, BackfillProviderRateLimit, BackfillProviderDuplicate, BackfillProviderTokenFail, BackfillProviderForbidden,
	BackfillProviderRefused, BackfillProviderUnavailable, BackfillUnknownOutcome,
}

// BackfillRequested is the state of a request's claim row in admin_audit, written before the call (never an answer's
// state). A claim without an answer row counts as a call and as an earlier request.
const BackfillRequested = "requested"

// BackfillEarlier are the states of an earlier request of the same type whose overlap refuses a new one without
// repeat: the provider took it, may have taken it, or said it has it; or it was claimed and no answer was recorded.
var BackfillEarlier = []string{BackfillAccepted, BackfillUnknownOutcome, BackfillProviderDuplicate, BackfillRequested}

// GarminBackfillAnswer is the answer (200) to an evaluated request. Counts, limits and times only: no provider text,
// URL, host, status line or token. A check not reached is null.
type GarminBackfillAnswer struct {
	Type              string                `json:"type"`
	From              string                `json:"from"`
	To                string                `json:"to"`
	DryRun            bool                  `json:"dry_run"`
	Repeat            bool                  `json:"repeat"`
	State             string                `json:"state"`
	Checks            GarminBackfillChecks  `json:"checks"`
	Limits            *GarminBackfillLimits `json:"limits"`
	Token             *GarminBackfillToken  `json:"token"`
	StoredNights      *int                  `json:"stored_nights"`
	EarlierRequests   *int                  `json:"earlier_requests"`
	RetryAfterSeconds *int                  `json:"retry_after_seconds"`
}

// GarminBackfillChecks are the checks in their order; each true (passed), false (the answer's state) or null (not
// reached).
type GarminBackfillChecks struct {
	Served      *bool `json:"served"`
	CapOne      *bool `json:"cap_one"`
	Configured  *bool `json:"configured"`
	Range       *bool `json:"range"`
	NotBlocked  *bool `json:"not_blocked"`
	NotPaused   *bool `json:"not_paused"`
	Connected   *bool `json:"connected"`
	Consent     *bool `json:"consent"`
	Permission  *bool `json:"permission"`
	TokenValid  *bool `json:"token_valid"`
	Spacing     *bool `json:"spacing"`
	NotRepeated *bool `json:"not_repeated"`
}

// GarminBackfillLimits are the configured limits (null while any is unset).
type GarminBackfillLimits struct {
	MaxDays        int `json:"max_days"`
	MaxAgeDays     int `json:"max_age_days"`
	SpacingSeconds int `json:"spacing_seconds"`
}

// GarminBackfillToken are the times of the account's access token, so the owner can run after a scheduled refresh.
type GarminBackfillToken struct {
	AccessExpiresAt *time.Time `json:"access_expires_at"`
	RefreshDueAt    *time.Time `json:"refresh_due_at"`
}
