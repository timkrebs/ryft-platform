package model

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// RecognitionMemorySetting is the account's learning switch and AI consent eligibility (D397, D398).
type RecognitionMemorySetting struct {
	Enabled bool `json:"enabled"`
	Applies bool `json:"applies"`
}

// RecognitionMemoryPatch is the optional learning switch update in UserPatch.
type RecognitionMemoryPatch struct {
	Enabled *bool `json:"enabled"`
	present bool
}

// IsZero is true when the PATCH leaves out the recognition_memory key.
func (p RecognitionMemoryPatch) IsZero() bool { return !p.present && p.Enabled == nil }

// UnmarshalJSON records whether the field was sent and rejects unknown keys.
func (p *RecognitionMemoryPatch) UnmarshalJSON(raw []byte) error {
	type patch RecognitionMemoryPatch
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	*p = RecognitionMemoryPatch{present: true}
	return dec.Decode((*patch)(p))
}

// RecognitionMemoryRow exports one remembered catalog selection for the account.
type RecognitionMemoryRow struct {
	Label        string     `json:"label"`
	Language     string     `json:"language"`
	FoodID       uuid.UUID  `json:"food_id"`
	Quantity     float64    `json:"quantity"`
	Unit         string     `json:"unit"`
	PortionID    *uuid.UUID `json:"portion_id"`
	TimesChosen  int64      `json:"times_chosen"`
	LastChosenAt time.Time  `json:"last_chosen_at"`
	CreatedAt    time.Time  `json:"created_at"`
}

// NutritionRecognitionCorrectionCounts reports one window total per outcome.
// A nil count is below the disclosure threshold.
type NutritionRecognitionCorrectionCounts struct {
	Kept          *int64 `json:"kept"`
	FoodChanged   *int64 `json:"food_changed"`
	AmountChanged *int64 `json:"amount_changed"`
	Removed       *int64 `json:"removed"`
	Added         *int64 `json:"added"`
}

// NutritionRecognitionCorrectionLabel breaks down the window by label and language.
type NutritionRecognitionCorrectionLabel struct {
	Label    string                               `json:"label"`
	Language string                               `json:"language"`
	Counts   NutritionRecognitionCorrectionCounts `json:"counts"`
}

// NutritionRecognitionCorrections is the operator's aggregate view over inclusive UTC dates.
type NutritionRecognitionCorrections struct {
	From   string                                `json:"from"`
	To     string                                `json:"to"`
	Totals NutritionRecognitionCorrectionCounts  `json:"totals"`
	Labels []NutritionRecognitionCorrectionLabel `json:"labels"`
}
