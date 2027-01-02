package model

import (
	"time"
)

// Readiness states, shown under the greeting on the Today screen.
const (
	StateBalanced    = "balanced"    // readiness ≥ 67
	StateStrained    = "strained"    // 34..66
	StateDepleted    = "depleted"    // < 34
	StateCalibrating = "calibrating" // baselines not established yet, or no score
)

// Why a day is calibrating: DailyScore.calibrating_reason, a closed enum
// (D113; the rule is scoring.CalibratingReason).
const (
	CalibratingShortHistory = "short_history" // under 7 nights with both signals yet; waiting ends it
	CalibratingNoHRV        = "no_hrv"        // 7+ days with data in the window, no overnight HRV there or that night
	CalibratingNoRHR        = "no_rhr"        // 7+ days with data in the window, no resting HR there or that day
)

// Why a day has no recovery: DailyScore.recovery_missing, a closed enum (D434; the rule is scoring.HasNight).
const (
	RecoveryMissingNoNight = "no_night" // no sleep, overnight HRV or overnight breathing rate from the device
)

// HRV metric names from the coverage contract (D257).
const (
	HRVSDNN  = "sdnn"
	HRVRMSSD = "rmssd"
)

// ScoreCoverage is the D468 metric projection. Missing fields are unknown.
type ScoreCoverage struct {
	HRVMetric      string         `json:"hrv_metric,omitempty"`
	SleepHRMinutes *int           `json:"sleep_hr_minutes,omitempty"`
	HRVReadings    *int           `json:"hrv_readings,omitempty"`
	SleepSource    *string        `json:"sleep_source,omitempty"`
	HRSourceHours  map[string]int `json:"hr_source_hours,omitempty"`
	NightComplete  *bool          `json:"night_complete,omitempty"`
	Status         string         `json:"status,omitempty"`
	SleepOrigin    *string        `json:"sleep_origin,omitempty"`
}

// DailyScore is what the app renders on the Today / Trends screens.
type DailyScore struct {
	Day       string `json:"day"`       // YYYY-MM-DD
	Readiness *int   `json:"readiness"` // 1..100, the Today headline
	State     string `json:"state"`     // State* constant
	Recovery  *int   `json:"recovery"`
	// Why recovery (and readiness) is null: RecoveryMissing*; absent when recovery is present or no reason is
	// known (D434). Set by the store on read from details.no_night.
	RecoveryMissing  *string  `json:"recovery_missing,omitempty"`
	WearableNight    bool     `json:"-"` // store.wearableNightSQL, for the strain target
	Strain           *float64 `json:"strain"`
	Steps            *int     `json:"steps"`        // day total, null without step samples
	ActiveKcal       *int     `json:"active_kcal"`  // day total of active energy, null without samples
	ActiveMin        *int     `json:"active_min"`   // union of workout and heart-rate zone time
	RestingKcal      *int     `json:"-"`            // stored basal energy total, used to assemble Energy
	StrengthMin      *int     `json:"strength_min"` // minutes of completed strength sessions, null without one
	VolumeKG         *float64 `json:"volume_kg"`    // their Σ reps × kg, null without a session
	SleepPerformance *int     `json:"sleep_performance"`
	SleepNeedMin     *int     `json:"sleep_need_min"`
	SleepActualMin   *int     `json:"sleep_actual_min"`
	SleepEstimated   bool     `json:"sleep_estimated,omitempty"`
	SleepDebtMin     *int     `json:"sleep_debt_min"`
	// The need term by term (M4): need = base + strain + debt − nap credit.
	SleepNeedBaseMin   *int           `json:"sleep_need_base_min"`
	SleepNeedStrainMin *int           `json:"sleep_need_strain_min"`
	SleepNeedDebtMin   *int           `json:"sleep_need_debt_min"`
	SleepNeedNapMin    *int           `json:"sleep_need_nap_min"` // yesterday's naps, credited to last night
	NapMin             *int           `json:"nap_min"`            // naps that day (credited to the next night)
	SleepQuality       *int           `json:"sleep_quality"`
	SleepConsistency   *int           `json:"sleep_consistency"`
	Coverage           *ScoreCoverage `json:"coverage,omitempty"`
	HRVms              *float64       `json:"hrv_ms"`
	RHR                *float64       `json:"rhr"`
	RespRate           *float64       `json:"resp_rate"`
	SpO2               *float64       `json:"spo2"`
	VO2Max             *float64       `json:"vo2max"`
	VO2MaxDelta7D      *float64       `json:"vo2max_delta_7d"`
	HRRBpm             *float64       `json:"hrr_bpm"`
	HRVBaselineMS      *float64       `json:"hrv_baseline_ms"`    // 30-day baseline hrv_ms is scored against
	RHRBaseline        *float64       `json:"rhr_baseline"`       // 30-day baseline rhr is scored against
	BaselineDays       int            `json:"baseline_days"`      // nights behind the baselines, 0..30; typed, details' copy stays frozen (D20)
	BaselineHRVDays    *int           `json:"baseline_hrv_days"`  // of the 30 scored days before, those with an HRV; nil: not known
	BaselineRHRDays    *int           `json:"baseline_rhr_days"`  // … with a resting HR; baseline_days = min of the two
	Calibrating        bool           `json:"calibrating"`        // baseline_days < 7, exactly (D20)
	CalibratingReason  *string        `json:"calibrating_reason"` // Calibrating* when calibrating; nil otherwise or not known
	// The two D334 day keys, typed (D336) so the app's export carries them (DailyScore has no details). Set by the
	// api on read from details under the same rule as the keys: the current consent names RYFT Age and the row is
	// of the heart-zone model or later; nil otherwise, never 0 for "unknown".
	HeartZoneMinutes *int           `json:"heart_zone_minutes"`
	HRMinutesAwake   *int           `json:"hr_minutes_awake"`
	Details          map[string]any `json:"details"`
	ComputedAt       time.Time      `json:"computed_at"`
	// The scoring model that computed the row; nil before versions existed.
	ModelVersion *string `json:"model_version"`
	// Set by the api on read: scored, pending, waiting_for_sleep (today), stale (today).
	ScoringState string `json:"scoring_state"`
	// Day detail only. A successful read with no applicable drivers produces an empty array.
	Drivers *[]Driver `json:"drivers,omitempty"`
	// Computed on read for scored days; nil on the never-scored placeholder.
	TrainingLoad    *TrainingLoad `json:"training_load"`
	Energy          *DayEnergy    `json:"energy"` // assembled on read for a stored day
	StrainTarget    *StrainTarget `json:"strain_target"`
	SleepRegularity *int          `json:"sleep_regularity"`
	SocialJetlagMin *int          `json:"social_jetlag_min"`
	AthleteStatus   *string       `json:"athlete_status"`
}

