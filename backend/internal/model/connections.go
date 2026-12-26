package model

import (
	"time"

	"github.com/google/uuid"
)

// Direct connections (D257; docs/API.md → Connections): a link from an account to a provider's own service,
// which delivers the user's data to RYFT instead of Apple Health.

// Connection statuses (Connection.status). Closed: the app decodes them as an enum. A flow that was started
// but not confirmed is no connection and has none.
const (
	ConnectionConnected   = "connected"
	ConnectionNeedsReauth = "needs_reauth"
	ConnectionRevoked     = "revoked"
)

// Why a connection has its status (connections.status_reason; never on the wire).
const (
	ReasonRefreshFailed   = "refresh_failed"
	ReasonPermissions     = "permissions"
	ReasonProviderRevoked = "provider_revoked"
	ReasonRelinked        = "relinked"
)

// ConnectionHistoryNone is Connection.history: a connection delivers from the moment it is connected, nothing
// from before. The set is open for later tiers: an app reads an unknown value as none.
const ConnectionHistoryNone = "none"

// MaxProviderPermissions bounds Connection.permissions.
const MaxProviderPermissions = 32

// Connection is one account's link to one provider (GET /v1/me/connections and the answer of confirm).
type Connection struct {
	Provider    string     `json:"provider"`
	Status      string     `json:"status"`
	ConnectedAt time.Time  `json:"connected_at"`
	LastDataAt  *time.Time `json:"last_data_at"`
	Provides    []string   `json:"provides"` // the UserSource.kinds vocabulary, sorted
	History     string     `json:"history"`
	// ProviderUserID is the provider's id of the user's account there (1 to 128 characters), kept to tell provider
	// accounts apart and part of the account's data (Art. 15). Null on a revoked connection.
	ProviderUserID *string `json:"provider_user_id"`
	// Permissions are what the user granted at the provider, in its own words (open set, at most 32). Empty on a
	// revoked connection.
	Permissions []string `json:"permissions"`
	// Deliveries is what became of the latest deliveries per kind (D468 step 3b). Set on every entry of
	// GET /v1/me/connections; nil, and so absent, on the answer of confirm.
	Deliveries *ConnectionDeliveries `json:"deliveries,omitempty"`
}

// ConnectionDeliveries.state. Closed: unknown is a read that failed now, never "none".
const (
	DeliveriesKnown   = "known"
	DeliveriesUnknown = "unknown"
)

// DeliveryKindState.state: the latest kept delivery of a kind. Open for the app (an unknown value reads as pending).
const (
	DeliveryPending    = "pending"    // received, not yet tried
	DeliveryProcessing = "processing" // received, tried at least once, still pending
	DeliveryHeld       = "held"       // received and kept, not used for scores yet
	DeliveryFailed     = "failed"     // could not be used
	DeliveryApplied    = "applied"    // used for scores
)

// ConnectionDeliveries is Connection.deliveries (D468 step 3b): no ids, values, counts or error text.
type ConnectionDeliveries struct {
	State string              `json:"state"`
	Kinds []DeliveryKindState `json:"kinds"` // sorted by kind; [] with unknown
	// LastAppliedAt is when RYFT last used a delivery of this connection for scores, within 30 days; null with
	// unknown, or when none.
	LastAppliedAt *time.Time `json:"last_applied_at"`
}

// DeliveryKindState is one entry of ConnectionDeliveries.kinds.
type DeliveryKindState struct {
	Kind  string    `json:"kind"`  // the UserSource.kinds vocabulary
	State string    `json:"state"` // a Delivery* constant
	At    time.Time `json:"at"`    // when RYFT received the delivery (UTC, seconds)
}

// NoDeliveries is a known, empty state: nothing kept in the window (and every revoked connection).
func NoDeliveries() *ConnectionDeliveries {
	return &ConnectionDeliveries{State: DeliveriesKnown, Kinds: []DeliveryKindState{}}
}

// UnknownDeliveries is the state of a read that failed now: it says nothing.
func UnknownDeliveries() *ConnectionDeliveries {
	return &ConnectionDeliveries{State: DeliveriesUnknown, Kinds: []DeliveryKindState{}}
}

