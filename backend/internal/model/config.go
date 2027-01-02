package model

import (
	"time"

	"github.com/google/uuid"
)

// FlagTrainImport is the training import's feature flag (GET /v1/config), which POST
// /v1/train/import checks itself too.
const FlagTrainImport = "train.import"

// FlagPushEnabled gates the app's push prompt by rollout and allow-list; its enabled field alone is the
// server's push kill switch (D416).
const FlagPushEnabled = "push.enabled"

// FlagConsentGrants pauses health-data consent grants only when the row is explicitly disabled (D432).
const FlagConsentGrants = "consent.grants"

// FlagSyncGzip tells the app whether to send gzipped sync pages (D430).
const FlagSyncGzip = "sync.gzip"

// The activities pilot (D483): manual entry and recording, each on for at most one listed account, like
// FlagNutritionDiary and FlagHydration (internal/flags.PilotKeys).
const (
	FlagActivitiesManual    = "activities.manual"
	FlagActivitiesRecording = "activities.recording"
)

// ModelInfo is GET /v1/model.
type ModelInfo struct {
	Current   string             `json:"current"`
	Changelog []ModelChangeEntry `json:"changelog"`
}

// ModelChangeEntry is one changelog entry, its summary in the request's language.
type ModelChangeEntry struct {
	Version   string   `json:"version"`
	Date      string   `json:"date"`
	Summary   string   `json:"summary"`
	SummaryEN string   `json:"summary_en"`
	SummaryDE string   `json:"summary_de"`
	Affects   []string `json:"affects"`
}

// ---- Remote config (GET /v1/config) --------------------------------------------

// FeatureFlag is one row of feature_flags: on for a user when Enabled and the
// user is on AllowUserIDs or in the first RolloutPct buckets (internal/flags).
type FeatureFlag struct {
	Key          string      `json:"key"`
	Enabled      bool        `json:"enabled"`
	RolloutPct   int         `json:"rollout_pct"`
	AllowUserIDs []uuid.UUID `json:"allow_user_ids"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

// FlagInput is PUT /v1/admin/flags/{key}: the whole flag (enabled and
// rollout_pct required; a missing allow-list is empty).
type FlagInput struct {
	Enabled      *bool       `json:"enabled"`
	RolloutPct   *int        `json:"rollout_pct"`
	AllowUserIDs []uuid.UUID `json:"allow_user_ids"`
}

// RemoteConfig is GET /v1/config: every flag evaluated for the caller.
type RemoteConfig struct {
	Plus                 PlusConfig      `json:"plus"`
	Flags                map[string]bool `json:"flags"`
	EvaluatedAt          time.Time       `json:"evaluated_at"`
	TTLSec               int             `json:"ttl_sec"`
	PrivacyPolicyVersion string          `json:"privacy_policy_version"`
	PrivacyPolicyURL     string          `json:"privacy_policy_url"`
	// Analytics is null while the api has no project key (POSTHOG_PROJECT_KEY unset). It is
	// independent of the flag analytics.enabled: the app combines the two with the user's
	// opt-in (D231).
	Analytics *AnalyticsConfig `json:"analytics"`
	// AppAttest is the server's App Attest mode (APP_ATTEST, D247; AA2), always present: one
	// of AppAttestOff, AppAttestWarn, AppAttestOn. A 501 or 404 from POST
	// /v1/app-attest/challenge stays authoritative over it.
	AppAttest string `json:"app_attest"`
	// The launch controls (D469). The contract says each is present on every answer of a server with D469; they
	// are pointers with omitempty until the handler sets them, so a build of this type alone never serves a false
	// "open" (absent reads as an older server).
	//
	// InviteRequired is true only while BETA_GATE is on.
	InviteRequired *bool `json:"invite_required,omitempty"`
	// Maintenance is the pause state; a failed read is State "unknown", never a failed config.
	Maintenance *MaintenanceState `json:"maintenance,omitempty"`
	// AppUpdate compares the request's X-RYFT-App-Build with the minimum builds.
	AppUpdate *AppUpdate `json:"app_update,omitempty"`
	// Purposes is the account's state per manual-entry purpose (D478), always set by the handler from the same
	// predicates the write routes use. The write-time 403 consent_required and 404 stay authoritative.
	Purposes *PurposeStates `json:"purposes,omitempty"`
}

// PurposeStates is RemoteConfig.Purposes (D478).
type PurposeStates struct {
	FoodDiary PurposeState `json:"food_diary"`
	Hydration PurposeState `json:"hydration"`
}

// PurposeState is one purpose for the caller: Read is the route's flag gate; Write is one of the PurposeWrite values.
type PurposeState struct {
	Read  bool   `json:"read"`
	Write string `json:"write"`
}

// The values of PurposeState.Write, with precedence off > not_supported > consent_required > open. A client reads
// any other value as not open.
const (
	PurposeWriteOpen            = "open"             // the write route admits the account
	PurposeWriteConsentRequired = "consent_required" // the policy in force names the purpose, the account's consent does not
	PurposeWriteNotSupported    = "not_supported"    // the policy in force does not name the purpose: consent cannot help
	PurposeWriteOff             = "off"              // the route's flag is off for the account (Read is false)
)

// PurposeStateOf combines a route's flag gate with its write state: off when the flag is off.
func PurposeStateOf(read bool, write string) PurposeState {
	if !read {
		return PurposeState{Write: PurposeWriteOff}
	}
	return PurposeState{Read: true, Write: write}
}

// The values of RemoteConfig.AppAttest, a closed enum.
const (
	AppAttestOff  = "off"
	AppAttestWarn = "warn"
	AppAttestOn   = "on"
)

// AnalyticsConfig is where the app sends its product analytics (PostHog EU Cloud, D231):
// the ingestion origin and the project's public API key. Both repositories are public, so
// the key is served here instead of being compiled into the app.
type AnalyticsConfig struct {
	Host       string `json:"host"`
	ProjectKey string `json:"project_key"`
}