// Driver is a stored day value compared with its personal usual range (D437).
type Driver struct {
	Metric   string       `json:"metric"`
	Value    float64      `json:"value"`
	Unit     string       `json:"unit"`
	Usual    *DriverUsual `json:"usual"`
	Position *string      `json:"position"`
}

// DriverUsual is the 20th to 80th percentile range and its sample count.
type DriverUsual struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
	Days int     `json:"days"`
}

// Driver metrics, units (both open sets), and positions (closed in v1).
const (
	DriverMetricHRV               = "hrv"
	DriverMetricRHR               = "rhr"
	DriverMetricSleepPerformance  = "sleep_performance"
	DriverMetricStrainPreviousDay = "strain_previous_day"
	DriverMetricRespRate          = "resp_rate"

	DriverUnitMS      = "ms"
	DriverUnitBPM     = "bpm"
	DriverUnitPercent = "percent"
	DriverUnitStrain  = "strain"
	DriverUnitPerMin  = "per_min"

	DriverPositionBelow  = "below"
	DriverPositionWithin = "within"
	DriverPositionAbove  = "above"
)

// StrainTarget is a day's recommended strain range and the inputs that explain it.
type StrainTarget struct {
	Min            float64  `json:"min"`
	Max            float64  `json:"max"`
	Recovery       int      `json:"recovery"`
	RecoverySource string   `json:"recovery_source"`
	Form           *float64 `json:"form"`
	FormState      *string  `json:"form_state"`
	Reasons        []string `json:"reasons"`
}

// Strain target form states and reason values (D331).
const (
	FormFresh    = "fresh"
	FormNeutral  = "neutral"
	FormFatigued = "fatigued"

	ReasonRecoveryHigh   = "recovery_high"
	ReasonRecoveryMedium = "recovery_medium"
	ReasonRecoveryLow    = "recovery_low"
	ReasonLoadAboveUsual = "load_above_usual"
	ReasonLoadBelowUsual = "load_below_usual"
)

