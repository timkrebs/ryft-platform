package model

import (
	"time"

	"github.com/google/uuid"
)

// The activities flag keys and the contract version (D480, D481). Contract only, not served yet (P1, D480): the
// keys are open keys in GET /v1/config → flags; absent is off. The two GPS keys are allow-list-only (D481).
const (
	FlagActivitiesManual      = "activities.manual"
	FlagActivitiesRecording   = "activities.recording"
	FlagActivitiesGPSWalking  = "activities.gps.walking"
	FlagActivitiesGPSRunning  = "activities.gps.running"
	ActivitiesContractVersion = "2026-12-31"
)

// Activity inputs (closed on write), distance sources, the format, the scoring states and the link states.
// Contract only, not served yet (P1, D480).
const (
	ActivityInputManual = "manual"
	ActivityInputTimer  = "timer"
	ActivityInputGPS    = "gps"

	ActivityDistanceEntered    = "entered"
	ActivityDistanceGPS        = "gps"
	ActivityDistanceGPSPartial = "gps_partial"

	ActivityFormatIntervals = "intervals"

	ActivityScoringStored = "stored"
	ActivityLinkNone      = "none"
)

// ActivityPut is the body of PUT /v1/activities/{id}. Closed: unknown keys are 422. Contract only, not served yet
// (P1, D480).
type ActivityPut struct {
	BaseRevision    *int            `json:"base_revision"`   // required, ≥ 0 (0 = create)
	Sport           string          `json:"sport"`           // required, open set, ^[a-z][a-z0-9_]{0,31}$
	Variant         *string         `json:"variant"`         // open set, same pattern, null = none
	Input           string          `json:"input"`           // manual | timer | gps (closed on write)
	Format          *string         `json:"format"`          // null | "intervals" (open on read)
	Start           time.Time       `json:"start"`           // start < end, end − start ≤ 24 h
	End             time.Time       `json:"end"`             // ≤ now + 5 min
	Timezone        string          `json:"timezone"`        // IANA, the zone it was recorded in
	ActiveSec       int             `json:"active_sec"`      // 1 ≤ active_sec ≤ elapsed
	Pauses          []ActivityPause `json:"pauses"`          // null = unknown, [] = none
	DistanceM       *float64        `json:"distance_m"`      // with distance_source, both or neither
	DistanceSource  *string         `json:"distance_source"` // entered | gps | gps_partial
	RPE             *float64        `json:"rpe"`             // 1–10, 0.5 steps
	Note            *string         `json:"note"`            // 1–500 characters, null = none
	ClientCreatedAt time.Time       `json:"client_created_at"`
	ClientUpdatedAt time.Time       `json:"client_updated_at"`
}

// ActivityPause is one pause inside an activity's window. Contract only, not served yet (P1, D480).
type ActivityPause struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Activity is what every activity read answers. A tombstone has id, revision and deleted_at and every other field
// null. Contract only, not served yet (P1, D480).
type Activity struct {
	ID              uuid.UUID        `json:"id"`
	Revision        int              `json:"revision"`
	Sport           *string          `json:"sport"`
	Variant         *string          `json:"variant"`
	Input           *string          `json:"input"`
	Format          *string          `json:"format"`
	Start           *time.Time       `json:"start"`
	End             *time.Time       `json:"end"`
	Timezone        *string          `json:"timezone"`
	ActiveSec       *int             `json:"active_sec"`
	ElapsedSec      *int             `json:"elapsed_sec"` // end − start in whole seconds, server-derived
	Pauses          []ActivityPause  `json:"pauses"`      // null = unknown
	DistanceM       *float64         `json:"distance_m"`
	DistanceSource  *string          `json:"distance_source"`
	AvgPaceSecPerKm *float64         `json:"avg_pace_sec_per_km"` // entered|gps with ≥ 100 m only; never gps_partial
	RPE             *float64         `json:"rpe"`
	Note            *string          `json:"note"`
	Days            []ActivityDay    `json:"days"` // the local days it touches, server-derived
	ClientCreatedAt *time.Time       `json:"client_created_at"`
	ClientUpdatedAt *time.Time       `json:"client_updated_at"`
	CreatedAt       *time.Time       `json:"created_at"` // server
	UpdatedAt       *time.Time       `json:"updated_at"` // server
	DeletedAt       *time.Time       `json:"deleted_at"` // set on a tombstone only
	Scoring         *ActivityScoring `json:"scoring"`
	Link            *ActivityLink    `json:"link"`
}

// ActivityDay is the part of an activity on one local day; ActiveSec null = the share is unknown. Contract only,
// not served yet (P1, D480).
type ActivityDay struct {
	Day       string `json:"day"`
	ActiveSec *int   `json:"active_sec"`
}

// ActivityScoring is an activity's scoring state (P2: always stored; P3 scores). Contract only, not served yet
// (P1, D480).
type ActivityScoring struct {
	State        string   `json:"state"`    // open: stored | pending | scored | unscorable
	Reason       *string  `json:"reason"`   // unscorable: no_effort_or_heart_rate
	RPELoad      *int     `json:"rpe_load"` // Foster: round(active_min × rpe); only when scored
	Strain       *float64 `json:"strain"`   // 0–21, only when scored
	ModelVersion *string  `json:"model_version"`
}

// ActivityLink is an activity's link to one workout (P2: always none; P3 links). Contract only, not served yet
// (P1, D480).
type ActivityLink struct {
	State         string     `json:"state"` // open: none | suggested | linked | separate
	WorkoutID     *uuid.UUID `json:"workout_id"`
	WorkoutSource *string    `json:"workout_source"` // the workout's source, verbatim
}

// ActivityList is a page of GET /v1/activities. Contract only, not served yet (P1, D480).
type ActivityList struct {
	Activities []Activity `json:"activities"`
	NextCursor *string    `json:"next_cursor"`
}

// ActivityChanges is a page of GET /v1/activities/changes. Contract only, not served yet (P1, D480).
type ActivityChanges struct {
	Activities []Activity `json:"activities"`
	NextCursor string     `json:"next_cursor"`
	HasMore    bool       `json:"has_more"`
}

// ActivityConflict is the 409 activity_conflict body; Current is the stored row, null when nothing is stored.
// Contract only, not served yet (P1, D480).
type ActivityConflict struct {
	Error     string    `json:"error"`
	Code      string    `json:"code"`
	RequestID string    `json:"request_id,omitempty"`
	Current   *Activity `json:"current"`
}

// ActivityGone is the 410 activity_deleted body. Contract only, not served yet (P1, D480).
type ActivityGone struct {
	Error     string    `json:"error"`
	Code      string    `json:"code"`
	RequestID string    `json:"request_id,omitempty"`
	DeletedAt time.Time `json:"deleted_at"`
}
