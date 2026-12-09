package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Store is what the service reads and writes (*store.Store as ryft_notify).
type Store interface {
	Flags(ctx context.Context) ([]model.FeatureFlag, error)
	Recipient(ctx context.Context, id uuid.UUID) (store.Recipient, error)
	MorningScore(ctx context.Context, userID uuid.UUID, day string) (store.Morning, error)
	SessionNotice(ctx context.Context, userID, sessionID uuid.UUID) (store.SessionNotice, error)
	StaleCandidates(ctx context.Context, now time.Time) ([]store.Recipient, error)
	ClaimNotification(ctx context.Context, userID uuid.UUID, day, category string) (bool, error)
	ReleaseNotification(ctx context.Context, userID uuid.UUID, day, category string) error
	NotificationSent(ctx context.Context, userID uuid.UUID, day, category string, devices int) error
	DropPushToken(ctx context.Context, userID uuid.UUID, token model.PushToken, invalidSince time.Time) (bool, error)
	PushBindingSlot(ctx context.Context) (release func(), err error)
	HoldPushBinding(ctx context.Context, userID uuid.UUID, token model.PushToken) (release func(), err error)
	PushDelivered(ctx context.Context, token string) error
}

type sender interface {
	Send(ctx context.Context, n apns.Notification) (apns.Result, error)
}

// Service turns scoring's events and the stale check into pushes.
type Service struct {
	St         Store
	apns       sender // nil: no APNs key configured; nothing is sent or claimed
	Log        *slog.Logger
	Now        func() time.Time
	Coach      *coach.Coach
	CoachStore CoachStore

	refreshMu   sync.Mutex
	lastRefresh map[refreshKey]time.Time
}

type refreshKey struct {
	user     uuid.UUID
	provider bool
}

// ConfigureAPNs installs the transport behind the service's delivery checks at startup.
func (s *Service) ConfigureAPNs(cfg config.APNs) error {
	client, err := apns.New(apns.Config{KeyID: cfg.KeyID, TeamID: cfg.TeamID, PrivateKey: cfg.PrivateKey, Topic: cfg.Topic}, nil)
	if err != nil {
		return err
	}
	s.apns = client
	s.Log.Info("apns configured", "topic", cfg.Topic, "key_id", cfg.KeyID)
	return nil
}

const (
	// Refresh is the silent push after a morning score: one per day, not a
	// user-facing category, so neither preferences nor quiet hours apply.
	Refresh = "REFRESH"
	// StaleAfter without a heart-rate or step sample, a user gets SYNC_STALE,
	// in the daytime only (StaleFromHour to StaleToHour local).
	StaleAfter = 20 * time.Hour
	// StaleFromHour is the first local hour (inclusive) a SYNC_STALE reminder
	// may go out; before it the check waits.
	StaleFromHour = 9
	// StaleToHour is the local hour (exclusive) after which no SYNC_STALE
	// reminder goes out, so nobody is woken by a reminder to sync.
	StaleToHour = 21
	// SessionFresh is how recently a session must have ended to be announced;
	// one that ended longer ago (an offline queue replayed days later) is
	// scored, not announced.
	SessionFresh = 12 * time.Hour
	// PushBindingRetryAfter is the wait-box delay for a delivery that could not get a binding slot.
	PushBindingRetryAfter = time.Minute
)

const dayLayout = "2006-01-02"

func count(category, result string) {
	metrics.PushNotifications.WithLabelValues(categoryLabel(category), result).Inc()
}

func categoryLabel(category string) string {
	if category == model.NotifyCoachGuardrail {
		return "coach"
	}
	return category
}

// Handle is one event from ConsumeNotify.
func (s *Service) Handle(ctx context.Context, m events.NotifyMessage) error {
	switch {
	case m.Scored != nil:
		return s.scored(ctx, *m.Scored)
	case m.Refresh != nil:
		return s.refresh(ctx, *m.Refresh)
	}
	return s.session(ctx, *m.SessionScored)
}

func (s *Service) recipient(ctx context.Context, id uuid.UUID, category string) (store.Recipient, bool, error) {
	r, err := s.St.Recipient(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		count(category, "stale")
		return r, false, events.Permanent(err) // the account was deleted
	}
	if err != nil {
		return r, false, err
	}
	if len(r.Tokens) == 0 {
		count(category, "no_token")
		return r, false, nil
	}
	return r, true, nil
}