// Fitness training-load states, a closed enum.
const (
	LoadStateBelow   = "below"
	LoadStateOptimal = "optimal"
	LoadStateAbove   = "above"
)

// TrainingLoad is the Fitness view's rolling load for one scored day.
type TrainingLoad struct {
	Cardio   LoadPart `json:"cardio"`
	Muscular LoadPart `json:"muscular"`
}

// LoadPart describes acute load relative to the weekly average of the chronic window.
type LoadPart struct {
	Acute7D          float64  `json:"acute_7d"`
	Chronic28DWeekly float64  `json:"chronic_28d_weekly"`
	Ratio            *float64 `json:"ratio"`
	OptimalLow       *float64 `json:"optimal_low"`
	OptimalHigh      *float64 `json:"optimal_high"`
	State            *string  `json:"state"`
	DaysWithData     int      `json:"days_with_data"`
	WindowDays       int      `json:"window_days"`
}

// Resting sources, missing parts and confidence levels are closed enums in v1.
const (
	RestingSourceHealthKit = "healthkit"
	RestingSourceEstimated = "estimated"

	EnergyPartActive  = "active"
	EnergyPartIntake  = "intake"
	EnergyPartResting = "resting"

	EnergyConfidenceHigh   = "high"
	EnergyConfidenceMedium = "medium"
	EnergyConfidenceLow    = "low"
)

// DayEnergy is the day's intake, expenditure and net balance.
type DayEnergy struct {
	IntakeKcal    *int     `json:"intake_kcal"`
	ActiveKcal    *int     `json:"active_kcal"`
	RestingKcal   *int     `json:"resting_kcal"`
	RestingSource *string  `json:"resting_source"`
	NetKcal       *int     `json:"net_kcal"`
	Missing       []string `json:"missing"` // lexicographic order, empty when every part is known
	Confidence    *string  `json:"confidence"`
	PartialDay    bool     `json:"partial_day"`
}

// DayDetail is GET /v1/days/{day}: one day's score with its sleep, strain, workouts and muscle freshness.
// Sleep and Strain are null, not absent, when the day has no data for them.
type DayDetail struct {
	Score    DailyScore        `json:"score"`
	Sleep    *SleepDetail      `json:"sleep"`  // null when no sleep was recorded for the night
	Strain   *DayStrain        `json:"strain"` // null when there was no heart-rate data
	Workouts []Workout         `json:"workouts"`
	Muscles  []MuscleFreshness `json:"muscles"` // null without a completed session, otherwise in Muscles order
}

// Muscle freshness states (D309).
const (
	FreshnessFresh      = "fresh"
	FreshnessRecovering = "recovering"
	FreshnessFatigued   = "fatigued"
)

// MuscleFreshness is one muscle's recovery from working sets as of the evaluation time.
type MuscleFreshness struct {
	Muscle        string     `json:"muscle"`
	Freshness     int        `json:"freshness"`
	State         string     `json:"state"`
	LastTrainedAt *time.Time `json:"last_trained_at"`
	Sets7d        int        `json:"sets_7d"`
}

// DayStrain is the load behind DailyScore.strain: heart rate plus the muscular
// load of the day's strength sessions.
type DayStrain struct {
	TRIMP         int              `json:"trimp"`          // Banister training impulse
	HRMin         int              `json:"hr_min"`         // minutes of usable heart-rate data
	ZoneMin       []int            `json:"zone_min"`       // minutes in HRR zones 50-60, 60-70, 70-80, 80-90, 90+ %
	Steps         *int             `json:"steps"`          // = DailyScore.steps
	ActiveKcal    *int             `json:"active_kcal"`    // = DailyScore.active_kcal
	MuscularTRIMP int              `json:"muscular_trimp"` // strength sessions; strain = f(trimp + muscular_trimp)
	Sessions      []SessionSummary `json:"sessions"`       // the day's completed sessions, oldest first
}

// HRSample is one point of a workout's heart-rate curve.
type HRSample struct {
	T   time.Time `json:"t"`
	BPM int       `json:"bpm"`
}

// WorkoutDetail backs the workout screen: the workout plus its heart-rate
// curve (≤ 600 points) and load. ZoneMin and TRIMP are null until scored.
type WorkoutDetail struct {
	Workout
	HR      []HRSample `json:"hr"`
	ZoneMin []int      `json:"zone_min"`
	TRIMP   *int       `json:"trimp"`
}
