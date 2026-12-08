package model

import (
	"time"

	"github.com/google/uuid"
)

// FlagNutritionRecognition enables the meal photo pilot for eligible accounts.
const FlagNutritionRecognition = "nutrition.recognition"

// FlagNutritionRecognitionMemory enables recognition learning and correction rates.
const FlagNutritionRecognitionMemory = "nutrition.recognition_memory"

// RecognitionMatchPersonal identifies the remembered first candidate.
const RecognitionMatchPersonal = "personal"

// Meal recognition from a photo (D370-D374; docs/API.md -> Nutrition -> Meal recognition from a photo).
// The rule is "the photo proposes, the user decides,
// the catalog calculates": a draft holds text and catalog IDs, never a nutrient value except inside a candidate's
// proposed_portion, which the catalog computes. Every field of a response is always present (a nullable one is null,
// a list is []), so no response tag has omitempty. Every string enum of a response is open: a value a later server
// adds must not fail a client. The two enums of the image request are closed.

// NutritionRecognitionImagePost is POST /v1/nutrition/recognition/image (D370, D371). The body is JSON, not
// multipart: Image is one JPEG as standard base64 text (Swift's Data encodes the same way), at most 3 MiB decoded, sent
// as upright pixels with the long edge at 1568 px. It is a string, not []byte, on purpose (review of D1): the server
// decodes it only at the image check (row 13), so bad base64 is 422 image_unsupported and not a 400 at decode time,
// and a replay of the client_request_id decodes nothing. A missing or all-zero ClientRequestID is 422.
type NutritionRecognitionImagePost struct {
	ClientRequestID uuid.UUID `json:"client_request_id"` // the idempotency key: a replay answers 200 with the same draft and sends nothing; missing or all zero: 422
	InputMethod     string    `json:"input_method"`      // photo_capture, photo_import (closed in requests; 422 otherwise)
	ConsumedAt      time.Time `json:"consumed_at"`       // the meal's instant, with an offset
	Timezone        string    `json:"timezone"`          // IANA name
	MealType        string    `json:"meal_type"`         // breakfast, lunch, dinner, snack, other (closed in requests)
	Language        string    `json:"language"`          // BCP 47 tag of a language the catalog serves (de, en), no private-use subtag or extension, normalised by the server; required
	Market          *string   `json:"market,omitempty"`  // ISO 3166-1 alpha-2 from the server's list, a hint for the model and the matching
	// AIConsentRevision is GET /v1/me -> ai_consents.meal_photo.revision as the app read it when the user took or chose
	// the photo (Codex r1 on #334, H2). Required: 1 to 64 characters, no control character (row 10, else 422). It must
	// be the account's current revision after the replay check (row 11a), at the admission and at dispatch, else
	// 409 consent_changed with nothing sent or counted. Every meal_photo choice and a withdrawal of the health-data
	// consent replace the revision, so a resend from before either can never be admitted again.
	AIConsentRevision string `json:"ai_consent_revision"`
	Image             string `json:"image"` // standard base64 text of one JPEG; decoded only at the image check (row 13; bad base64 is 422 image_unsupported)
}

// NutritionRecognitionDraft is a suggestion, not a record: the answer of POST /v1/nutrition/recognition/image and of
// GET /v1/nutrition/recognition/{id}. Nothing reaches a meal, the energy balance or the fuel pillar before the
// confirm. An expired, confirmed or discarded draft is a tombstone (D370; security review of D1): it keeps only ID,
// State, CreatedAt, ExpiresAt and MealID. Items and Clarifications are [], and FailureReason, GeneratedBy, Model,
// GeneratedAt and the five request echoes (InputMethod, ConsumedAt, Timezone, MealType, Language) are null: a
// discarded draft's meal time and type are a diet fact the user threw away. On a live draft (ready, no_food, failed)
// the five echoes are always non-null.
type NutritionRecognitionDraft struct {
	ID             uuid.UUID                  `json:"id"`
	State          string                     `json:"state"`          // ready, no_food, failed, expired, confirmed, discarded (open)
	FailureReason  *string                    `json:"failure_reason"` // non-null exactly when State is failed: unclear, invalid_answer, timeout, provider_error (open)
	InputMethod    *string                    `json:"input_method"`   // photo_capture, photo_import (as sent); null on a tombstone
	ConsumedAt     *time.Time                 `json:"consumed_at"`    // as sent; null on a tombstone
	Timezone       *string                    `json:"timezone"`       // as sent; null on a tombstone
	MealType       *string                    `json:"meal_type"`      // as sent; null on a tombstone
	Language       *string                    `json:"language"`       // as sent (normalised); null on a tombstone
	Items          []NutritionRecognitionItem `json:"items"`          // [] unless State is ready (1 to 50 then); never null
	Clarifications []string                   `json:"clarifications"` // hints, never a blocking step; at most 5, each at most 120 characters
	GeneratedBy    *string                    `json:"generated_by"`   // ai whenever a model answer was received (also no_food and failed with unclear or invalid_answer); null for timeout and provider_error and on a tombstone (open)
	Model          *string                    `json:"model"`          // the model that answered; null whenever GeneratedBy is
	GeneratedAt    *time.Time                 `json:"generated_at"`   // when the answer was received; null when none was (timeout, provider_error) and on a tombstone
	CreatedAt      time.Time                  `json:"created_at"`
	ExpiresAt      time.Time                  `json:"expires_at"` // CreatedAt + 24 hours
	MealID         *uuid.UUID                 `json:"meal_id"`    // non-null exactly when State is confirmed
}

