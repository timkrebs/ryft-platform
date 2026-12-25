package model

import (
	"time"

	"github.com/google/uuid"
)

// Sample types. Keep in sync with HealthKitManager.swift.
const (
	SampleHeartRate         = "heart_rate"          // bpm
	SampleHRVSDNN           = "hrv_sdnn"            // ms
	SampleHRVRMSSD          = "hrv_rmssd"           // ms; what a direct connection delivers (D257), never an SDNN
	SampleRestingHR         = "resting_hr"          // bpm, one per day from HealthKit
	SampleRespiratoryRate   = "respiratory_rate"    // breaths/min
	SampleSpO2              = "spo2"                // percent 0..100
	SampleVO2Max            = "vo2max"              // ml/kg/min
	SampleActiveEnergy      = "active_energy"       // kcal
	SampleBasalEnergy       = "basal_energy"        // kcal
	SampleHeartRateRecovery = "heart_rate_recovery" // bpm, one-minute drop
	SampleSteps             = "steps"               // count
	SampleBodyMass          = "body_mass"           // kg
)

// KnownSampleTypes is the set of Sample.Type values ingest stores. Any other type is
// dropped and counted (ignored.unknown_type), so an app that reads a newer HealthKit type
// keeps syncing instead of failing.
var KnownSampleTypes = map[string]bool{
	SampleHeartRate: true, SampleHRVSDNN: true, SampleRestingHR: true,
	SampleRespiratoryRate: true, SampleSpO2: true, SampleVO2Max: true,
	SampleActiveEnergy: true, SampleSteps: true, SampleBodyMass: true, SampleHRVRMSSD: true,
	SampleBasalEnergy: true, SampleHeartRateRecovery: true,
}

// Sleep stages, mirroring HKCategoryValueSleepAnalysis.
const (
	SleepInBed  = "inbed"
	SleepAsleep = "asleep" // unspecified stage (older devices / Garmin without stages)
	SleepCore   = "core"
	SleepDeep   = "deep"
	SleepREM    = "rem"
	SleepAwake  = "awake"
)

// KnownSleepStages is the set of SleepSegment.Stage values ingest stores; others are
// dropped and counted like unknown sample types.
var KnownSleepStages = map[string]bool{
	SleepInBed: true, SleepAsleep: true, SleepCore: true, SleepDeep: true, SleepREM: true, SleepAwake: true,
}