// morning: the silent refresh, then MORNING_SCORE with the score as it is at
// send time; during quiet hours the message comes back when they end.
func (s *Service) morning(ctx context.Context, ev model.ScoredEvent, brief bool) error {
	r, ok, err := s.recipient(ctx, ev.UserID, model.NotifyMorningScore)
	if !ok {
		return err
	}
	now := s.Now().In(r.Loc)
	if now.Format(dayLayout) != ev.Day {
		count(model.NotifyMorningScore, "stale")
		return nil
	}
	if err := s.deliver(ctx, &r, Refresh, ev.Day, apns.PushBackground, func(string) ([]byte, string, time.Time) {
		return SilentPayload(ev.Day), "refresh-" + ev.Day, now.Add(6 * time.Hour)
	}); err != nil {
		return err
	}
	s.refreshed(ev.UserID, now, false) // the morning refresh counts toward the user window
	if !Allowed(r.Prefs, model.NotifyMorningScore) {
		count(model.NotifyMorningScore, "muted")
		return nil
	}
	if until, quiet := QuietUntil(r.Prefs, now); quiet {
		if until.Format(dayLayout) != ev.Day {
			count(model.NotifyMorningScore, "quiet") // quiet until tomorrow: today's score is old news by then
			return nil
		}
		count(model.NotifyMorningScore, "deferred")
		return events.Defer(until.Sub(now))
	}
	score, err := s.St.MorningScore(ctx, ev.UserID, ev.Day)
	if errors.Is(err, store.ErrNotFound) || (err == nil && score.Recovery == nil) {
		count(model.NotifyMorningScore, "stale")
		return nil
	}
	if err != nil {
		return err
	}
	return s.deliver(ctx, &r, model.NotifyMorningScore, ev.Day, apns.PushAlert, func(lang string) ([]byte, string, time.Time) {
		m := Morning(ev.Day, *score.Recovery, score.Readiness, score.State, r.Loc, lang, brief)
		return m.Payload(), m.Category + "-" + ev.Day, m.Expiration()
	})
}

// session: SESSION_SCORED, or PR when the user wants records but not session
// summaries. Quiet hours drop it (it would be stale by morning); an imported
// session never gets one.
func (s *Service) session(ctx context.Context, ev model.SessionScoredEvent) error {
	r, ok, err := s.recipient(ctx, ev.UserID, model.NotifySessionScored)
	if !ok {
		return err
	}
	n, err := s.St.SessionNotice(ctx, ev.UserID, ev.SessionID)
	now := s.Now()
	if errors.Is(err, store.ErrNotFound) || (err == nil && (n.Status != model.SessionCompleted || n.EndedAt == nil ||
		now.Sub(*n.EndedAt) > SessionFresh)) {
		count(model.NotifySessionScored, "stale")
		return nil
	}
	if err != nil {
		return err
	}
	if n.Origin == model.OriginImport {
		// Imported history is silent (D125): scoring sends no session.scored for an
		// import, and a re-complete of an imported session is not announced either.
		count(model.NotifySessionScored, "import")
		return nil
	}
	category := ""
	switch {
	case Allowed(r.Prefs, model.NotifySessionScored):
		category = model.NotifySessionScored
	case Allowed(r.Prefs, model.NotifyPR) && len(n.PRs) > 0:
		category = model.NotifyPR
	default:
		count(model.NotifySessionScored, "muted")
		return nil
	}
	if _, quiet := QuietUntil(r.Prefs, now.In(r.Loc)); quiet {
		count(category, "quiet")
		return nil
	}
	strain := 0.0
	if n.Strain != nil {
		strain = *n.Strain
	}
	return s.deliver(ctx, &r, category, ev.Day, apns.PushAlert, func(lang string) ([]byte, string, time.Time) {
		var m Message
		if category == model.NotifyPR {
			p := n.PRs[0]
			name := p.ExerciseEN
			if lang == "de" {
				name = p.ExerciseDE
			}
			m = Record(ev.Day, ev.SessionID.String(), name, p.Kind, p.Value, now, lang)
		} else {
			m = Session(ev.Day, ev.SessionID.String(), n.Title, strain, len(n.PRs), now, lang)
		}
		return m.Payload(), m.Category + "-" + ev.SessionID.String()[:8], m.Expiration()
	})
}