// AvailableConnection is a provider this account may connect now.
type AvailableConnection struct {
	Provider string   `json:"provider"`
	Provides []string `json:"provides"`
	History  string   `json:"history"`
	// Accepting is false while the provider's user cap is full; a reconnect is always accepted.
	Accepting bool `json:"accepting"`
}

// ConnectionProvider identifies a known provider and its availability for this account.
type ConnectionProvider struct {
	Provider     string `json:"provider"`
	Availability string `json:"availability"`
}

// ConnectionsResponse is GET /v1/me/connections.
type ConnectionsResponse struct {
	Connections []Connection          `json:"connections"`
	Available   []AvailableConnection `json:"available"`
	Providers   []ConnectionProvider  `json:"providers"`
}

// ConnectStart is the 200 of POST /v1/me/connections/{provider}/start.
type ConnectStart struct {
	AuthorizeURL string    `json:"authorize_url"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// ConnectConfirmPost is the body of POST /v1/me/connections/{provider}/confirm.
type ConnectConfirmPost struct {
	Ticket string `json:"ticket"`
}

// ConnectionDeleted is the 200 of DELETE /v1/me/connections/{provider}.
type ConnectionDeleted struct {
	Status string `json:"status"` // always "disconnected"
	// Deregistered: true the provider ended the grant (or no longer knew it); false it could not be reached and
	// the platform retries; null there was nothing to end.
	Deregistered *bool `json:"deregistered"`
	DataDeleted  bool  `json:"data_deleted"` // always true
}

// The connection export (D466; docs/API.md → GET /v1/me/connections/{provider}/export): every row the account's
// connection to a provider delivered, paged as one stream across the three lists.
const (
	ConnectionExportDefaultLimit = 1000
	ConnectionExportMaxLimit     = 5000
)

// ConnectionExportPage is one page of GET /v1/me/connections/{provider}/export.
type ConnectionExportPage struct {
	Provider string `json:"provider"`
	// Connection is the account's entry for the provider as in GET /v1/me/connections; null when there is none.
	Connection    *Connection                    `json:"connection"`
	SleepSegments []ConnectionExportSleepSegment `json:"sleep_segments"`
	Samples       []ConnectionExportSample       `json:"samples"`
	Workouts      []ConnectionExportWorkout      `json:"workouts"` // always [] today: no provider delivers workouts
	NextAfter     *string                        `json:"next_after"`
}

// ConnectionExportSleepSegment is a stored direct sleep segment, its stage in the sync vocabulary (closed).
type ConnectionExportSleepSegment struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Stage       string    `json:"stage"`
	RecordState *string   `json:"record_state"` // provisional or final; null when the provider gave none
	RecordKind  *string   `json:"record_kind"`
	RecordID    *string   `json:"record_id"` // the provider's record id: exported as it is, never logged
}

// ConnectionExportSample is a stored direct sample; type is open here.
type ConnectionExportSample struct {
	Type       string    `json:"type"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Value      float64   `json:"value"`
	Unit       string    `json:"unit"`
	RecordKind *string   `json:"record_kind"`
	RecordID   *string   `json:"record_id"`
}

// ConnectionExportWorkout is a direct workout. None is stored today; the shape is fixed so the app's export needs no
// change later. The optional values are null, never omitted.
type ConnectionExportWorkout struct {
	Activity   string    `json:"activity"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	AvgHR      *float64  `json:"avg_hr"`
	MaxHR      *float64  `json:"max_hr"`
	EnergyKcal *float64  `json:"energy_kcal"`
	DistanceM  *float64  `json:"distance_m"`
	RecordKind *string   `json:"record_kind"`
	RecordID   *string   `json:"record_id"`
}

// The callback's redirect: ryft://connect/{provider}?status=<s>[&ticket=<t>]. Closed.
const (
	CallbackOK      = "ok"
	CallbackDenied  = "denied"
	CallbackExpired = "expired"
	CallbackError   = "error"
)

// InboxReceivedEvent is published (routing key inbox.received) by ingest's hook for every new or changed
// provider record it stored, and consumed by ingest (D257). It holds ids only: no health value.
type InboxReceivedEvent struct {
	InboxID   int64     `json:"inbox_id"`
	UserID    uuid.UUID `json:"user_id"`
	Provider  string    `json:"provider"`
	Kind      string    `json:"kind"`
	Revision  int       `json:"revision"`
	RequestID string    `json:"request_id,omitempty"`
}
