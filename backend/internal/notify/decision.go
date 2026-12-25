package notify

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/store"
)

const (
	// OutcomeSent means APNs accepted a submission.
	OutcomeSent = "sent"
	// OutcomeSkipped means an eligibility check or gate stopped the push.
	OutcomeSkipped = "skipped"
	// OutcomeDeferred means the wait box or a later tick can pick up the push.
	OutcomeDeferred = "deferred"
	// OutcomeFailed means the attempt failed or APNs refused every submission.
	OutcomeFailed = "failed"
)

const (
	// ReasonAccepted means APNs accepted at least one device submission.
	ReasonAccepted = "accepted"
	// ReasonAPNsUnconfigured means notify has no APNs client.
	ReasonAPNsUnconfigured = "apns_unconfigured"
	// ReasonNoAccount means the recipient no longer exists.
	ReasonNoAccount = "no_account"
	// ReasonNoDevice means the recipient has no device to send to.
	ReasonNoDevice = "no_device"
	// ReasonNotToday means the event day differs from the recipient's local today.
	ReasonNotToday = "not_today"
	// ReasonMuted means the category is off in the recipient's preferences.
	ReasonMuted = "muted"
	// ReasonQuietHours means the recipient is in quiet hours.
	ReasonQuietHours = "quiet_hours"
	// ReasonOutsideHours means the tick is outside the category's local sending window.
	ReasonOutsideHours = "outside_hours"
	// ReasonNoScore means the day has no score row or emptied before the morning check could send.
	ReasonNoScore = "no_score"
	// ReasonNoRecovery means the score row has a null Recovery.
	ReasonNoRecovery = "no_recovery"
	// ReasonAlreadyClaimed means the daily category claim was already taken.
	ReasonAlreadyClaimed = "already_claimed"
	// ReasonPushDisabled means the stored push.enabled row is disabled.
	ReasonPushDisabled = "push_disabled"
	// ReasonFlagUnreadable means a flag read failed.
	ReasonFlagUnreadable = "flag_unreadable"
	// ReasonNoConsent means the current health grant did not authorize the send.
	ReasonNoConsent = "no_consent"
	// ReasonBindingChanged means the device binding no longer matches the loaded one.
	ReasonBindingChanged = "binding_changed"
	// ReasonBindingBusy means a device binding or the delivery's binding slot was busy.
	ReasonBindingBusy = "binding_busy"
	// ReasonAPNsRefused means APNs answered and none of the submissions was accepted.
	ReasonAPNsRefused = "apns_refused"
	// ReasonAPNsError means a send failed or a retryable APNs response stopped delivery.
	ReasonAPNsError = "apns_error"
	// ReasonError means another delivery step such as a store read or write failed.
	ReasonError = "error"
	// ReasonPaused means the push scope (or all) is paused for maintenance (D469): nothing claimed, nothing sent.
	ReasonPaused = "paused"
	// ReasonPauseUnknown means the pause state could not be read: treated as paused, and the event is retried.
	ReasonPauseUnknown = "pause_unknown"
	// ReasonBlocked means the account is blocked (D469): nothing claimed, nothing sent.
	ReasonBlocked = "blocked"
)

const (
	triggerScored       = "scored"
	triggerMorningCheck = "morning check"
	triggerStaleCheck   = "stale check"
)

type pushTraceKey struct{}

type pushTrace struct {
	reason     string // the caller's reason
	gateReason string // the highest priority gate in delivery
	outcome    string // an explicit outcome when the tick itself defers
	devices    []string
	accepted   bool
	answered   bool
	sendErr    bool
}

func withTrace(ctx context.Context) (context.Context, *pushTrace) {
	tr := &pushTrace{}
	return context.WithValue(ctx, pushTraceKey{}, tr), tr
}

func traceFrom(ctx context.Context) *pushTrace {
	tr, _ := ctx.Value(pushTraceKey{}).(*pushTrace)
	return tr
}

var pushGatePriority = map[string]int{
	ReasonPushDisabled:   5,
	ReasonFlagUnreadable: 4,
	ReasonNoConsent:      3,
	ReasonBindingBusy:    2,
	ReasonBindingChanged: 1,
}

func (tr *pushTrace) gate(reason string) {
	if tr != nil && (tr.gateReason == "" || pushGatePriority[reason] > pushGatePriority[tr.gateReason]) {
		tr.gateReason = reason
	}
}