// Sample is one HealthKit quantity reading in a POST /v1/sync upload. Value is in the unit
// noted at its Type's constant; ID is the handle a later deletion names (D144).
type Sample struct {
	Type   string    `json:"type"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Value  float64   `json:"value"`
	Unit   string    `json:"unit"`
	Source string    `json:"source"`
	// The HealthKit source's bundle identifier (input only, for User.sources).
	SourceBundleID *string `json:"source_bundle_id,omitempty"`
	// The HealthKit object's UUID (HKObject.uuid): the handle a deletion names. Optional.
	ID             *uuid.UUID `json:"id,omitempty"`
	WasUserEntered bool       `json:"was_user_entered,omitempty"`
	// Origin, Vendor and RecordID are the server's (D257): they never come from or go to a client.
	// A direct connection's consumer sets them (OriginDirect, the provider, "<kind>:<record id>").
	Origin   string `json:"-"`
	Vendor   string `json:"-"`
	RecordID string `json:"-"`
}

// How a record reached RYFT (the origin column; UserSource.origin): through Apple Health, uploaded by the
// app, or through a direct connection (D257). Closed.
const (
	OriginHealthKit = "healthkit"
	OriginDirect    = "direct"
)

// SampleSpillsToNextDay says whether a sample of this type also changes the
// score of the day after its start (the night's HRV, respiration and SpO2 belong
// to the morning).
func SampleSpillsToNextDay(typ string) bool {
	return typ == SampleHRVSDNN || typ == SampleHRVRMSSD || typ == SampleRespiratoryRate || typ == SampleSpO2
}

// SleepSegment is one HealthKit sleep-analysis interval of one stage in a POST /v1/sync
// upload.
type SleepSegment struct {
	Start          time.Time  `json:"start"`
	End            time.Time  `json:"end"`
	Stage          string     `json:"stage"`
	Source         string     `json:"source"`
	SourceBundleID *string    `json:"source_bundle_id,omitempty"` // input only
	ID             *uuid.UUID `json:"id,omitempty"`               // HKObject.uuid, optional
	// Origin, Vendor, RecordID and RecordState are the server's, as on Sample. RecordState is the provider's
	// validation state of the night (RecordProvisional, RecordFinal); "" for a HealthKit segment.
	Origin      string `json:"-"`
	Vendor      string `json:"-"`
	RecordID    string `json:"-"`
	RecordState string `json:"-"`
}

// The validation state of a direct night (sleep_segments.record_state).
const (
	RecordProvisional = "provisional"
	RecordFinal       = "final"
)

// Source kinds (UserSource.kinds); closed in v1.
const (
	KindEnergy  = "energy"
	KindHR      = "hr"
	KindHRV     = "hrv"
	KindResp    = "resp"
	KindSleep   = "sleep"
	KindSpO2    = "spo2"
	KindSteps   = "steps"
	KindWorkout = "workout"
)

// SampleKinds maps a sample type to the kind a source is shown with. VO₂max
// counts as heart rate: Apple estimates it from heart rate on walks and runs.
var SampleKinds = map[string]string{
	SampleHeartRate: KindHR, SampleRestingHR: KindHR, SampleVO2Max: KindHR, SampleHRVSDNN: KindHRV, SampleHRVRMSSD: KindHRV,
	SampleRespiratoryRate: KindResp, SampleSpO2: KindSpO2, SampleActiveEnergy: KindEnergy, SampleSteps: KindSteps,
	SampleBasalEnergy: KindEnergy, SampleHeartRateRecovery: KindHR,
}

// UserSource is an app or device that sent data recently (User.sources).
type UserSource struct {
	Name     string    `json:"name"`
	BundleID *string   `json:"bundle_id"`
	Kinds    []string  `json:"kinds"` // sorted
	LastSeen time.Time `json:"last_seen"`
	// Origin is how the source's data reached RYFT: OriginHealthKit or OriginDirect (a direct
	// connection, named by the provider's display name, D257). Closed.
	Origin string `json:"origin"`
}

// Workout is a workout as uploaded by POST /v1/sync and as served by the api. The fields
// marked read-only are the server's and are ignored on upload.
type Workout struct {
	ID         uuid.UUID `json:"id"`
	Activity   string    `json:"activity"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	AvgHR      *float64  `json:"avg_hr,omitempty"`
	MaxHR      *float64  `json:"max_hr,omitempty"`
	EnergyKcal *float64  `json:"energy_kcal,omitempty"`
	DistanceM  *float64  `json:"distance_m,omitempty"`
	Source     string    `json:"source"`
	Strain     *float64  `json:"strain,omitempty"` // read-only, filled by scoring
	// Reconciliation preserves recording identity and measured zero strain in memory (D355).
	ReconciliationGroup int  `json:"-"`
	StrainKnown         bool `json:"-"`
	// Read-only, filled by scoring: the muscular load of the strength session
	// attached to this workout, and that session.
	MuscularLoad *float64   `json:"muscular_load,omitempty"`
	SessionID    *uuid.UUID `json:"session_id,omitempty"`
	// Read-only: the scoring model of strain (ignored on upload).
	ModelVersion *string `json:"model_version,omitempty"`
	// Read-only (ignored on upload, D293): the user's session RPE (PUT /v1/workouts/{id}/rpe) and Foster's session
	// load, the duration in whole minutes × the rating; omitted without a rating.
	SessionRPE     *float64 `json:"session_rpe,omitempty"`
	SessionRPELoad *int     `json:"session_rpe_load,omitempty"`
	// Read-only: the sources of other recordings of this workout the server hid
	// (cross-source duplicates), distinct and sorted; omitted when none.
	AlsoRecordedBy []string `json:"also_recorded_by,omitempty"`
	// Read-only, only with GET /v1/workouts?include_hidden=true: the primary a hidden duplicate is hidden behind.
	DuplicateOf *uuid.UUID `json:"duplicate_of,omitempty"`
	// Read-only (ignored on upload, D466): the providers whose directly delivered records are an input of this
	// workout's values, distinct and sorted; omitted when none, which is every workout today (no direct workout
	// or heart-rate curve is stored).
	Attribution []string `json:"attribution,omitempty"`
	// Input only, as on Sample.
	SourceBundleID *string `json:"source_bundle_id,omitempty"`
	WasUserEntered bool    `json:"was_user_entered,omitempty"`
	TZOffsetSec    *int    `json:"tz_offset_sec,omitempty"`
}

