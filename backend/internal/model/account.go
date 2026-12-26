package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// AccountHint is GET /v1/me → account_hint: another account on this device.
type AccountHint struct {
	Kind          string    `json:"kind"` // "other_account_on_device"
	OtherProvider *string   `json:"other_provider"`
	OtherLastSync time.Time `json:"other_last_sync"`
}

// User is the account row as GET /v1/me serves it, and the user the handlers load once
// per request (auth.UserFrom). Email and Provider come from the token, not from the
// client.
type User struct {
	Plus         *Plus     `json:"plus,omitempty"`
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`     // display name; from the sign-in (Apple full name), may be empty
	Email        *string   `json:"email"`    // from the token; null when unknown
	Provider     *string   `json:"provider"` // sign-in provider, e.g. "apple"; null when unknown
	TZ           string    `json:"tz"`
	MaxHR        int       `json:"max_hr"`
	SleepBaseMin int       `json:"sleep_base_min"`
	// Where sleep_base_min comes from (default|learned|manual) and the latest
	// learned estimate, also while manual.
	SleepBaseSource     string     `json:"sleep_base_source"`
	SleepBaseLearnedMin *int       `json:"sleep_base_learned_min"`
	SleepBaseLearnedAt  *time.Time `json:"sleep_base_learned_at"`
	// Push preferences (PATCH /v1/me/notifications).
	Notifications NotificationPrefs `json:"notifications"`
	// Beta: access through an invite code, and the current consent.
	BetaAccess bool     `json:"beta_access"`
	Consent    *Consent `json:"consent"`
	// AIConsent is the account's current choice about the coach's model (D367; docs/API.md → The AI consent): null =
	// never asked, the default. Served null until the coach service (C2) records choices. Always present.
	AIConsent *AIConsent `json:"ai_consent"`
	// AIConsentRevision is the AI choice's opaque revision (D367, Codex r1 on #330): it exists before the first
	// choice, a granted must send it back (AIConsentPost.revision) and is compared with it atomically at the write,
	// and every accepted choice replaces it. Served null until the coach service (C2). Always present.
	AIConsentRevision *string `json:"ai_consent_revision"`
	// AIConsents is the account's AI choice per purpose (D372; docs/API.md → The AI consent): the keys are open
	// (coach, meal_photo today), each value is that purpose's state with its own revision. Always present from the
	// implementing server on (D2); null from every server before it, and so from every server today. AIConsent and
	// AIConsentRevision above keep meaning the coach purpose, unchanged.
	AIConsents        map[string]AIConsentPurposeState `json:"ai_consents"`
	RecognitionMemory *RecognitionMemorySetting        `json:"recognition_memory,omitempty"`
	// ConsentRev is the account's consent revision as this request read it (users.consent_rev, D319): every grant
	// that records and every withdrawal bumps it under the apply lock. Never served.
	ConsentRev int64 `json:"-"`
	// The birth year (for the max-HR estimate) and where max_hr comes from
	// (default|estimated|manual).
	BirthYear   *int   `json:"birth_year"`
	MaxHRSource string `json:"max_hr_source"`
	// Apps and devices that sent data in the last 30 days, newest first; set by
	// GET and PATCH /v1/me (the per-request user row does not load them).
	Sources []UserSource `json:"sources"`
	// GET /v1/me only: another account on the X-RYFT-Device-ID device (D91).
	AccountHint *AccountHint `json:"account_hint"`

	Goal             *string    `json:"goal"`
	GoalDetail       *string    `json:"goal_detail"`
	FocusMetrics     []string   `json:"focus_metrics"`
	Sex              *string    `json:"sex"`
	WeightKG         *float64   `json:"weight_kg"`
	WeightSource     *string    `json:"weight_source"`
	WeightMeasuredAt *time.Time `json:"weight_measured_at"`
	// The stored manual reading is one input to the weight resolved by the API.
	WeightManualKG *float64   `json:"-"`
	WeightManualAt *time.Time `json:"-"`
	// BlockedAt is users.blocked_at (D469): set while the operator has blocked the account. Read with the row on
	// every request of api and ingest; never served.
	BlockedAt *time.Time `json:"-"`
}

// Blocked says whether the operator has blocked the account (D469).
func (u User) Blocked() bool { return u.BlockedAt != nil }

// Where User.weight_kg comes from; closed in v1.
const (
	WeightSourceManual    = "manual"
	WeightSourceHealthKit = "healthkit"
)

// FlagSyncFitnessTypes controls access to the additional Fitness sample types.
const FlagSyncFitnessTypes = "sync.fitness_types"

// The 2026-12-17 privacy text was narrowed to the beta's scope before publication
// (D433) and took effect with D440. 2026-12-23 (D443, D458) adds the training import, hydration and
// the Garmin connection (its own list, D455) to that scope and nothing else. 2026-12-22 was withdrawn before
// publication and is on no list. The naming lists below match both texts.

// Training file import is described from October 26, left out by 2026-12-17 and described again by 2026-12-23.
const trainImportPolicyVersions = "2026-10-26 2026-11-26 2026-11-28 2026-12-01 2026-12-08 2026-12-23"

// NamesTrainImport reports whether the policy covers imports from training export files.
func NamesTrainImport(version string) bool {
	for named := range strings.FieldsSeq(trainImportPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// For food diary writes, add a version in the same PR as its privacy text.
const foodDiaryPolicyVersions = "2026-11-26 2026-11-28 2026-12-01 2026-12-08"

// NamesFoodDiary reports whether the policy version covers food diary access.
func NamesFoodDiary(version string) bool {
	for named := range strings.FieldsSeq(foodDiaryPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// The earlier texts cover direct connections generally. Garmin requires its own list below.
const directConnectionPolicyVersions = "2026-12-01 2026-12-08"

// DirectConnectionPolicyVersions provides the naming list for transactional checks.
func DirectConnectionPolicyVersions() []string { return strings.Fields(directConnectionPolicyVersions) }

// NamesDirectConnections reports whether the policy covers providers on the general list.
func NamesDirectConnections(version string) bool {
	for named := range strings.FieldsSeq(directConnectionPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// The first text written to the five requirements of the Garmin program covers (D455)
// Garmin only. Add each later naming version with its privacy text. 2026-12-23 also holds the
// training import and drinks (D458); 2026-12-22 was withdrawn before publication and names nothing.
const garminConnectionPolicyVersions = "2026-12-23"

// GarminConnectionPolicyVersions provides the Garmin list for transactional checks.
func GarminConnectionPolicyVersions() []string { return strings.Fields(garminConnectionPolicyVersions) }

// NamesGarminConnection reports whether the policy covers the direct connection to Garmin.
func NamesGarminConnection(version string) bool {
	for named := range strings.FieldsSeq(garminConnectionPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// NamesConnection checks only the list for this provider.
func NamesConnection(provider, version string) bool {
	if provider == "garmin" {
		return NamesGarminConnection(version)
	}
	return NamesDirectConnections(version)
}

// ConnectionPolicyVersions is the naming list for this provider (D455).
func ConnectionPolicyVersions(provider string) []string {
	if provider == "garmin" {
		return GarminConnectionPolicyVersions()
	}
	return DirectConnectionPolicyVersions()
}

// NamesAnyConnection is for checks before a provider is known.
func NamesAnyConnection(version string) bool {
	return NamesGarminConnection(version) || NamesDirectConnections(version)
}

// FlagConnectGarmin is the allow-list for the direct provider (D459).
const FlagConnectGarmin = "connect.garmin"

// ConnectGate is the one rule for whether an account's direct connection may run now (D257, D459).
type ConnectGate struct {
	Policy  string `json:"-"` // PRIVACY_POLICY_VERSION, the policy in force
	Preview bool   `json:"-"` // CONNECT_GARMIN_PREVIEW=on
}

// PreviewOn reports whether this provider may use the temporary exception.
func (g ConnectGate) PreviewOn(provider string) bool {
	return g.Preview && provider == "garmin" && !NamesConnection(provider, g.Policy)
}

// Open reports whether some account may be served.
func (g ConnectGate) Open(provider string) bool {
	return NamesConnection(provider, g.Policy) || g.PreviewOn(provider)
}

// Versions returns the health consent versions accepted now for this account, or nil for none.
// Each provider is named only by its own list (D455): Garmin by 2026-12-23 on, the others by the general list.
func (g ConnectGate) Versions(provider string, previewAccount bool) []string {
	if NamesConnection(provider, g.Policy) {
		return ConnectionPolicyVersions(provider)
	}
	if previewAccount && g.PreviewOn(provider) {
		return []string{g.Policy}
	}
	return nil
}

// PreviewKind mirrors the four permitted connect kinds. connect itself imports model.
func (ConnectGate) PreviewKind(kind string) bool {
	return kind == "sleep" || kind == "hrv" || kind == "deregistration" || kind == "permissions"
}

// For the daily coach brief, add a version in the same PR as its privacy text.
const coachBriefPolicyVersions = "2026-10-20 2026-10-26 2026-11-26 2026-11-28 2026-12-01 2026-12-08"

// NamesCoachBrief reports whether the policy version covers the daily coach brief.
func NamesCoachBrief(version string) bool {
	for named := range strings.FieldsSeq(coachBriefPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Space-separated policy versions whose text names goal, sex, weight and the new
// HealthKit types: an exact match, read by both gates (PATCH /v1/me sex/weight_kg and
// sync.fitness_types in /v1/sync). 2026-11-28 is the first (D315).
// Every later privacy policy PR must add its version here, in the same PR as its text:
// a version missing from this list closes both gates for every account consenting to it.
const profileBodyPolicyVersions = "2026-11-28 2026-12-01 2026-12-08 2026-12-17 2026-12-23"

// NamesProfileBody reports whether the policy version covers the profile body data.
func NamesProfileBody(version string) bool {
	for named := range strings.FieldsSeq(profileBodyPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Space-separated policy versions whose text names athlete status (D332).
// The 2026-12-17 text retains athlete status in the narrower beta scope (D433, D440).
// Every later privacy policy PR must add its version here too: a missing version
// closes the status gate for every account consenting to it.
const athleteStatusPolicyVersions = "2026-12-17 2026-12-23"

// NamesAthleteStatus reports whether the policy version covers athlete status.
func NamesAthleteStatus(version string) bool {
	for named := range strings.FieldsSeq(athleteStatusPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Add a version when its text names the decision log (D361).
const coachDecisionPolicyVersions = ""

// CoachDecisionPolicyVersions lists the policies that name the decision log.
func CoachDecisionPolicyVersions() []string { return strings.Fields(coachDecisionPolicyVersions) }

// NamesCoachDecisions reports whether the policy version covers the decision log.
func NamesCoachDecisions(version string) bool {
	for named := range strings.FieldsSeq(coachDecisionPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Add a version when its text names the nutrition pilot (D422, D433).
const nutritionPilotPolicyVersions = ""

// NamesNutritionPilot reports whether the policy covers N2R, CGM and training-to-nutrition coaching.
func NamesNutritionPilot(version string) bool {
	for named := range strings.FieldsSeq(nutritionPilotPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Space-separated policy versions whose text names RYFT Age (D336).
// Add each naming version in the same PR as its privacy text. 2026-12-01 is the first (D337).
const ryftAgePolicyVersions = "2026-12-01 2026-12-08 2026-12-17 2026-12-23"

// RyftAgePolicyVersions returns the naming versions for the API's sweep.
func RyftAgePolicyVersions() []string { return strings.Fields(ryftAgePolicyVersions) }

// NamesRyftAge reports whether the policy version covers RYFT Age.
func NamesRyftAge(version string) bool {
	for named := range strings.FieldsSeq(ryftAgePolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Space-separated policy versions whose text names sex among the inputs to Strain (the heart-rate weighting and the
// rated-workout load), a purpose of its own under Art. 9(2)(a). The 2026-12-17 text retains this use (D433, D440).
// Add each later naming version with its text: a missing version
// scores Strain at the midpoint for every account consenting to it (D310).
const sexInStrainPolicyVersions = "2026-12-17 2026-12-23"

// NamesSexInStrain reports whether the policy version covers the profile sex as a Strain input.
func NamesSexInStrain(version string) bool {
	for named := range strings.FieldsSeq(sexInStrainPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// Space-separated policy versions whose text names sex among coaching's inputs (resting energy, workout physiology
// and energy availability in the coaching plan), a use of its own: naming sex for Strain does not cover it (D357,
// D375). Add a version with its naming text (D433).
const sexInCoachingPolicyVersions = ""

// NamesSexInCoaching reports whether the policy version covers the profile sex as a coaching input.
func NamesSexInCoaching(version string) bool {
	for named := range strings.FieldsSeq(sexInCoachingPolicyVersions) {
		if version == named {
			return true
		}
	}
	return false
}

// RyftAgeAdultYears is how many calendar years must lie between the birth year and a date's year before RYFT Age or
// the per-day heart-zone values may be computed for that date (D336). RYFT stores the birth year only, so in the year
// someone turns 18 it cannot tell 17 from 18: 19 years by the calendar means certainly 18.
const RyftAgeAdultYears = 19

// RyftAgeAdult reports whether a date in year is certainly on or after the 18th birthday of someone born in
// birthYear (D336).
func RyftAgeAdult(year, birthYear int) bool { return year-birthYear >= RyftAgeAdultYears }

// Where User.max_hr comes from; closed in v1.
const (
	HRSourceDefault   = "default"   // 190, nothing known
	HRSourceEstimated = "estimated" // Tanaka, from the birth year
	HRSourceManual    = "manual"    // set with PATCH /v1/me
)

// Consent is the current, unrevoked consent to health-data processing.
type Consent struct {
	PolicyVersion string    `json:"policy_version"`
	GrantedAt     time.Time `json:"granted_at"`
	// ID is the grant's row (consents.id): the rechecks compare it, so a later grant of the same version is never
	// taken for the one a request was admitted with (D319). Never served.
	ID int64 `json:"-"`
}

// ConsentPost is POST /v1/me/consent.
type ConsentPost struct {
	PolicyVersion string  `json:"policy_version"`
	AppVersion    *string `json:"app_version"`
}

// AIConsent is the account's current AI choice (D367): User.ai_consent. A choice of its own, apart from Consent: a
// user can say yes to RYFT and no to the model. Choice is open in responses (granted, declined).
type AIConsent struct {
	Choice        string    `json:"choice"`         // granted, declined (open in responses)
	PolicyVersion string    `json:"policy_version"` // the privacy version the choice was made under
	DecidedAt     time.Time `json:"decided_at"`
}

// AIConsentPost is POST /v1/me/ai-consent (D367). choice is a closed request enum: granted or declined. Revision is
// User.ai_consent_revision as the screen read it: required for granted (compared atomically at the write, 409
// consent_changed on a mismatch), never read for declined. It is optional raw JSON (Codex r2 on #330, finding 3), so
// no value of it (absent, null, a number, an object, any length) can fail the decode before the handler has applied
// the declined rule; only GrantRevision interprets it, for a granted.
//
// Purpose (D372) says which AI use the choice is about: a closed request enum, coach or meal_photo. Absent or null
// means coach, so every existing client keeps its meaning; anything else (another string, a number, an object) is 422
// (PurposeOrDefault). Like Revision it is raw JSON, so no value of it fails the decode (a 400) before the handler has
// answered 422 itself. The revision a granted carries is the one of that purpose (User.ai_consents[purpose].revision;
// for coach also ai_consent_revision).
type AIConsentPost struct {
	Choice        string          `json:"choice"` // granted, declined (closed in requests)
	PolicyVersion string          `json:"policy_version"`
	AppVersion    string          `json:"app_version"`
	Revision      json.RawMessage `json:"revision,omitempty"`
	Purpose       json.RawMessage `json:"purpose,omitempty"` // coach, meal_photo (closed in requests); absent or null = coach; read only by PurposeOrDefault
}

// The meal photo provider routes, equal to MEAL_PHOTO_PROVIDER's values.
const (
	MealPhotoRouteAnthropic = "anthropic" // Anthropic PBC, USA, direct API (D384).
	MealPhotoRouteVertex    = "vertex"    // Google Cloud Vertex AI, eu (closed until a privacy version names it).
)

// mealPhotoAIPolicies lists every privacy policy version whose text names meal photo processing, with the one
// provider route that text names. Add a version in the same PR as its privacy text (D372, D386). Keep published versions: a grant counts only while its version is listed (gate 7). 2026-12-08 is the first: the direct Anthropic
// API, the photo never stored, drafts 24 hours (D384, D389).
var mealPhotoAIPolicies = map[string]string{
	"2026-12-08": MealPhotoRouteAnthropic,
}

// NamesMealPhotoAI reports whether the policy version covers meal photo processing on the given route.
func NamesMealPhotoAI(version, route string) bool {
	named, listed := mealPhotoAIPolicies[version]
	return listed && route != "" && named == route
}

// Add each later version that names public meal-photo access with its privacy text (D420, D433).
const mealPhotoPublicPolicyVersions = ""

// NamesMealPhotoPublic reports whether the policy version covers public meal-photo access.
func NamesMealPhotoPublic(version string) bool {
	for named := range strings.FieldsSeq(mealPhotoPublicPolicyVersions) {
		if named == version {
			return true
		}
	}
	return false
}

// The purposes of an AI consent (D372). The request enum is closed; the keys of User.ai_consents are open.
const (
	AIPurposeCoach     = "coach"
	AIPurposeMealPhoto = "meal_photo"
)

// PurposeOrDefault is the purpose the choice is about: coach when Purpose is absent or null, else the JSON string when
// it is "coach" or "meal_photo". ok is false for anything else (another string, an empty one, another case, a number,
// an object), and the request is then 422, a declined too: there is no such purpose to decline.
func (p AIConsentPost) PurposeOrDefault() (purpose string, ok bool) {
	if len(p.Purpose) == 0 || bytes.Equal(bytes.TrimSpace(p.Purpose), []byte("null")) {
		return AIPurposeCoach, true
	}
	if err := json.Unmarshal(p.Purpose, &purpose); err != nil {
		return "", false
	}
	switch purpose {
	case AIPurposeCoach, AIPurposeMealPhoto:
		return purpose, true
	}
	return "", false
}

// AIConsentPurposeState is one purpose's AI choice, a value of User.ai_consents (D372); the Swift mirror uses the same
// name (its AIConsentState is the open choice string, C1). Choice is null while the purpose was
// never asked (then PolicyVersion and DecidedAt are null too); it is open in responses (granted, declined). Revision
// is always a string: it exists before the first choice, is replaced by every accepted choice of this purpose, and a
// granted for this purpose sends it back (AIConsentPost.revision). For coach the three fields equal User.ai_consent
// and User.ai_consent_revision.
type AIConsentPurposeState struct {
	Choice        *string    `json:"choice"` // granted, declined (open); null = never asked
	PolicyVersion *string    `json:"policy_version"`
	DecidedAt     *time.Time `json:"decided_at"`
	Revision      string     `json:"revision"`
}

// AIConsentRevisionMaxLen is the longest revision a granted may carry, in characters (User.ai_consent_revision).
const AIConsentRevisionMaxLen = 64

// GrantRevision is the revision a granted carries: a JSON string of 1 to AIConsentRevisionMaxLen characters without a
// control character. ok is false for anything else (absent, null, a number, an object, an empty, longer or
// control-character string), and a granted is then 422. A declined never calls it.
func (p AIConsentPost) GrantRevision() (rev string, ok bool) {
	if len(p.Revision) == 0 {
		return "", false
	}
	if err := json.Unmarshal(p.Revision, &rev); err != nil {
		return "", false
	}
	if rev == "" || utf8.RuneCountInString(rev) > AIConsentRevisionMaxLen {
		return "", false
	}
	for _, r := range rev {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return rev, true
}

// InvitePost is POST /v1/me/invite.
type InvitePost struct {
	Code string `json:"code"`
}

// ValidTZ reports whether name is an IANA time zone name a user may store. Go's time.LoadLocation also takes ""
// (UTC) and "Local" (the process's zone), which are not zone names and which PostgreSQL's AT TIME ZONE refuses, so
// both are turned away here (Codex r2 on #324).
func ValidTZ(name string) bool {
	if name == "" || name == "Local" || strings.ContainsAny(name, " \t\r\n") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// UserPatch is PATCH /v1/me. A nil field is left as it is; setting max_hr or
// sleep_base_min makes the user's value the source (manual) until the matching *_manual
// field says otherwise.
type UserPatch struct {
	TZ    *string `json:"tz,omitempty"`
	MaxHR *int    `json:"max_hr,omitempty"` // sets the source to manual
	// false: back to the estimate (or 190 without a birth year); true: keep as manual.
	MaxHRManual  *bool `json:"max_hr_manual,omitempty"`
	BirthYear    *int  `json:"birth_year,omitempty"`
	SleepBaseMin *int  `json:"sleep_base_min,omitempty"` // sets the source to manual
	// false: back to the learned estimate (or the default); true: keep as manual.
	SleepBaseManual   *bool                         `json:"sleep_base_manual,omitempty"`
	Goal              optionalProfileValue[string]  `json:"goal,omitzero"`
	GoalDetail        optionalProfileValue[string]  `json:"goal_detail,omitzero"`
	Sex               optionalProfileValue[string]  `json:"sex,omitzero"`
	WeightKG          optionalProfileValue[float64] `json:"weight_kg,omitzero"`
	RecognitionMemory RecognitionMemoryPatch        `json:"recognition_memory,omitzero"`
}

// SetsProfileBody reports whether the patch needs consent: it sets sex or weight_kg to a
// value. Clearing either to null removes data and needs none (D316).
func (p UserPatch) SetsProfileBody() bool { return p.Sex.Value != nil || p.WeightKG.Value != nil }

// optionalProfileValue distinguishes an absent property from an explicit null.
type optionalProfileValue[T string | float64] struct {
	Set   bool
	Value *T
}

func (o *optionalProfileValue[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if err := json.Unmarshal(b, &o.Value); err != nil {
		return errors.New("invalid profile field value")
	}
	return nil
}

func (o optionalProfileValue[T]) IsZero() bool { return !o.Set }

func (o optionalProfileValue[T]) MarshalJSON() ([]byte, error) { return json.Marshal(o.Value) }