// CheckStale sends SYNC_STALE to users without new data for StaleAfter, once
// per local day, in the daytime and outside quiet hours. It does nothing
// without APNs. It stops between two users when ctx ends and returns its error.
func (s *Service) CheckStale(ctx context.Context) error {
	if s.apns == nil {
		return nil
	}
	now := s.Now()
	cands, err := s.St.StaleCandidates(ctx, now)
	if err != nil {
		return err
	}
	for _, r := range cands {
		if err := ctx.Err(); err != nil {
			return err // the shutdown: the rest waits for the next pass (a claim is per day)
		}
		if r.LastSample == nil || len(r.Tokens) == 0 || now.Sub(*r.LastSample) < StaleAfter {
			continue
		}
		local := now.In(r.Loc)
		if local.Hour() < StaleFromHour || local.Hour() >= StaleToHour || !Allowed(r.Prefs, model.NotifySyncStale) {
			continue
		}
		if _, quiet := QuietUntil(r.Prefs, local); quiet {
			continue
		}
		day, hours := local.Format(dayLayout), int(now.Sub(*r.LastSample).Hours())
		// The stale loop's context has no user; the lines below get it from here,
		// as the event handlers' do from main, so no line carries user_id twice.
		f := logx.Fields{}
		if old := logx.FieldsFrom(ctx); old != nil {
			f = *old
		}
		f.UserID = r.ID.String()
		uctx := logx.WithFields(ctx, &f)
		if err := s.deliver(uctx, &r, model.NotifySyncStale, day, apns.PushAlert, func(string) ([]byte, string, time.Time) {
			m := Stale(day, hours, now)
			return m.Payload(), m.Category + "-" + day, m.Expiration()
		}); err != nil && !errors.Is(err, errPushFlagRead) && !errors.Is(err, errPushBindingDeferred) {
			s.Log.ErrorContext(uctx, "sync stale", "err", err)
		}
	}
	return nil
}

// deliver claims (user, day, category) and sends to every device, built per
// device language. Tokens APNs reports as gone are dropped. When no device was
// reached because APNs could not be reached, the claim is released and the
// error returned, so the event is retried.
func (s *Service) deliver(ctx context.Context, r *store.Recipient, category, day, pushType string,
	build func(lang string) (payload []byte, collapse string, expires time.Time)) error {
	if s.apns == nil {
		count(category, "unconfigured")
		return nil
	}
	claimed, err := s.St.ClaimNotification(ctx, r.ID, day, category)
	if err != nil {
		return err
	}
	if !claimed {
		count(category, "duplicate")
		return nil
	}
	return s.deliverClaimed(ctx, r, category, day, pushType, nil, build)
}

// deliverClaimed sends for a claim made by the caller and settles the claim from
// the outcome. Without a gate (D429) every device holds its binding row in
// sendAll's check until APNs answers. With one (D423, D424) the transport takes
// the gate's grant lock first and the binding row second, as account deletion
// does, and holds the permit across the request write. A withdrawn grant
// (store.ErrConsentRequired) erased the claim: it is left alone, so a claim made
// under a new grant survives. A time hold that stopped every device gives an
// undelivered claim back.
func (s *Service) deliverClaimed(ctx context.Context, r *store.Recipient, category, day, pushType string, gate *writeGate,
	build func(lang string) (payload []byte, collapse string, expires time.Time)) error {
	accepted, lastErr, held := s.sendAll(ctx, r, category, pushType, false, gate, build)
	if errors.Is(lastErr, store.ErrConsentRequired) {
		return nil
	}
	// Release on a send error, including a failed payload stamp, when nothing was delivered.
	// A final APNs refusal alone keeps the claim, including for guardrails (D361).
	if accepted == 0 && lastErr != nil {
		if err := s.St.ReleaseNotification(ctx, r.ID, day, category); err != nil {
			s.pushError(ctx, category, "release claim", err)
		}
		if errors.Is(lastErr, store.ErrPushBindingDeferred) {
			count(category, "binding_deferred")
			return errPushBindingDeferred
		}
		count(category, "failed")
		return lastErr
	}
	if held && lastErr == nil {
		// A gate stopped delivery without reaching any device: the claim goes back with
		// what it opened. The gate counted it; a failed release is not retried, as after the claim's check.
		if err := s.St.ReleaseNotification(ctx, r.ID, day, category); err != nil {
			s.pushError(ctx, category, "release claim", err)
		}
		return nil
	}
	if err := s.St.NotificationSent(ctx, r.ID, day, category, accepted); err != nil {
		s.pushError(ctx, category, "record send", err)
	}
	result := "sent"
	if accepted == 0 {
		result = "failed"
	}
	count(category, result)
	if category != model.NotifyCoachGuardrail { // a guardrail push is counted, never logged next to a user (D361)
		s.Log.InfoContext(ctx, "push", "category", category, "day", day, "devices", accepted, "of", len(r.Tokens))
	}
	return nil
}