// HealthKitCursor is an opaque anchor scoped to the signed-in account and this device.
type HealthKitCursor struct {
	Stream   string `json:"stream"`
	Sequence int64  `json:"sequence"`
	Value    string `json:"value"`
}

// SyncRequest is the batch the iOS app POSTs to ingest /v1/sync.
type SyncRequest struct {
	DeviceID   uuid.UUID        `json:"device_id"`
	DeviceName string           `json:"device_name,omitempty"`
	AppVersion *string          `json:"app_version,omitempty"` // e.g. "0.9.0 (41)", kept on the device row
	OSVersion  *string          `json:"os_version,omitempty"`  // e.g. "iOS 26.1"
	Samples    []Sample         `json:"samples"`
	Sleep      []SleepSegment   `json:"sleep"`
	Workouts   []Workout        `json:"workouts"`
	Deleted    []DeletedRecord  `json:"deleted,omitempty"`
	Cursor     *HealthKitCursor `json:"cursor,omitempty"`
}

// MaxSamples and MaxSleep are the most entries per array. The app's
// HealthKitManager.pageSize holds at most 20 000 records of one stream and
// pages by bytes below it (about 2 MB). The limits add 25 % headroom. Above
// either limit ingest returns 422 and stores nothing from the request.
const (
	MaxSamples = 25000
	MaxSleep   = 25000
)

// MaxWorkouts is the most entries of SyncRequest.Workouts (422 above). The app pages 20 000
// records of any kind (a page of only workouts would be an extreme backfill, a real account
// has a few hundred a year), so the bound is far above real use and below a fold's cost.
const MaxWorkouts = 5000

// MaxDeleted is the most entries of SyncRequest.Deleted (422 above).
const MaxDeleted = 2000

// Kinds of a DeletedRecord. Others are skipped, not refused: a later app keeps syncing.
const (
	DeletedSample  = "sample"
	DeletedSleep   = "sleep"
	DeletedWorkout = "workout"
)

// DeletedRecord is a HealthKit object that no longer exists.
type DeletedRecord struct {
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
}

// SyncDeleted counts the entries of SyncRequest.Deleted that removed a row.
type SyncDeleted struct {
	Samples  int `json:"samples"`
	Sleep    int `json:"sleep"`
	Workouts int `json:"workouts"`
}

// SyncResponse answers POST /v1/sync. Samples, Sleep, Workouts and Days are the original
// fields and stay for older apps (the contract is additive-only); Accepted, Ignored and
// Scoring say what was kept, what was not and why, and when scores will be there (D91).
type SyncResponse struct {
	Samples  int      `json:"samples"`
	Sleep    int      `json:"sleep"`
	Workouts int      `json:"workouts"`
	Days     []string `json:"days_touched"` // YYYY-MM-DD, local to the user's tz
	// What was stored, what was not and why, and when the scores will be there (D91).
	Accepted SyncCounts  `json:"accepted"`
	Ignored  SyncIgnored `json:"ignored"`
	Scoring  SyncScoring `json:"scoring"`
	Deleted  SyncDeleted `json:"deleted"`
}

// SyncCounts are records per kind.
type SyncCounts struct {
	Samples  int `json:"samples"`
	Sleep    int `json:"sleep"`
	Workouts int `json:"workouts"`
}

