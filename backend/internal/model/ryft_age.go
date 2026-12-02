package model

import "time"

// FlagRyftAge controls GET /v1/age (D336).
const FlagRyftAge = "age.enabled"

// RyftAgeInputModel is the first scoring model with reliable heart-zone keys and provenance
// for resting heart rate and device sleep (D339).
const RyftAgeInputModel = "2026.12.1"

// RyftAge is the live window response from GET /v1/age.
type RyftAge struct {
	Status           string             `json:"status"`
	Age              *float64           `json:"age"`
	ChronologicalAge *int               `json:"chronological_age"`
	Delta            *float64           `json:"delta"`
	Interval         *RyftAgeInterval   `json:"interval"`
	Confidence       *string            `json:"confidence"`
	Trend            *float64           `json:"trend"`
	Window           *RyftAgeWindow     `json:"window"`
	FloorApplied     bool               `json:"floor_applied"`
	Locked           *RyftAgeLocked     `json:"locked"`
	Components       []RyftAgeComponent `json:"components"`
	Options          []RyftAgeOption    `json:"options"`
	History          []RyftAgeWeek      `json:"history"`
	ModelVersion     *string            `json:"model_version"`
}

// RyftAgeInterval is the age range from the counted days.
type RyftAgeInterval struct {
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
	Level int     `json:"level"`
}

// RyftAgeWindow identifies the dates, blocks and days used for the result.
type RyftAgeWindow struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Days        int    `json:"days"`
	Weeks       int    `json:"weeks"`
	ValidWeeks  int    `json:"valid_weeks"`
	CountedDays int    `json:"counted_days"`
}

// RyftAgeLocked explains why an account has yet to reach a shown age.
type RyftAgeLocked struct {
	Reason   string           `json:"reason"`
	Progress *RyftAgeProgress `json:"progress"`
}

// RyftAgeProgress gives the valid-week count and the two display thresholds.
type RyftAgeProgress struct {
	ValidWeeks          int `json:"valid_weeks"`
	WeeksForPreliminary int `json:"weeks_for_preliminary"`
	WeeksForFull        int `json:"weeks_for_full"`
}

// RyftAgeComponent describes one input, its quality and its contribution in years.
type RyftAgeComponent struct {
	Input    string   `json:"input"`
	Value    *float64 `json:"value"`
	Unit     string   `json:"unit"`
	Years    float64  `json:"years"`
	State    string   `json:"state"`
	Quality  string   `json:"quality"`
	Source   *string  `json:"source"`
	Needs    []string `json:"needs"`
	Expected *float64 `json:"expected,omitempty"`
}

// RyftAgeOption describes the effect of changing one input while holding the others fixed.
type RyftAgeOption struct {
	Input       string  `json:"input"`
	Current     float64 `json:"current"`
	Target      float64 `json:"target"`
	Unit        string  `json:"unit"`
	YearsGained float64 `json:"years_gained"`
	Age         float64 `json:"age"`
}

// RyftAgeWeek is a closed week in the account’s history.
type RyftAgeWeek struct {
	WeekEnd          string             `json:"week_end"`
	WindowFrom       string             `json:"window_from"`
	Status           string             `json:"status"`
	Age              float64            `json:"age"`
	ChronologicalAge int                `json:"chronological_age"`
	Delta            float64            `json:"delta"`
	Interval         *RyftAgeInterval   `json:"interval"`
	Confidence       string             `json:"confidence"`
	ValidWeeks       int                `json:"valid_weeks"`
	FloorApplied     bool               `json:"floor_applied"`
	Components       []RyftAgeComponent `json:"components"`
	ModelVersion     string             `json:"model_version"`
	ComputedAt       time.Time          `json:"computed_at"`
}
