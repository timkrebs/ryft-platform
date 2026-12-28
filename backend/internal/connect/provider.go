package connect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// Limits of a push (design 7.2). The hook reads at most MaxPushBytes, cuts at most MaxItems items from it, and
// stores an item only up to MaxItemBytes of payload and MaxRecordIDLen of record id.
const (
	MaxPushBytes   = 4 << 20
	MaxItemBytes   = 256 << 10
	MaxItems       = 500
	MaxRecordIDLen = 128
	// MaxSpan is the longest stretch of time one record's rows may cover (a night and the evening before it): a
	// record that spans more is refused as a bad record, and it bounds the replacement's scan.
	MaxSpan = 36 * time.Hour
	// MaxRows bounds the sleep segments, workouts and samples of one record, apart from its overnight series.
	MaxRows = 600
	// MaxSeriesRows bounds each optional overnight series of one record (Records.Series: a sleep's respiration or
	// oxygen points) on its own, outside MaxRows, so a long night never pushes out its segments or the other
	// series. 1440 is one point a minute over 24 hours: a 16-hour sleep at that cadence is 960, and 24 hours leaves
	// room for a record that covers a whole day without letting one record write without bound. The cadence is not
	// confirmed (the owner's anonymized night has renumbered keys; D471, D472): the shape line measures it while
	// the switches are off, and a denser series (one point a second) is dropped whole, never cut to a subset.
	MaxSeriesRows = 1440
)

// The unit classes of a SeriesShape: every value in (0,1], every value in (1,100], or anything else.
const (
	UnitFraction = "fraction"
	UnitPercent  = "percent"
	UnitOther    = "other"
)

// SeriesShape is what an unread optional series looks like (D472's evidence while its switch is off): a coarse
// count, the median spacing and a unit class. Never a value, an offset, a date or the exact count.
type SeriesShape struct {
	Series       string // closed: "respiration" or "spo2"
	PointsBucket string // the series' entries, valid or not, as PointsBucket buckets them
	SpacingS     int64  // the median gap in whole seconds between the sorted valid offsets; 0 under two
	UnitClass    string // UnitFraction, UnitPercent or UnitOther
}

// PointsBucket is n in a closed set of coarse buckets: "<100", "100-499", "500-999", "1000-1440" (up to
// MaxSeriesRows) or ">1440".
func PointsBucket(n int) string {
	switch {
	case n < 100:
		return "<100"
	case n < 500:
		return "100-499"
	case n < 1000:
		return "500-999"
	case n <= MaxSeriesRows:
		return "1000-1440"
	}
	return ">1440"
}

// The kinds of an inbox item. Closed; others are counted bad_item.
const (
	KindDaily          = "daily"
	KindActivity       = "activity"
	KindSleep          = "sleep"
	KindHRV            = "hrv"
	KindDeregistration = "deregistration"
	KindPermissions    = "permissions"
)

// KnownKind says whether kind is a supported inbox kind.
func KnownKind(kind string) bool {
	switch kind {
	case KindSleep, KindHRV, KindDaily, KindActivity, KindDeregistration, KindPermissions:
		return true
	}
	return false
}

// LinkNotice identifies link maintenance that must reach an active account even after
// withdrawal. Garmin permission changes contain no health records (D452).
func LinkNotice(provider, kind string) bool {
	return kind == KindDeregistration || provider == "garmin" && kind == KindPermissions
}

// The errors an adapter may return. Anything else is transient.
var (
	// ErrUnverified: the push does not carry a valid proof of its origin (answered 401).
	ErrUnverified = errors.New("connect: push not verified")
	// ErrBadPush: the verified body cannot be split into items (answered 400).
	ErrBadPush = errors.New("connect: bad push body")
	// ErrBadRecord: a stored item does not map to records (the inbox row fails, kept 7 days).
	ErrBadRecord = errors.New("connect: bad record")
	// ErrInvalidGrant: the provider refused a credential. This does not confirm deregistration.
	ErrInvalidGrant = errors.New("connect: invalid grant")
	// ErrDenied: the user declined at the provider.
	ErrDenied = errors.New("connect: access denied")
	// ErrGone: the provider no longer knows the grant (a deregistration is done).
	ErrGone = errors.New("connect: grant gone")
)

// ParseError is a bad record with a reason code from a small fixed set (D468), for the consumer's log. It is
// ErrBadRecord to errors.Is.
type ParseError struct{ Code string }

func (e ParseError) Error() string { return "connect: bad record: " + e.Code }
func (e ParseError) Unwrap() error { return ErrBadRecord }

// The reason codes a ParseError may carry. Closed: anything else is logged as "other".
var parseCodes = map[string]bool{
	"type": true, "start": true, "duration": true, "offset": true, "day": true, "average": true, "levels": true,
	"size": true, "daily": true, "activity": true, "permissions": true,
}

