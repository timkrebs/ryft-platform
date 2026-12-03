package model

import "time"

// The coach's daily brief (D358, D359, D360, D361; docs/API.md -> Coach, not
// served yet).
// Wire types only: no handler, store or rule uses them yet. Every field is
// always present on the wire (a nullable one is null, a list is []), so no tag
// has omitempty. Every string enum is open: a value a later server adds must
// not fail a client.

// CoachBrief is GET /v1/coach/brief: one account's brief for one local day,
// computed on read. It carries codes and numbers, never display text.
type CoachBrief struct {
	Day         string            `json:"day"`   // the brief's local day, YYYY-MM-DD
	AsOf        time.Time         `json:"as_of"` // when the server computed it
	Stale       bool              `json:"stale"` // day is before the account's local today
	Setup       CoachSetup        `json:"setup"`
	Stance      string            `json:"stance"` // build, hold, ease, recover, paused (open)
	Train       CoachTrain        `json:"train"`
	Fuel        *CoachFuel        `json:"fuel"`    // null without a coaching plan
	Recover     *CoachRecover     `json:"recover"` // null without a usual wake time
	Reasons     []CoachReason     `json:"reasons"`
	Confidence  CoachConfidence   `json:"confidence"`
	Calibration *CoachCalibration `json:"calibration"` // null once nothing is calibrating
	Guardrails  []CoachGuardrail  `json:"guardrails"`
	Yesterday   *CoachYesterday   `json:"yesterday"` // null without a score row and a plan for yesterday
	Levers      []CoachStep       `json:"levers"`    // at most two, behaviours only
	Plus        *CoachPlus        `json:"plus"`      // the coach's note (D366): null while coach.enabled is off and before C2
}

// CoachSetup says whether the account has what the coaching plan needs.
type CoachSetup struct {
	State   string   `json:"state"`   // ready, incomplete, not_started (open)
	Missing []string `json:"missing"` // birth_year, goal, height, weight, nutrition_access, consent (open)
}

// CoachTrain is the day's strain target after the brief's shifts.
type CoachTrain struct {
	StrainTarget *CoachRange `json:"strain_target"` // null without a target
	Shift        []string    `json:"shift"`         // load_above_usual, load_below_usual, fuel_low, availability_red (open)
}

// CoachRange is a strain range on the 0-21 scale, one decimal.
type CoachRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// CoachFuel is the day's coaching plan as the brief shows it.
type CoachFuel struct {
	EnergyKcal         int             `json:"energy_kcal"`
	ProteinG           int             `json:"protein_g"`
	CarbG              int             `json:"carb_g"`
	FatG               int             `json:"fat_g"`
	Deficit            string          `json:"deficit"`              // active, loosened, paused, none (open)
	DeficitReason      *string         `json:"deficit_reason"`       // exactly when deficit is paused or loosened: the plan's deficit_suspended_reason values, or signals (open)
	DeficitSignals     []string        `json:"deficit_signals"`      // load_above_usual, recovery_low, fuel_low, in that order; non-empty only when deficit_reason is signals, else [] (open)
	SessionClass       string          `json:"session_class"`        // the plan's classes (open)
	SessionClassSource string          `json:"session_class_source"` // session, race, target, none (open)
	Delta              *CoachFuelDelta `json:"delta"`                // null without yesterday's plan
}

// CoachFuelDelta is today's plan minus the plan served for yesterday.
type CoachFuelDelta struct {
	EnergyKcal int    `json:"energy_kcal"`
	ProteinG   int    `json:"protein_g"`
	CarbG      int    `json:"carb_g"`
	FatG       int    `json:"fat_g"`
	Reason     string `json:"reason"` // deficit_paused, deficit_loosened, deficit_resumed, session_class, race_window, other (open)
}

// CoachRecover is tonight's sleep window.
type CoachRecover struct {
	BedtimeFrom string `json:"bedtime_from"` // local HH:MM
	BedtimeTo   string `json:"bedtime_to"`   // local HH:MM
	Wake        string `json:"wake"`         // local HH:MM
	NeedMin     int    `json:"need_min"`
}

// CoachReason is one input behind the brief, as a code and numbers.
type CoachReason struct {
	Code    string   `json:"code"`    // open
	Pillar  *string  `json:"pillar"`  // training, recovery, fuel, or null (open)
	Value   *float64 `json:"value"`   // in Unit
	Usual   *float64 `json:"usual"`   // the account's usual, in Unit
	Unit    *string  `json:"unit"`    // score, load_weekly, kcal_per_day, kcal_per_kg_ffm (open)
	Days    *int     `json:"days"`    // days the value rests on
	Quality string   `json:"quality"` // measured, estimated, missing (open)
	Source  *string  `json:"source"`  // wearable or checkin for recovery_*, null otherwise (open; D369, CB3; served from C2)
}

// CoachConfidence says how sure the brief is, per pillar and overall.
type CoachConfidence struct {
	Overall  string `json:"overall"`  // high, medium, low (open)
	Training string `json:"training"` // measured, estimated, missing (open)
	Recovery string `json:"recovery"`
	Fuel     string `json:"fuel"`
}

// CoachCalibration is how far the account's baselines are from ready.
type CoachCalibration struct {
	LoadDays       int `json:"load_days"`
	LoadDaysNeeded int `json:"load_days_needed"`
	Nights         int `json:"nights"`
	NightsNeeded   int `json:"nights_needed"`
}

// CoachGuardrail is a fuel guardrail that is active and what it changed.
type CoachGuardrail struct {
	Code       string    `json:"code"`    // availability_red, availability_yellow (open)
	Since      string    `json:"since"`   // YYYY-MM-DD
	Changed    []string  `json:"changed"` // target_capped, deficit_paused, energy_raised, carb_floor (open)
	ClearsWhen CoachStep `json:"clears_when"`
}

// CoachStep is one behaviour the account can do.
type CoachStep struct {
	Code string `json:"code"` // eat_to_plan, sleep_window, easy_day, check_in (open)
	Days *int   `json:"days"`
}

// CoachYesterday is how yesterday went against what the brief said.
type CoachYesterday struct {
	Strain           *float64    `json:"strain"`
	StrainTarget     *CoachRange `json:"strain_target"`
	EnergyKcal       *int        `json:"energy_kcal"`
	EnergyTargetKcal *int        `json:"energy_target_kcal"` // the target the day closed with
	Stance           *string     `json:"stance"`             // from the decision log
	Effect           []string    `json:"effect"`             // target_lowered, target_raised, deficit_paused, deficit_loosened, carbs_raised (open)
}

// CoachDecision is one row of the decision log: GET /v1/coach/decisions.
type CoachDecision struct {
	Day             string        `json:"day"`
	Brief           CoachBrief    `json:"brief"` // as produced
	ModelVersion    string        `json:"model_version"`
	CoachingVersion string        `json:"coaching_version"`
	WrittenAt       time.Time     `json:"written_at"`
	Outcome         *CoachOutcome `json:"outcome"` // null until the day is final
}

// CoachOutcome is what the day turned out to be.
type CoachOutcome struct {
	Strain           *float64  `json:"strain"`
	EnergyKcal       *int      `json:"energy_kcal"`
	EnergyTargetKcal *int      `json:"energy_target_kcal"`
	AthleteStatus    *string   `json:"athlete_status"`
	FinalAt          time.Time `json:"final_at"`
}
