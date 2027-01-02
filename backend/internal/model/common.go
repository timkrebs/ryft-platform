package model

// Error codes (the error body's code), closed in v1.
const (
	CodeInviteRequired  = "invite_required"
	CodeConsentRequired = "consent_required"
	// CodeConsentChanged: 409 on POST /v1/me/consent when a grant or a withdrawal of the account committed after the
	// request read it (D319): nothing was recorded. The app reads GET /v1/me again; the user agrees again if needed.
	CodeConsentChanged = "consent_changed"
	// CodePreconditionFailed: 412 on a conditional goal-profile replacement or opt-out (D381).
	CodePreconditionFailed = "precondition_failed"
	// CodeFlagChanged: 412 on PUT or DELETE /v1/admin/flags/{key} whose If-Match or If-None-Match failed (D483):
	// the row changed since it was read (or exists, for a create-only PUT); nothing was written. Admin only.
	CodeFlagChanged = "flag_changed"
	// CodeImportInProgress: POST /v1/train/import while another import of the account
	// runs (429, Retry-After: 10; D129).
	CodeImportInProgress = "import_in_progress"
	// CodeImportNotEnabled: POST /v1/train/import for an account the flag train.import is off
	// for (403, S4). The app hides the import then; the server enforces it as well.
	CodeImportNotEnabled = "import_not_enabled"

	// App Attest (D245, D247; docs/API.md → Conventions → App Attest).

	// CodeAppAttestRequired: 403 under APP_ATTEST=on on every route the check covers, for a
	// request without a valid app token. The app gets a new token and sends the request again
	// once; a refused write stays queued.
	CodeAppAttestRequired = "app_attest_required"
	// CodeAppAttestChallengeInvalid: 422 on POST /v1/app-attest/keys and /token: the challenge
	// is unknown, used up, expired or another account's.
	CodeAppAttestChallengeInvalid = "app_attest_challenge_invalid"
	// CodeAppAttestInvalid: 422 on POST /v1/app-attest/keys (the attestation fails a check, a
	// development attestation included) and /token (the assertion fails a check).
	CodeAppAttestInvalid = "app_attest_invalid"
	// CodeAppAttestKeyUnknown: 404 on POST /v1/app-attest/token: key_id is not one of the
	// account's keys.
	CodeAppAttestKeyUnknown = "app_attest_key_unknown"
)

// Direct connections (D257; docs/API.md → Connections).
const (
	// CodeUnknownProvider: 404 on the Connections routes: the provider is not served here, or its flag is off for the
	// account (it does not say which).
	CodeUnknownProvider = "unknown_provider"
	// CodeConnectionLimit: 409 on start (and confirm): the provider's user cap is full.
	CodeConnectionLimit = "connection_limit"
	// CodeConnectTicketInvalid: 409 on confirm: the ticket is unknown, another account's or for another provider.
	CodeConnectTicketInvalid = "connect_ticket_invalid"
	// CodeConnectExpired: 410 on confirm: more than 10 minutes after the callback.
	CodeConnectExpired = "connect_expired"
	// CodeMergeHasConnections: 409 on the admin merge: the source account still holds a connection.
	CodeMergeHasConnections = "merge_has_connections"
	// CodeConsentActive: 409 on the admin erasure of an account's health data (DELETE /v1/admin/users/{id}/health-data):
	// the account still holds a current health-data consent. The user withdraws it in the app first.
	CodeConsentActive = "consent_active"
)

// Meal recognition error codes (D370).
const (
	CodeAIConsentRequired  = "ai_consent_required"
	CodeRecognitionQuota   = "recognition_quota"
	CodeImageUnsupported   = "image_unsupported"
	CodeRecognitionNotOpen = "recognition_not_open"
)

// RYFT Plus error codes (D362 and D365).
const (
	CodePlusRequired     = "plus_required"
	CodePlusOtherAccount = "plus_other_account"
	CodePlusUnlinked     = "plus_unlinked"
	// CodePlusPurchaseNotFound: 409 on POST /v1/me/plus/transactions: Apple knows no such subscription (D365).
	CodePlusPurchaseNotFound = "plus_purchase_not_found"
)

// Launch controls (D469; docs/API.md → Conventions → Launch controls).
const (
	// CodeAccountBlocked: 403 on every user route of api and ingest outside the narrow path, for an account the
	// operator blocked. Nothing is deleted; the app keeps its local data and its outbox.
	CodeAccountBlocked = "account_blocked"
	// CodeUpdateRequired: 403 while X-RYFT-App-Build is below APP_MIN_BUILD_HARD, on every user route except
	// GET /v1/config and the narrow path. A missing or malformed header is never refused.
	CodeUpdateRequired = "update_required"
	// CodeMaintenance: 503 with Retry-After, scope and state while the route's scope is paused, or while the
	// pause state could not be read (state "unknown", Retry-After 30).
	CodeMaintenance = "maintenance"
)

// Meal recognition messages are the literal bodies documented in the API.
const (
	MessageAIConsentRequired  = "AI consent for meal photos is required"
	MessageRecognitionQuota   = "meal photo recognition quota reached"
	MessageImageUnsupported   = "image must be a supported JPEG"
	MessageRecognitionNotOpen = "recognition draft is not open"
)