// NutritionRecognitionItem is one thing the model saw (D373). Quantity and Unit are both null or both set; a drink
// takes only ml, l, glass or cup. No nutrient value: the catalog calculates, from a candidate's proposed_portion or
// from the meal the confirm saves.
type NutritionRecognitionItem struct {
	ID                    uuid.UUID                       `json:"id"`
	Label                 string                          `json:"label"`                  // the model's words, in the draft's language; at most 80 characters
	Kind                  string                          `json:"kind"`                   // food, drink (open)
	Quantity              *float64                        `json:"quantity"`               // null together with Unit
	Unit                  *string                         `json:"unit"`                   // g, ml, l, glass, cup, piece, slice, tbsp, tsp, bowl, plate, portion (open on the wire)
	Assumptions           []string                        `json:"assumptions"`            // at most 5, each at most 120 characters
	Alternatives          []string                        `json:"alternatives"`           // at most 5, each at most 120 characters
	RecognitionConfidence string                          `json:"recognition_confidence"` // low, medium, high (open): how sure the model is of what it is
	PortionConfidence     string                          `json:"portion_confidence"`     // low, medium, high (open): how sure the model is of the amount
	Candidates            []NutritionRecognitionCandidate `json:"candidates"`             // catalog foods, best first, at most 5; [] = unmatched
}

// NutritionRecognitionCandidate is a catalog food the item matched, from the catalog search and never from the
// model (D373). ProposedPortion is the model's amount as a catalog selection, calculated exactly as the food search
// does; null when the amount cannot be mapped to one.
type NutritionRecognitionCandidate struct {
	FoodID          uuid.UUID             `json:"food_id"`
	Name            string                `json:"name"`
	Brand           string                `json:"brand"`            // "" for a generic food
	MatchConfidence string                `json:"match_confidence"` // low, medium, high (open)
	MatchBasis      []string              `json:"match_basis"`      // name, alias, language, market, favorite, recent (open)
	ProposedPortion *FoodPortionSelection `json:"proposed_portion"`
}

// NutritionRecognitionConfirm is POST /v1/nutrition/recognition/{id}/confirm (D370): the corrected list. The server
// recomputes everything from the chosen catalog records and stores the meal with the draft's input_method and the
// draft's id as the meal's client_request_id. An omitted ConsumedAt, Timezone or MealType keeps the draft's.
type NutritionRecognitionConfirm struct {
	Items      []NutritionRecognitionConfirmItem `json:"items"` // 1 to 50
	ConsumedAt *time.Time                        `json:"consumed_at,omitempty"`
	Timezone   *string                           `json:"timezone,omitempty"`
	MealType   *string                           `json:"meal_type,omitempty"`
	Name       *string                           `json:"name,omitempty"`
	Notes      *string                           `json:"notes,omitempty"`
}

// NutritionRecognitionConfirmItem is one item of the confirm: the meal item rules of POST /v1/nutrition/meals
// (Unit g, ml, portion or serving; portion and serving need PortionID). DraftItemID is the draft item it came from,
// absent or null for an item the user added; D2 stores per item whether the amount was confirmed unedited (D374).
type NutritionRecognitionConfirmItem struct {
	DraftItemID *uuid.UUID `json:"draft_item_id,omitempty"`
	FoodID      uuid.UUID  `json:"food_id"`
	Quantity    float64    `json:"quantity"`
	Unit        string     `json:"unit"` // g, ml, portion, serving
	PortionID   *uuid.UUID `json:"portion_id,omitempty"`
	Language    *string    `json:"language,omitempty"`
}