// sendAll checks the live push flag for each request and resend (D416), builds
// the push per device language, and drops tokens APNs reports as gone. It
// reports how many devices took the push and the last error, including stamping
// failures. Each submission holds a shared lock on the loaded binding until APNs
// answers or the transport fails (D429). The hold is released before the next
// check on a resend and before recording delivery or pruning a token. Changed
// bindings are skipped. Busy and unreadable bindings are skipped and may be retried.
// One pool slot covers all holds in the delivery, including resends. Without a slot
// the delivery defers before it touches any device. A guarded delivery also holds its grant
// connection (the lock's permit) outside the slot (D424). retryServerErrors makes a 429
// or 5xx from APNs the returned error, so the caller can retry.
//
// Lock order (D424): the guardrail's grant lock (the per-user lockApply) comes before the push_tokens
// row, as in account deletion and merge. Without a gate, check takes the row hold (D429). With one,
// check only reads the flag, and the BeforeWrite handed to the transport, on the send and on every
// resend, first calls gate.lock (it takes the grant lock and checks the grant, quiet hours and local day),
// then takes the row hold and asks gate.late, the clock once more, because the hold can take time; if
// either fails the gate's permit goes back. The transport releases the permit after the request write,
// the row hold is released after APNs answered, and on a resend before check runs again, so the hold
// is never kept while the grant lock is waited for.
//
// A changed grant (store.ErrConsentRequired) stops delivery without recording or releasing a claim.
// A hold for time keeps the token and counts as no failure. Once the time gate holds a send it is
// not asked again. held reports that it stopped a device and no device accepted the push, so the
// caller gives its claim back: a device APNs only answered (410 for a stale token, a final refusal)
// is no delivery, and nobody was alerted (D423).
func (s *Service) sendAll(ctx context.Context, r *store.Recipient, category, pushType string, retryServerErrors bool,
	gate *writeGate,
	build func(lang string) (payload []byte, collapse string, expires time.Time)) (accepted int, lastErr error, held bool) {
	if len(r.Tokens) == 0 {
		return 0, nil, false
	}
	releaseSlot, err := s.St.PushBindingSlot(ctx)
	if err != nil {
		return 0, err, false
	}
	defer releaseSlot()

	gated := 0
	stopped := false
	var pushErr error
	kept := r.Tokens[:0:0]
	for _, t := range r.Tokens {
		var release func()
		releaseBinding := func() {
			if release != nil {
				release()
				release = nil
			}
		}
		// holdBinding takes the shared lock on this token's exact row and keeps it in release.
		holdBinding := func(ctx context.Context) error {
			hold, err := s.St.HoldPushBinding(ctx, r.ID, t)
			if errors.Is(err, store.ErrPushBindingChanged) {
				return errBindingChanged
			}
			if err != nil {
				return bindingReadError{err}
			}
			release = hold
			return nil
		}
		check := func(ctx context.Context) error {
			releaseBinding() // On a resend, give back the connection before reading the flag.
			if stopped {
				return errGated
			}
			if pushErr == nil {
				pushErr = s.checkPushFlag(ctx, category)
			}
			if pushErr != nil {
				return pushErr
			}
			if gate != nil {
				return nil // the row is held after the gate's lock, in beforeWrite (D424)
			}
			return holdBinding(ctx)
		}
		var beforeWrite func(context.Context) (func(), error)
		if gate != nil {
			beforeWrite = func(ctx context.Context) (func(), error) {
				// A transport retry comes back here with the row still held: give it back
				// first, so the grant lock is never waited for while holding the row (D424).
				releaseBinding()
				permit, err := gate.lock(ctx)
				if err != nil {
					return nil, err
				}
				if err := holdBinding(ctx); err != nil {
					permit()
					return nil, err
				}
				if gate.late != nil && !gate.late() { // the hold took time: the clock is read once more
					releaseBinding()
					permit()
					return nil, errGated
				}
				return permit, nil
			}
		}
		var res apns.Result
		err := check(ctx)
		if err == nil {
			payload, collapse, expires := build(Language(t.Locale))
			payload, err = WithAccount(payload, r.ID)
			if err != nil {
				releaseBinding()
			} else {
				res, err = s.apns.Send(ctx, apns.Notification{Token: t.Token, Env: t.Env, PushType: pushType,
					Payload: payload, CollapseID: collapse, Expiration: expires, BeforeResend: check, BeforeWrite: beforeWrite})
				releaseBinding()
				if res.Status != 0 {
					metrics.APNsResponses.WithLabelValues(pushType, strconv.Itoa(res.Status)).Inc()
				} else if !noRequestSent(err) { // a gate or binding refusal sent nothing: no response to count
					metrics.APNsResponses.WithLabelValues(pushType, "error").Inc()
				}
				if errors.Is(err, errGated) {
					stopped = true // the transport's gate held this send: it is not asked again
				}
			}
		}
		if err != nil {
			if errors.Is(err, store.ErrConsentRequired) {
				return accepted, err, false
			}
			if errors.Is(err, errGated) || errors.Is(err, errPushDisabled) {
				gated++
				kept = append(kept, t)
				continue
			}
			if s.bindingSkipped(ctx, category, t, err) {
				continue
			}
			lastErr = err
			kept = append(kept, t)
			continue
		}
		if !res.Gone() {
			kept = append(kept, t)
		}
		switch {
		case res.OK():
			accepted++
			if err := s.St.PushDelivered(ctx, t.Token); err != nil {
				s.pushError(ctx, category, "record push delivered", err)
			}
		case res.Gone():
			if deleted, err := s.St.DropPushToken(ctx, r.ID, t, res.InvalidSince); err != nil {
				s.pushError(ctx, category, "drop push token", err)
			} else if deleted {
				metrics.PushTokensPruned.Inc()
			}
		default:
			if category == model.NotifyCoachGuardrail {
				// No user, request or device on the line: it says only that APNs refused a coach push (D361).
				s.Log.WarnContext(logx.WithoutFields(ctx), "apns refused", "category", "coach", "status", res.Status)
				// A refusal is final, as for the other categories; only APNs being busy or down is retried.
				if (res.Status == http.StatusTooManyRequests || res.Status >= http.StatusInternalServerError) && lastErr == nil {
					lastErr = errors.New("APNs could not take the coach push")
				}
			} else {
				s.Log.WarnContext(ctx, "apns refused", "category", category, "status", res.Status, "reason", res.Reason, "device_id", t.DeviceID)
				if retryServerErrors && (res.Status == http.StatusTooManyRequests || res.Status >= http.StatusInternalServerError) && lastErr == nil {
					lastErr = errRefreshAPNsUnavailable
				}
			}
		}
	}
	r.Tokens = kept // a later send of the same event skips the dropped ones
	return accepted, lastErr, gated > 0 && accepted == 0
}