// ParseReason is err's bounded reason code: one of the fixed set, or "other".
func ParseReason(err error) string {
	var pe ParseError
	if errors.As(err, &pe) && parseCodes[pe.Code] {
		return pe.Code
	}
	return "other"
}

// Grant is what an exchange or a refresh returns. The api seals Access and Refresh; nothing here logs them.
type Grant struct {
	ProviderUserID  string
	Access, Refresh string
	AccessExpires   time.Time
	RefreshDue      time.Time // zero: never refresh
	Permissions     []string
}

// OAuth is the half of a provider that holds and uses tokens: the api's.
type OAuth interface {
	// AuthorizeURL is the provider's authorize URL for the state. codeChallenge is the S256 challenge of the
	// verifier (Challenge). An adapter builds the query with SetPKCE, so code_challenge_method is always S256, and
	// its test runs the URL through CheckPKCE.
	AuthorizeURL(state, codeChallenge, redirectURI string) (string, error)
	Exchange(ctx context.Context, code, verifier, redirectURI string) (Grant, error)
	Refresh(ctx context.Context, refreshToken string) (Grant, error)
	// Deregister ends the grant at the provider; ErrGone when it no longer knows it.
	Deregister(ctx context.Context, g Grant) error
	// Required are the permissions a usable grant must hold.
	Required() []string
}

// PushItem is one record of a verified push body, cut out by SplitPush.
type PushItem struct {
	Kind           string // closed: KindSleep, KindHRV, KindDaily, KindActivity, KindDeregistration, KindPermissions
	RecordID       string // unique within (provider, kind) across users: an adapter whose ids are per user prefixes them
	ProviderUserID string
	Version        int64           // the provider's ordering token for the record; 0 when it has none
	Payload        json.RawMessage // this item only, at most MaxItemBytes
	// Unversioned says the provider sent no ordering token; Version is then 0 or the adapter's own rank of the
	// record's state (Garmin sleep, D468 step 3).
	Unversioned bool
}

// Records is what one stored item means for RYFT.
type Records struct {
	Sleep         []model.SleepSegment // stages mapped onto the six HealthKit ones: the provider's "light" is core
	Samples       []model.Sample
	Workouts      []model.Workout
	UnknownFields int
	UnknownNames  []string // up to 20 field names, never values
	NightState    string   // model.RecordProvisional, model.RecordFinal, or "" (no night)
	Permissions   []string // KindPermissions: what the user holds now
	// Offset and Day are the provider's local offset of the night (seconds east of UTC) and its wake day
	// (YYYY-MM-DD), for D468's later steps. Every instant above stays UTC; the store does not use them yet.
	Offset int32
	Day    string
	// Dropped counts the points and intervals the mapping left out (D468). A count only, never values.
	Dropped int
	// Series are the optional overnight sample types the mapping read because their switch is on, whether the
	// record carried them or not (D471, D472). Each is bounded by MaxSeriesRows, not MaxRows, and the store replaces
	// or deletes stored points of these types only: a type whose switch is off is never touched.
	Series []string
	// Shapes describe the non-empty optional series a switch left unread, for the consumer's log (D472).
	Shapes []SeriesShape
}

// OwnRoutes marks providers whose deliveries bypass the generic signed hook.
type OwnRoutes interface{ OwnRoutes() bool }

// PushSide is the half of a provider that receives: ingest's. It holds no token and cannot reach one.
type PushSide interface {
	// Covers checks a data kind against the current permissions. Notices always pass.
	Covers(kind string, permissions []string) bool
	// MaxPushBytes is the most of a body the hook reads, at most MaxPushBytes.
	MaxPushBytes() int64
	// VerifyPush is the provider's own origin check over the raw headers and body. The body has not been parsed.
	// nil, ErrUnverified (401), or another error (503: it cannot be checked now).
	VerifyPush(h http.Header, body []byte, now time.Time) error
	// SplitPush cuts a verified body into items. It reads no health value. ErrBadPush answers 400.
	SplitPush(body []byte) ([]PushItem, error)
	// ParseRecord maps one stored item to RYFT's records. Pure: no network, no token, no clock. ErrBadRecord fails
	// the inbox row.
	ParseRecord(kind string, payload json.RawMessage) (Records, error)
	// Required are the permissions a usable grant must hold: a permissions notice that lacks one makes the
	// connection needs_reauth.
	Required() []string
}

// Provider is one direct source.
type Provider interface {
	Name() string // [a-z][a-z0-9]{1,31}: "garmin", "fake"
	DisplayName() string
	Provides() []string // model.Kind*, sorted
	History() string    // "none"
	OAuth
	PushSide
}
