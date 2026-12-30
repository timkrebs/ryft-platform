package model

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

// FlagHydration controls the hydration rollout.
const FlagHydration = "hydration.enabled"

// Add every later naming policy version in the same PR as its privacy text. Retain published naming versions (D396, D433).
// 2026-12-31 is a draft (D478): it admits nothing while another version is in force.
const hydrationPolicyVersions = "2026-12-08 2026-12-31"

// NamesHydration reports whether the policy version covers hydration.
func NamesHydration(version string) bool {
	for named := range strings.FieldsSeq(hydrationPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Hydration conflict codes (D390).
const (
	CodeHydrationTagLimit   = "hydration_tag_limit"
	CodeHydrationConflict   = "hydration_conflict"
	CodeHydrationTagDeleted = "hydration_tag_deleted"
	CodeHydrationSyncReset  = "hydration_sync_reset"
	CodeRevisionConflict    = "revision_conflict"
)

// Hydration drink types, sticker modes, log sources and sweat sources.
const (
	HydrationWater        = "water"
	HydrationElectrolytes = "electrolytes"
	HydrationCoffee       = "coffee"
	HydrationTea          = "tea"

	HydrationInstant = "instant"
	HydrationAskHalf = "ask_half"

	HydrationNFC      = "nfc"
	HydrationQuickAdd = "quick_add"
	HydrationManual   = "manual"

	HydrationSweatN2R  = "n2r"
	HydrationSweatNone = "none"
)

// HydrationTagInput is a sticker preset and its expected revision.
type HydrationTagInput struct {
	Revision    *int     `json:"revision"`
	Name        string   `json:"name"`
	VolumeML    int      `json:"volume_ml"`
	DrinkType   string   `json:"drink_type"`
	DefaultMode string   `json:"default_mode"`
	CaffeineMG  *float64 `json:"caffeine_mg,omitempty"`
}

// HydrationTag is the saved sticker preset or its tombstone.
type HydrationTag struct {
	TagID       uuid.UUID  `json:"tag_id"`
	Name        *string    `json:"name"`
	VolumeML    *int       `json:"volume_ml"`
	DrinkType   *string    `json:"drink_type"`
	DefaultMode *string    `json:"default_mode"`
	CaffeineMG  *float64   `json:"caffeine_mg"`
	Revision    int        `json:"revision"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
	DeletedAt   *time.Time `json:"deleted_at"`
}

// HydrationTagList contains the account’s live stickers.
type HydrationTagList struct {
	Tags []HydrationTag `json:"tags"`
}

// HydrationLogInput contains the immutable fields used to identify a create replay.
type HydrationLogInput struct {
	ClientLogID uuid.UUID  `json:"client_log_id"`
	TagID       *uuid.UUID `json:"tag_id,omitempty"`
	VolumeML    int        `json:"volume_ml"`
	DrinkType   string     `json:"drink_type"`
	CaffeineMG  *float64   `json:"caffeine_mg,omitempty"`
	LoggedAt    time.Time  `json:"logged_at"`
	Timezone    string     `json:"timezone"`
	Source      string     `json:"source"`
}

// HydrationLog is a saved drink or its tombstone.
type HydrationLog struct {
	ClientLogID          uuid.UUID  `json:"client_log_id"`
	TagID                *uuid.UUID `json:"tag_id"`
	VolumeML             *int       `json:"volume_ml"`
	DrinkType            *string    `json:"drink_type"`
	CaffeineMG           *float64   `json:"caffeine_mg"`
	EffectiveHydrationML *int       `json:"effective_hydration_ml"`
	FactorVersion        *string    `json:"factor_version"`
	LoggedAt             *time.Time `json:"logged_at"`
	Timezone             *string    `json:"timezone"`
	LocalDate            *string    `json:"local_date"`
	Source               *string    `json:"source"`
	HealthKitSampleUUID  *uuid.UUID `json:"healthkit_sample_uuid"`
	Revision             int        `json:"revision"`
	CreatedAt            *time.Time `json:"created_at"`
	UpdatedAt            *time.Time `json:"updated_at"`
	DeletedAt            *time.Time `json:"deleted_at"`
}

// HydrationLogPatch updates the mutable fields of a saved drink.
type HydrationLogPatch struct {
	Revision            *int                      `json:"revision"`
	VolumeML            hydrationField[int]       `json:"volume_ml,omitzero"`
	CaffeineMG          hydrationField[float64]   `json:"caffeine_mg,omitzero"`
	HealthKitSampleUUID hydrationField[uuid.UUID] `json:"healthkit_sample_uuid,omitzero"`
}

// hydrationField distinguishes an omitted patch field from an explicit null.
type hydrationField[T any] struct {
	Set   bool
	Value *T
}

func (f hydrationField[T]) IsZero() bool                 { return !f.Set }
func (f hydrationField[T]) MarshalJSON() ([]byte, error) { return json.Marshal(f.Value) }
func (f *hydrationField[T]) UnmarshalJSON(b []byte) error {
	f.Set = true
	return json.Unmarshal(b, &f.Value)
}

// HydrationChanges is one page of account hydration changes.
type HydrationChanges struct {
	Tags       []HydrationTag `json:"tags"`
	Logs       []HydrationLog `json:"logs"`
	NextCursor string         `json:"next_cursor"`
	HasMore    bool           `json:"has_more"`
}

// HydrationDay holds one local day’s hydration totals and guide.
type HydrationDay struct {
	LocalDate  string        `json:"local_date"`
	TotalML    int           `json:"total_ml"`
	VolumeML   int           `json:"volume_ml"`
	LogCount   int           `json:"log_count"`
	CaffeineMG float64       `json:"caffeine_mg"`
	Goal       HydrationGoal `json:"goal"`
}

// HydrationGoal breaks down the daily guide value.
type HydrationGoal struct {
	GoalML         int      `json:"goal_ml"`
	BaseML         int      `json:"base_ml"`
	SweatML        int      `json:"sweat_ml"`
	BodyMassKG     *float64 `json:"body_mass_kg"`
	Fallback       bool     `json:"fallback"`
	SweatSource    string   `json:"sweat_source"`
	FormulaVersion string   `json:"formula_version"`
}

// HydrationExportPage contains active hydration records for an account export.
type HydrationExportPage struct {
	Tags      *[]HydrationTag `json:"tags,omitempty"`
	Logs      []HydrationLog  `json:"logs"`
	NextAfter *string         `json:"next_after"`
}