var (
	errPushDisabled           = errors.New("push disabled")
	errPushFlagRead           = errors.New("push flag unavailable")
	errPushBindingDeferred    = events.Defer(PushBindingRetryAfter)
	errRefreshAPNsUnavailable = errors.New("APNs could not take the refresh push")
)

// checkPushFlag is the server's push kill switch (D416): only a stored push.enabled row with enabled false
// stops delivery, for every account. Its rollout and allow-list gate the app's push prompt, not the server's
// sends, so an operator's tester-only row never silences the accounts that already registered a device.
func (s *Service) checkPushFlag(ctx context.Context, category string) error {
	all, err := s.St.Flags(ctx)
	if err != nil {
		count(category, "flag_error")
		s.Log.WarnContext(logx.WithoutFields(ctx), "push flag unavailable", "category", categoryLabel(category))
		return errPushFlagRead
	}
	for _, flag := range all {
		if flag.Key == model.FlagPushEnabled && !flag.Enabled {
			count(category, "disabled")
			return errPushDisabled
		}
	}
	return nil
}

// errBindingChanged: the install's token is now another account's (D327).
var errBindingChanged = errors.New("push binding changed")

// errGated: sendAll's gate said the send may no longer go.
var errGated = errors.New("send gated")

// writeGate guards a guardrail send in the transport (D423, D424). lock takes the user's grant lock, checks
// the admitting grant, the quiet hours and the local day, and returns the permit the transport releases
// after the request write. late, when set, says whether the send may still go once the binding row is
// held; that read comes after the lock and can take time.
type writeGate struct {
	lock func(context.Context) (release func(), err error)
	late func() bool
}

