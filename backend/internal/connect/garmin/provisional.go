package garmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// Settled identity response (D451).
type identityAnswer struct {
	UserID string `json:"userId"`
}

// The settled lookup response needs only permissions. A change notice also
// identifies the account, summary and Unix change time (D454).
type permissionsAnswer struct {
	header
	Permissions []string `json:"permissions"`
}

// Settled token response (D451). Both lifetimes are seconds. Ignore scope and jti.
type tokenAnswer struct {
	Access         string `json:"access_token"`
	Refresh        string `json:"refresh_token"`
	Type           string `json:"token_type"`
	Expires        int64  `json:"expires_in"`
	RefreshExpires *int64 `json:"refresh_token_expires_in"`
	Error          string `json:"error"`
}

// Settled export permissions (D451). Other names confer no access.
const (
	health   = "HEALTH_EXPORT"
	activity = "ACTIVITY_EXPORT"
)

var permissionFor = map[string]string{
	model.KindEnergy: health, model.KindHR: health, model.KindHRV: health, model.KindSleep: health, model.KindSteps: health,
	model.KindWorkout: activity,
}

// Required is the minimum for a usable grant: sleep and HRV need HEALTH_EXPORT. ACTIVITY_EXPORT is checked per
// kind (Covers), so a user who shares health data only stays connected.
func (*Provider) Required() []string { return []string{health} }

// Covers checks the grant for this kind. Notices never need data access.
func (*Provider) Covers(kind string, permissions []string) bool {
	if kind == connect.KindPermissions || kind == connect.KindDeregistration {
		return true
	}
	switch kind {
	case connect.KindDaily:
		kind = model.KindSteps
	case connect.KindActivity:
		kind = model.KindWorkout
	}
	need, ok := permissionFor[kind]
	return ok && slices.Contains(permissions, need)
}

func validID(s string) bool {
	return len(s) > 0 && len(s) <= 128 && utf8.ValidString(s) && !strings.ContainsRune(s, utf8.RuneError) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func readPermissions(raw []byte) (permissionsAnswer, error) {
	var a permissionsAnswer
	if !utf8.Valid(raw) || json.Unmarshal(raw, &a) != nil || a.Permissions == nil || len(a.Permissions) > model.MaxProviderPermissions ||
		a.Changed != nil && *a.Changed < 0 {
		return permissionsAnswer{}, connect.ErrBadRecord
	}
	for _, p := range a.Permissions {
		if p == "" || len(p) > 64 || strings.IndexFunc(p, func(r rune) bool { return r < ' ' || r > '~' }) >= 0 {
			return permissionsAnswer{}, connect.ErrBadRecord
		}
	}
	return a, nil
}

// PermissionsItem keys notices by provider account, independent of delivery or permission list.
func PermissionsItem(raw json.RawMessage) (connect.PushItem, error) {
	a, err := readPermissions(raw)
	if err != nil || !validID(a.UserID) || !a.validSummary() || a.Changed == nil || a.Kind != "" && a.Kind != connect.KindPermissions {
		return connect.PushItem{}, connect.ErrBadRecord
	}
	return connect.PushItem{Kind: connect.KindPermissions, ProviderUserID: a.UserID, RecordID: fmt.Sprintf("%x", connect.Hash(a.UserID)), Version: *a.Changed, Payload: raw}, nil
}

// Grant refusal names, provisional until the owner's recorded shapes (D454).
func tokenRefusal(status int, code string) error {
	if status == http.StatusBadRequest || status == http.StatusUnauthorized {
		switch code {
		case "invalid_grant", "invalid_code", "invalid_refresh_token":
			return connect.ErrInvalidGrant
		case "access_denied":
			return connect.ErrDenied
		}
	}
	return nil
}

// Only 403 confirms an already ended registration (D451).
func registrationResult(status int) error {
	switch status {
	case http.StatusForbidden:
		return connect.ErrGone
	case http.StatusUnauthorized:
		return connect.ErrInvalidGrant
	}
	if status/100 == 2 {
		return nil
	}
	return errors.New("garmin: deregistration failed")
}

// Only the four data envelope keys remain provisional (D454). The permission
// notice key differs from our route name.
var envelopes = map[string]string{
	connect.KindSleep: "sleeps", connect.KindHRV: "hrv", connect.KindDaily: "dailies", connect.KindActivity: "activities",
	connect.KindPermissions: "userPermissionsChange", connect.KindDeregistration: "deregistrations",
}

type header struct {
	identityAnswer
	Summary string `json:"summaryId"`
	Changed *int64 `json:"changeTimeInSeconds"`
	Kind    string `json:"kind"` // optional discriminator, in inbox vocabulary
}

func (h header) validSummary() bool {
	return h.Summary != "" && !strings.ContainsAny(h.Summary, "\x00\uFFFD")
}

// Times are Unix seconds and durations are seconds.
const (
	startKey    = "startTimeInSeconds"
	durationKey = "durationInSeconds"
)

// The outer structure of a sleep and an HRV summary as the owner observed it (D468): key names and JSON types.
// The owner's synthetic failed-*.json (24 Dec) confirm A3 (sleepLevelsMap). They keep only structure and order, so
// meanings and magnitudes (A1, A2, A4 beyond ENHANCED_FINAL, A5, A6) stay marked "Assumption (D468)".
const (
	dayKey    = "calendarDate"             // the wake day, YYYY-MM-DD
	offsetKey = "startTimeOffsetInSeconds" // the night's local offset; never added to an instant
	endKey    = "endTimeInSeconds"         // of an interval in sleepLevelsMap
)

// Assumption (D468) A5: the local offset of the night is at most 14 hours either way.
const maxOffset = 14 * 60 * 60

// Sleep fields (D468).
const (
	levelsKey     = "sleepLevelsMap"
	validationKey = "validation"
)

// sleepLevelsMap's keys are level names: deep, light, rem and awake, as in the owner's fixture (D468, A3 confirmed).
// Others (unmeasurable, anything new) are no stage: their intervals are skipped and counted.
var levels = map[string]string{"deep": model.SleepDeep, "light": model.SleepCore, "rem": model.SleepREM, "awake": model.SleepAwake}

// Assumption (D468) A4: only these validation values finalise a night. Every other one, or none, is provisional.
var finalValidation = map[string]bool{"ENHANCED_FINAL": true, "AUTO_FINAL": true}

// The night's duration sums: consumed and checked, never turned into stages (D468). Naps and unmeasurable time
// are never sleep.
var sleepSums = []string{"awakeDurationInSeconds", "deepSleepDurationInSeconds", "lightSleepDurationInSeconds",
	"remSleepInSeconds", "totalNapDurationInSeconds", "unmeasurableSleepInSeconds"}

// The provider's own scores and the optional respiration and SpO2 series: consumed, never used (D468).
var sleepIgnored = []string{"overallSleepScore", "sleepScores", "timeOffsetSleepRespiration", "timeOffsetSleepSpo2"}

// HRV fields (D468).
const (
	averageKey = "lastNightAvg"
	highestKey = "lastNight5MinHigh" // a separate maximum, never a sample
	valuesKey  = "hrvValues"
)

// Daily fields, provisional until the owner's recorded shapes (D454).
var dailyFields = []struct{ name, typ, unit string }{
	{"restingHeartRate", model.SampleRestingHR, "bpm"},
	{"steps", model.SampleSteps, "count"},
}

// Activity field, provisional until the owner's recorded shapes (D454).
const activityKey = "activityType"