func (tr *pushTrace) device(env string, res apns.Result, err error, attempted bool) {
	if tr == nil {
		return
	}
	env = decisionAPNsEnv(env)
	held := noRequestSent(err)
	if held {
		switch {
		case errors.Is(err, errPushDisabled):
			tr.gate(ReasonPushDisabled)
		case errors.Is(err, errPushFlagRead):
			tr.gate(ReasonFlagUnreadable)
		case errors.Is(err, store.ErrConsentRequired):
			tr.gate(ReasonNoConsent)
		case errors.Is(err, errBindingChanged):
			tr.gate(ReasonBindingChanged)
		case errors.Is(err, store.ErrPushBindingBusy):
			tr.gate(ReasonBindingBusy)
		}
	}
	// A resend guard can refuse after APNs has answered the initial request.
	if (err != nil && !held) || res.Status < 100 || res.Status > 599 {
		if attempted && !held {
			tr.sendErr = true
			tr.devices = append(tr.devices, env+":error")
		} else {
			tr.devices = append(tr.devices, env+":held")
		}
		return
	}
	tr.answered = true
	tr.accepted = tr.accepted || (err == nil && res.OK())
	entry := env + ":" + strconv.Itoa(res.Status)
	if res.Reason != "" {
		entry += ":" + decisionAPNsReason(res.Reason)
	}
	tr.devices = append(tr.devices, entry)
}

func (tr *pushTrace) result(err error) (outcome, reason string) {
	if tr.accepted {
		return OutcomeSent, ReasonAccepted
	}
	reason = tr.reason
	if reason == "" {
		reason = tr.gateReason
	}
	if reason == "" {
		switch {
		case errors.Is(err, errPushFlagRead):
			reason = ReasonFlagUnreadable
		case errors.Is(err, errAPNsUnavailable) || (err != nil && tr.sendErr):
			reason = ReasonAPNsError
		case err != nil:
			reason = ReasonError
		case tr.answered:
			reason = ReasonAPNsRefused
		case tr.sendErr:
			reason = ReasonAPNsError
		default:
			reason = ReasonNoDevice
		}
	}
	if tr.outcome != "" {
		return tr.outcome, reason
	}
	if _, deferred := events.Deferred(err); deferred {
		return OutcomeDeferred, reason
	}
	switch reason {
	case ReasonAccepted:
		return OutcomeSent, reason
	case ReasonFlagUnreadable, ReasonBindingBusy, ReasonAPNsRefused, ReasonAPNsError, ReasonError, ReasonPauseUnknown:
		return OutcomeFailed, reason
	default:
		return OutcomeSkipped, reason
	}
}

func (s *Service) decide(ctx context.Context, trigger, category, day string, tr *pushTrace, err error) {
	outcome, reason := tr.result(err)
	// DecodeNotify only requires a nonempty day. Keep malformed event text out of logs.
	if _, err := time.Parse(dayLayout, day); err != nil {
		day = "0001-01-01"
	}
	devices := tr.devices
	if devices == nil {
		devices = []string{}
	}
	s.Log.InfoContext(logx.WithoutFields(ctx), "push decision", "trigger", trigger, "category", categoryLabel(category),
		"outcome", outcome, "reason", reason, "day", day, "apns", devices)
}

func decisionAPNsEnv(env string) string {
	switch env {
	case apns.Sandbox, apns.Production:
		return env
	default:
		return "unknown"
	}
}

const unrecognisedAPNsReason = "unrecognised"

// decisionAPNsReasons is the allowlist of APNs response reasons plus the log fallback.
var decisionAPNsReasons = []string{
	"BadCollapseId",
	"BadDeviceToken",
	"BadExpirationDate",
	"BadMessageId",
	"BadPriority",
	"BadTopic",
	"DeviceTokenNotForTopic",
	"DuplicateHeaders",
	"IdleTimeout",
	"InvalidPushType",
	"MissingDeviceToken",
	"MissingTopic",
	"PayloadEmpty",
	"TopicDisallowed",
	"BadCertificate",
	"BadCertificateEnvironment",
	"ExpiredProviderToken",
	"Forbidden",
	"InvalidProviderToken",
	"MissingProviderToken",
	"UnrelatedKeyIdInToken",
	"BadEnvironmentKeyIdInToken",
	"BadPath",
	"MethodNotAllowed",
	"ExpiredToken",
	"Unregistered",
	"PayloadTooLarge",
	"TooManyProviderTokenUpdates",
	"TooManyRequests",
	"InternalServerError",
	"ServiceUnavailable",
	"Shutdown",
	unrecognisedAPNsReason,
}

func decisionAPNsReason(reason string) string {
	if slices.Contains(decisionAPNsReasons, reason) {
		return reason
	}
	return unrecognisedAPNsReason
}