// bindingSkipped logs err from a binding check and reports whether it says the
// binding changed, so the device is skipped rather than retried. Any other
// binding error is retryable. A busy binding gets its own count.
func (s *Service) bindingSkipped(ctx context.Context, category string, t model.PushToken, err error) bool {
	if errors.Is(err, errBindingChanged) {
		if category != model.NotifyCoachGuardrail { // the guardrail leaves no line next to a user (D361)
			s.Log.InfoContext(ctx, "push binding changed", "category", category, "device_id", t.DeviceID)
		}
		return true
	}
	var read bindingReadError
	if errors.As(err, &read) {
		if errors.Is(read.err, store.ErrPushBindingBusy) {
			count(category, "binding_busy")
		}
		s.pushError(ctx, category, "check push binding", read.err)
	}
	return false
}

// noRequestSent says err is a refusal from the guarded write (the gate, the grant or the binding hold),
// raised before any request went out: a real transport error is not.
func noRequestSent(err error) bool {
	var read bindingReadError
	return errors.Is(err, errGated) || errors.Is(err, errBindingChanged) || errors.As(err, &read) ||
		errors.Is(err, store.ErrConsentRequired)
}

// bindingReadError is a binding the store could not read.
type bindingReadError struct{ err error }

func (e bindingReadError) Error() string { return "check push binding: " + e.err.Error() }
func (e bindingReadError) Unwrap() error { return e.err }

// RefreshEvery is the length of both silent refresh windows per account.
// iOS budgets background pushes, and the app polls GET /v1/me/sync meanwhile (D92).
const RefreshEvery = 5 * time.Minute

// refreshed reports whether the user window or, for provider refreshes, either
// window is active. Otherwise it records now in the refresh's own window.
// Notify runs one replica, so the windows live in memory.
func (s *Service) refreshed(user uuid.UUID, now time.Time, provider bool) bool {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.lastRefresh == nil {
		s.lastRefresh = make(map[refreshKey]time.Time)
	}
	userKey := refreshKey{user: user}
	if last, ok := s.lastRefresh[userKey]; ok && now.Sub(last) < RefreshEvery {
		return true
	}
	key := userKey
	if provider {
		key.provider = true
		if last, ok := s.lastRefresh[key]; ok && now.Sub(last) < RefreshEvery {
			return true
		}
	}
	if len(s.lastRefresh) > 50_000 {
		clear(s.lastRefresh)
	}
	s.lastRefresh[key] = now
	return false
}

// refresh sends a silent push after scoring finishes the ingested event's days.
// Connect and disconnect use the provider window and check both windows. Sync,
// import and other reasons check only the user window, shared with the morning
// refresh. APNs collapses these pushes per day.
func (s *Service) refresh(ctx context.Context, ev model.RefreshEvent) error {
	if s.apns == nil {
		count(Refresh, "unconfigured")
		return nil
	}
	r, ok, err := s.recipient(ctx, ev.UserID, Refresh)
	if !ok {
		return err
	}
	now := s.Now()
	provider := ev.Reason == model.ReasonConnect || ev.Reason == model.ReasonDisconnect
	if s.refreshed(ev.UserID, now, provider) {
		count(Refresh, "throttled")
		return nil
	}
	accepted, lastErr, held := s.sendAll(ctx, &r, Refresh, apns.PushBackground, true, nil, func(string) ([]byte, string, time.Time) {
		return SilentPayload(ev.Day), "refresh-" + ev.Day, now.Add(6 * time.Hour)
	})
	if held {
		return nil
	}
	if accepted > 0 {
		count(Refresh, "sent")
		return nil
	}
	if lastErr != nil {
		key := refreshKey{user: ev.UserID, provider: provider}
		s.refreshMu.Lock()
		if last, ok := s.lastRefresh[key]; ok && last.Equal(now) {
			delete(s.lastRefresh, key)
		}
		s.refreshMu.Unlock()
		if errors.Is(lastErr, store.ErrPushBindingDeferred) {
			count(Refresh, "binding_deferred")
			return errPushBindingDeferred
		}
		if !errors.Is(lastErr, errPushFlagRead) && !errors.Is(lastErr, errRefreshAPNsUnavailable) {
			s.Log.WarnContext(ctx, "refresh push", "err", lastErr)
		}
	}
	count(Refresh, "failed")
	return lastErr
}

func (s *Service) pushError(ctx context.Context, category, message string, err error) {
	if category == model.NotifyCoachGuardrail {
		s.Log.WarnContext(logx.WithoutFields(ctx), message, "category", "coach", coach.ErrorAttribute(err))
		return
	}
	s.Log.WarnContext(ctx, message, "err", err)
}