// IgnoredCounts are records not stored, by reason.
type IgnoredCounts struct {
	Duplicate     int `json:"duplicate"`      // identical to one stored
	OutsideWindow int `json:"outside_window"` // > 24 h in the future, or ended > 400 days ago
	UnknownType   int `json:"unknown_type"`   // a sample type or sleep stage the server does not know
	UnknownID     int `json:"unknown_id"`     // a deletion that names nothing deletable for this user
	Invalid       int `json:"invalid"`        // a record that failed per-record validation
}

// SyncIgnored is IgnoredCounts per kind.
type SyncIgnored struct {
	Samples  IgnoredCounts `json:"samples"`
	Sleep    IgnoredCounts `json:"sleep"`
	Workouts IgnoredCounts `json:"workouts"`
}

// SyncScoring is what scoring will do with a sync.
type SyncScoring struct {
	QueuedDays        []string `json:"queued_days"`
	ExpectedWithinSec int      `json:"expected_within_sec"`
}

// Scoring states (DailyScore.scoring_state, SyncStatus.today.state); closed in v1.
const (
	ScoringScored          = "scored"
	ScoringPending         = "pending"
	ScoringWaitingForSleep = "waiting_for_sleep"
	ScoringStale           = "stale"
)

// TodayState is SyncStatus.today.
type TodayState struct {
	Day          string     `json:"day"`
	State        string     `json:"state"`
	ScoredAt     *time.Time `json:"scored_at"`
	ModelVersion string     `json:"model_version"`
}

// SyncSourceHealthKit is the HealthKit source of SyncStatus.sources; the others are provider ids of Connections
// (an open set, D297).
const SyncSourceHealthKit = "healthkit"

// SyncSource.status; closed.
const (
	SyncSourceOK      = "ok"
	SyncSourcePending = "pending"
	SyncSourceError   = "error"
)

// SyncStatus.freshness; closed. scores_pending: the server holds data that today's scores do not include yet.
const (
	FreshnessCurrent       = "current"
	FreshnessScoresPending = "scores_pending"
)

// SyncReasonNeedsReauth is a provider's SyncSource.reason; the set is open. A gate's reason is its code
// (CodeConsentRequired, CodeInviteRequired).
const SyncReasonNeedsReauth = "needs_reauth"

// SyncSource is one way data reaches RYFT, in SyncStatus.sources (D297).
type SyncSource struct {
	Source     string     `json:"source"`
	LastSyncAt *time.Time `json:"last_sync_at"`
	Status     string     `json:"status"`
	Reason     *string    `json:"reason"`
}

// ImportCoverage counts the account's data within the 400 local days ending today (D438).
type ImportCoverage struct {
	From          *string `json:"from"`
	To            *string `json:"to"`
	SleepNights   int     `json:"sleep_nights"`
	Workouts      int     `json:"workouts"`
	HeartRateDays int     `json:"heart_rate_days"`
	Complete      bool    `json:"complete"`
}

// SyncStatus is GET /v1/me/sync.
type SyncStatus struct {
	Gate              *string              `json:"gate"`
	LastSyncAt        *time.Time           `json:"last_sync_at"`
	LastSyncDevice    *string              `json:"last_sync_device"`
	Latest            map[string]time.Time `json:"latest"`
	Today             TodayState           `json:"today"`
	PendingDays       []string             `json:"pending_days"`
	ExpectedWithinSec int                  `json:"expected_within_sec"`
	ResyncRequestedAt *time.Time           `json:"resync_requested_at"`
	// D297: the sync button. Sources is never null (healthkit at least), ScoresPendingSince is null while current.
	Sources            []SyncSource    `json:"sources"`
	Freshness          string          `json:"freshness"`
	ScoresPendingSince *time.Time      `json:"scores_pending_since"`
	ImportCoverage     *ImportCoverage `json:"import_coverage"` // null before the first upload (D438)
}

// RecomputeRequest is POST /v1/recompute: the range of local days (YYYY-MM-DD) to score
// again. The api bounds its length and allows one request per user per minute.
type RecomputeRequest struct {
	From string `json:"from"` // YYYY-MM-DD
	To   string `json:"to"`
}
