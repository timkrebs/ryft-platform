package model

import "time"

// Launch controls (D469; docs/API.md → Conventions → Launch controls): maintenance pauses, the account block and
// the minimum app build. Wire types only.

// HeaderAlreadyStored is sent with the value "true" on a repeat that stored nothing new: a sync page whose records
// were all stored before, a PUT /v1/sessions/{id} of a stored session, a repeated complete.
const HeaderAlreadyStored = "X-RYFT-Already-Stored"

// The maintenance scopes, an open set on the wire (the app treats one it does not know as a pause of the request
// it sent). ScopeAll covers every other scope.
const (
	ScopeSync        = "sync"
	ScopeTraining    = "training"
	ScopeImports     = "imports"
	ScopeConnections = "connections"
	ScopeScoring     = "scoring"
	ScopePush        = "push"
	ScopeAll         = "all"
)

// MaintenanceScopes is every scope this build knows, ScopeAll last. A stored pause of another scope is ignored.
var MaintenanceScopes = []string{ScopeSync, ScopeTraining, ScopeImports, ScopeConnections, ScopeScoring, ScopePush, ScopeAll}

// KnownMaintenanceScope says whether s is one of MaintenanceScopes.
func KnownMaintenanceScope(s string) bool {
	for _, k := range MaintenanceScopes {
		if s == k {
			return true
		}
	}
	return false
}

// The values of MaintenanceState.State, a closed enum.
const (
	MaintenanceKnown   = "known"
	MaintenanceUnknown = "unknown"
)

// The values of the 503 maintenance body's state, a closed enum.
const (
	MaintenancePaused       = "paused"
	MaintenanceStateUnknown = "unknown"
)

// The values of AppUpdate.State, a closed enum.
const (
	AppUpdateNone    = "none"
	AppUpdateSoft    = "soft"
	AppUpdateHard    = "hard"
	AppUpdateUnknown = "unknown"
)

// MaintenanceState is GET /v1/config → maintenance. State is MaintenanceKnown when the pauses were read
// (Paused then lists every paused scope; empty = nothing paused) and MaintenanceUnknown when the read failed
// (Paused is empty and says nothing).
type MaintenanceState struct {
	State  string             `json:"state"`
	Paused []MaintenancePause `json:"paused"`
}

// MaintenancePause is one paused scope as the app sees it (no reason, no actor).
type MaintenancePause struct {
	Scope         string    `json:"scope"`
	RetryAfterSec int       `json:"retry_after_sec"`
	Since         time.Time `json:"since"`
}

// AppUpdate is GET /v1/config → app_update: the request's X-RYFT-App-Build against APP_MIN_BUILD_SOFT and
// APP_MIN_BUILD_HARD. A nil minimum is no minimum.
type AppUpdate struct {
	State        string  `json:"state"`
	SoftMinBuild *string `json:"soft_min_build"`
	HardMinBuild *string `json:"hard_min_build"`
}

// AdminReason is the body of POST and DELETE /v1/admin/users/{id}/block and of DELETE
// /v1/admin/maintenance/{scope}: why, 1–200 characters, required.
type AdminReason struct {
	Reason string `json:"reason"`
}

// MaintenancePauseInput is POST /v1/admin/maintenance/{scope}: why (1–200 characters, required) and the
// Retry-After the paused routes send (30–3600 seconds; nil = 300).
type MaintenancePauseInput struct {
	Reason        string `json:"reason"`
	RetryAfterSec *int   `json:"retry_after_sec"`
}

// AdminMaintenance is GET /v1/admin/maintenance: every paused scope with who paused it and why.
type AdminMaintenance struct {
	Paused []AdminMaintenancePause `json:"paused"`
}

// AdminMaintenancePause is one row of AdminMaintenance.
type AdminMaintenancePause struct {
	Scope         string    `json:"scope"`
	RetryAfterSec int       `json:"retry_after_sec"`
	Since         time.Time `json:"since"`
	Reason        string    `json:"reason"`
	PausedBy      Actor     `json:"paused_by"`
}
