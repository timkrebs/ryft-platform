package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/flags"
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
	HoldHealthPushBinding(ctx context.Context, userID uuid.UUID, token model.PushToken, grant *model.Consent,
		claimedAt time.Time) (func(), *model.Consent, error)
	ClaimActivity(ctx context.Context, userID uuid.UUID, day string, workout uuid.UUID) (bool, error)
	NoNightCandidates(ctx context.Context, now time.Time) ([]store.NoNightCandidate, error)
	ScoredActivities(ctx context.Context, userID uuid.UUID, since time.Time) ([]store.ScoredActivity, error)
	ClaimNotificationAt(ctx context.Context, userID uuid.UUID, day, category string) (claimedAt time.Time, ok bool, err error)
	ReleaseNotification(ctx context.Context, userID uuid.UUID, day, category string) error
	NotificationUndelivered(ctx context.Context, userID uuid.UUID, day, category string) error
	RetryGiveback(ctx context.Context, userID uuid.UUID, day, category string, undelivered bool, claimedAt time.Time) error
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
	// Pauses reads the maintenance pauses (store.MaintenancePauses, D469): while push or all is paused nothing is
	// claimed or sent, and a push that falls due then is skipped, not sent late. nil pauses nothing (tests).
	Pauses controls.Pauses

	refreshMu   sync.Mutex
	lastRefresh map[refreshKey]time.Time

	givebackMu sync.Mutex
	givebacks  map[giveback]struct{} // morning claims whose give-back failed; the next tick tries again

	probe probeState // the APNs auth probe's hourly gate (authprobe.go)
}

// giveback is a claim that reached no device and goes back: deleted (ReleaseNotification), or for
// MORNING_SCORE kept as undelivered (NotificationUndelivered) so that whoever comes next takes it over.
type giveback struct {
	user        uuid.UUID
	day         string
	category    string
	undelivered bool
	claimedAt   time.Time // the claim's generation (store.ClaimNotificationAt); zero: unknown, so never retried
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
	// NoNightFromHour is the first local hour (inclusive) the morning check sends MORNING_SCORE for a
	// day without a night (D435): the 10:00 ceiling at which a day turns final (docs/API.md → Push), so a
	// night that is still syncing in the early morning gets its own alert first. StaleToHour ends it.
	NoNightFromHour = 10
	// PushBindingRetryAfter is the wait-box delay for a delivery that could not get a binding slot.
	PushBindingRetryAfter = time.Minute
)

const dayLayout = "2006-01-02"

func count(category, result string) {
	metrics.PushNotifications.WithLabelValues(categoryLabel(category), result).Inc()
}

// carriesHealthData is a push whose text or category discloses health data: a morning score (or the day
// without a night), a scored workout's strain, and a session's strain and records (SESSION_SCORED, PR).
// Each of its sends, and each resend, requires the health_processing consent in force at that moment
// (store.HoldHealthPushBinding, D435): a withdrawal after the event was read stops it, not only one before.
func carriesHealthData(category string) bool {
	return category == model.NotifyMorningScore || strings.HasPrefix(category, model.NotifyActivityScored) ||
		category == model.NotifySessionScored || category == model.NotifyPR
}

func categoryLabel(category string) string {
	if category == model.NotifyCoachGuardrail {
		return "coach"
	}
	if strings.HasPrefix(category, model.NotifyActivityScored) {
		return model.NotifyActivityScored // the claim names the workout; the label and the log line do not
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

// errPushPauseUnknown is a delivery stopped because the push pause state could not be read (D469): nothing was
// claimed or sent, and the event is returned to Pub/Sub, which delivers it again.
var errPushPauseUnknown = errors.New("the push pause state could not be read")

// errPushPaused is deliver's answer when the push scope is paused (D469): nothing claimed or sent. The caller
// settles the event with it (pausedOK), it never reaches Pub/Sub.
var errPushPaused = errors.New("push is paused")

// pausedOK is err, with a paused delivery as no error: the event is acked and the push skipped (D469).
func pausedOK(err error) error {
	if errors.Is(err, errPushPaused) {
		return nil
	}
	return err
}

// pushPaused reads the push pause (D469) before anything is claimed or sent: true while push or all is paused, and
// true with errPushPauseUnknown when the state cannot be read (closed, never open). Each is counted and traced.
func (s *Service) pushPaused(ctx context.Context, category string) (bool, error) {
	paused, err := controls.Paused(ctx, s.Pauses, model.ScopePush)
	switch {
	case !paused:
		return false, nil
	case err != nil:
		count(category, "pause_unknown")
		traceFrom(ctx).gate(ReasonPauseUnknown)
		s.Log.WarnContext(logx.WithoutFields(ctx), "maintenance state unknown", "scope", model.ScopePush, coach.ErrorAttribute(err))
		return true, errPushPauseUnknown
	}
	count(category, "paused")
	traceFrom(ctx).gate(ReasonPaused)
	return true, nil
}

// claimRefused settles a claim the store refused at the claim itself (D469): a block or a push pause that landed
// after the caller's reads. A blocked account is counted and settled (nil), a pause is errPushPaused (the caller
// stops, pausedOK). refused is false for any other err, which the caller handles as before.
func claimRefused(ctx context.Context, category string, err error) (refused bool, settled error) {
	switch {
	case errors.Is(err, store.ErrAccountBlocked):
		count(category, "blocked")
		traceFrom(ctx).gate(ReasonBlocked)
		return true, nil
	case errors.Is(err, store.ErrPushPaused):
		count(category, "paused")
		traceFrom(ctx).gate(ReasonPaused)
		return true, errPushPaused
	}
	return false, nil
}

// tickPaused is pushPaused for a tick's whole pass (the stale and the morning check): a paused pass does nothing,
// and one whose pause state cannot be read does nothing and fails the step.
func (s *Service) tickPaused(ctx context.Context, work string) (bool, error) {
	paused, err := controls.Paused(ctx, s.Pauses, model.ScopePush)
	if !paused {
		return false, nil
	}
	controls.Skipped("notify", work, controls.Cause(err))
	if err != nil {
		return true, errPushPauseUnknown
	}
	return true, nil
}

func (s *Service) recipient(ctx context.Context, id uuid.UUID, category string) (store.Recipient, bool, error) {
	r, err := s.St.Recipient(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		count(category, "stale")
		return r, false, events.Permanent(err) // the account was deleted
	}
	if errors.Is(err, store.ErrAccountBlocked) {
		// D469: nothing is claimed or sent to a blocked account; the event is settled (acked), not retried.
		count(category, "blocked")
		traceFrom(ctx).gate(ReasonBlocked)
		return r, false, nil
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
func (s *Service) morning(ctx context.Context, ev model.ScoredEvent, brief bool) (retErr error) {
	morningCtx, tr := withTrace(ctx)
	defer func() { s.decide(ctx, triggerScored, model.NotifyMorningScore, ev.Day, tr, retErr) }()
	// Before the refresh, the quiet-hours deferral and every claim: a morning due in a push pause is skipped, and
	// one the wait box brings back during a pause as well (D469).
	if paused, err := s.pushPaused(morningCtx, model.NotifyMorningScore); paused {
		return err
	}
	r, ok, err := s.recipient(morningCtx, ev.UserID, model.NotifyMorningScore)
	if !ok {
		switch {
		case errors.Is(err, store.ErrNotFound):
			tr.reason = ReasonNoAccount
		case err == nil && tr.gateReason == "":
			tr.reason = ReasonNoDevice
		}
		return err
	}
	now := s.Now().In(r.Loc)
	if now.Format(dayLayout) != ev.Day {
		count(model.NotifyMorningScore, "stale")
		tr.reason = ReasonNotToday
		return nil
	}
	refreshCtx, refresh := withTrace(ctx)
	err = s.deliver(refreshCtx, &r, Refresh, ev.Day, apns.PushBackground, func(string) ([]byte, string, time.Time) {
		return SilentPayload(ev.Day), "refresh-" + ev.Day, now.Add(6 * time.Hour)
	})
	s.decide(ctx, triggerScored, Refresh, ev.Day, refresh, err)
	if err != nil {
		_, tr.reason = refresh.result(err)
		return pausedOK(err) // paused since the check above: the morning alert is skipped too, not deferred
	}
	s.refreshed(ev.UserID, now, false) // the morning refresh counts toward the user window
	if !Allowed(r.Prefs, model.NotifyMorningScore) {
		count(model.NotifyMorningScore, "muted")
		tr.reason = ReasonMuted
		return nil
	}
	if until, quiet := QuietUntil(r.Prefs, now); quiet {
		tr.reason = ReasonQuietHours
		if until.Format(dayLayout) != ev.Day {
			count(model.NotifyMorningScore, "quiet") // quiet until tomorrow: today's score is old news by then
			return nil
		}
		count(model.NotifyMorningScore, "deferred")
		return events.Defer(until.Sub(now))
	}
	score, err := s.St.MorningScore(ctx, ev.UserID, ev.Day)
	if errors.Is(err, store.ErrNotFound) {
		count(model.NotifyMorningScore, "stale")
		tr.reason = ReasonNoScore
		return nil
	}
	if err != nil {
		return err
	}
	if score.Recovery == nil {
		count(model.NotifyMorningScore, "stale")
		tr.reason = ReasonNoRecovery
		return nil
	}
	return pausedOK(s.deliver(morningCtx, &r, model.NotifyMorningScore, ev.Day, apns.PushAlert, func(lang string) ([]byte, string, time.Time) {
		m := Morning(ev.Day, *score.Recovery, score.Readiness, score.State, r.Loc, lang, brief)
		return m.Payload(), m.Category + "-" + ev.Day, m.Expiration()
	}))
}

// session: SESSION_SCORED, or PR when the user wants records but not session
// summaries. Quiet hours drop it (it would be stale by morning); an imported
// session never gets one.
func (s *Service) session(ctx context.Context, ev model.SessionScoredEvent) error {
	if paused, err := s.pushPaused(ctx, model.NotifySessionScored); paused {
		return err // D469: skipped, not sent after the pause
	}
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
	return pausedOK(s.deliver(ctx, &r, category, ev.Day, apns.PushAlert, func(lang string) ([]byte, string, time.Time) {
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
	}))
}

// CheckStale sends SYNC_STALE to users without new data for StaleAfter, once
// per local day, in the daytime and outside quiet hours. It does nothing
// without APNs. It stops between two users when ctx ends and returns its error.
func (s *Service) CheckStale(ctx context.Context) error {
	if s.apns == nil {
		return nil
	}
	if paused, err := s.tickPaused(ctx, "stale_check"); paused {
		return err // D469: nothing claimed or sent; after the resume the check runs again inside its hours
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
		day := local.Format(dayLayout)
		if local.Hour() < StaleFromHour || local.Hour() >= StaleToHour {
			s.decide(ctx, triggerStaleCheck, model.NotifySyncStale, day, &pushTrace{reason: ReasonOutsideHours}, nil)
			continue
		}
		if !Allowed(r.Prefs, model.NotifySyncStale) {
			s.decide(ctx, triggerStaleCheck, model.NotifySyncStale, day, &pushTrace{reason: ReasonMuted}, nil)
			continue
		}
		if _, quiet := QuietUntil(r.Prefs, local); quiet {
			s.decide(ctx, triggerStaleCheck, model.NotifySyncStale, day, &pushTrace{reason: ReasonQuietHours}, nil)
			continue
		}
		hours := int(now.Sub(*r.LastSample).Hours())
		// The stale loop's context has no user; the lines below get it from here,
		// as the event handlers' do from main, so no line carries user_id twice.
		f := logx.Fields{}
		if old := logx.FieldsFrom(ctx); old != nil {
			f = *old
		}
		f.UserID = r.ID.String()
		uctx, tr := withTrace(logx.WithFields(ctx, &f))
		err := s.deliver(uctx, &r, model.NotifySyncStale, day, apns.PushAlert, func(string) ([]byte, string, time.Time) {
			m := Stale(day, hours, now)
			return m.Payload(), m.Category + "-" + day, m.Expiration()
		})
		if errors.Is(err, errPushPaused) || errors.Is(err, errPushPauseUnknown) {
			s.decide(ctx, triggerStaleCheck, model.NotifySyncStale, day, tr, pausedOK(err))
			return pausedOK(err) // paused since the tick's check: the rest of the pass is skipped as well
		}
		if err != nil && !errors.Is(err, errPushFlagRead) && !errors.Is(err, errPushBindingDeferred) {
			s.Log.ErrorContext(uctx, "sync stale", "err", err)
		}
		s.decide(ctx, triggerStaleCheck, model.NotifySyncStale, day, tr, err)
	}
	return nil
}

// deliver claims (user, day, category) and sends to every device, built per
// device language. Tokens APNs reports as gone are dropped. When no device was
// reached because APNs could not be reached, the claim is given back (released,
// or for MORNING_SCORE kept undelivered) and the error returned, so the event is retried.
func (s *Service) deliver(ctx context.Context, r *store.Recipient, category, day, pushType string,
	build func(lang string) (payload []byte, collapse string, expires time.Time)) error {
	if s.apns == nil {
		count(category, "unconfigured")
		traceFrom(ctx).gate(ReasonAPNsUnconfigured)
		return nil
	}
	// Right before the claim as well (D469): a pause that began since the caller's check claims nothing, and the
	// caller stops (errPushPaused) instead of deferring the rest to after the pause.
	if paused, err := s.pushPaused(ctx, category); paused {
		if err == nil {
			err = errPushPaused
		}
		return err
	}
	claimedAt, claimed, err := s.St.ClaimNotificationAt(ctx, r.ID, day, category)
	if refused, settled := claimRefused(ctx, category, err); refused {
		return settled
	}
	if err != nil {
		return err
	}
	if !claimed {
		count(category, "duplicate")
		traceFrom(ctx).gate(ReasonAlreadyClaimed)
		return nil
	}
	return s.deliverClaimed(ctx, r, category, day, claimedAt, pushType, nil, build)
}

// deliverClaimed sends for a claim made by the caller and settles the claim from
// the outcome. Without a gate (D429) every device holds its binding row in
// sendAll's check until APNs answers. With one (D424) the transport holds the
// grant lock and binding row together until APNs answers. A withdrawn grant
// (store.ErrConsentRequired) erased the claim: it is left alone, so a claim made
// under a new grant survives. A time hold that stopped every device gives an
// undelivered claim back. claimedAt is the claim's generation (store.ClaimNotificationAt; zero when the
// claim has none): the first health device's grant must predate it, and a failed give-back is retried
// against it.
func (s *Service) deliverClaimed(ctx context.Context, r *store.Recipient, category, day string, claimedAt time.Time,
	pushType string, gate *writeGate, build func(lang string) (payload []byte, collapse string, expires time.Time)) error {
	// The day's one morning alert is not lost to APNs being busy or down: a 429 or 5xx on every device
	// gives it back undelivered, as a transport error does.
	morning := category == model.NotifyMorningScore
	accepted, lastErr, held := s.sendAll(ctx, r, category, pushType, morning, claimedAt, gate, build)
	if errors.Is(lastErr, store.ErrConsentRequired) {
		return nil
	}
	if morning && accepted == 0 && lastErr == nil && !held && len(r.Tokens) == 0 {
		// Every device's binding changed since the read (a renewed registration) or is gone: nobody was
		// alerted, so the next sender, with a fresh read of the devices, takes the claim over.
		s.giveBack(ctx, giveback{user: r.ID, day: day, category: category, undelivered: true, claimedAt: claimedAt})
		count(category, "failed")
		return nil
	}
	// Release on a send error, including a failed payload stamp, when nothing was delivered.
	// A final APNs refusal alone keeps the claim, including for guardrails (D361). A morning
	// alert stays claimed as undelivered: a scored event may have given way to this claim, and
	// the next morning check or event takes it over (store.NotificationUndelivered).
	if accepted == 0 && lastErr != nil {
		s.giveBack(ctx, giveback{user: r.ID, day: day, category: category, undelivered: morning, claimedAt: claimedAt})
		if errors.Is(lastErr, store.ErrPushBindingDeferred) {
			count(category, "binding_deferred")
			return errPushBindingDeferred
		}
		count(category, "failed")
		return lastErr
	}
	if held && lastErr == nil {
		// A gate stopped delivery without reaching any device: the claim goes back with
		// what it opened. The gate counted it; a failed release of a morning claim is retried by the next tick.
		s.giveBack(ctx, giveback{user: r.ID, day: day, category: category, claimedAt: claimedAt})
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
		s.Log.InfoContext(ctx, "push", "category", categoryLabel(category), "day", day, "devices", accepted, "of", len(r.Tokens))
	}
	return nil
}

// sendAll checks the live push flag (D416), builds
// the push per device language, and drops tokens APNs reports as gone. It
// reports how many devices took the push and the last error, including stamping
// failures. Each submission holds a shared lock on the loaded binding until APNs
// answers or the transport fails (D429). The hold is released before the next
// check on a resend and before recording delivery or pruning a token. Changed
// bindings are skipped. Busy and unreadable bindings are skipped and may be retried.
// One pool slot covers all holds in the delivery, including resends. Without a slot
// the delivery defers before it touches any device. retryServerErrors makes a
// 429 or 5xx from APNs the returned error, so the caller can retry.
//
// Without a gate, check reads the flag and takes the row hold (D429). With a
// gate, each BeforeWrite uses one transaction inside the slot (D424). It takes
// the grant lock, checks the time window, holds the row, reads the live flag,
// and checks the time window again. Both locks stay held until APNs answers or
// the transport fails. Both are given back before a retry or resend.
//
// A changed grant (store.ErrConsentRequired) stops delivery without recording or releasing a claim.
// A hold for time keeps the token and counts as no failure. Once the time gate holds a send it is
// not asked again. held reports that it stopped a device and no device accepted the push, so the
// caller gives its claim back: a device APNs only answered (410 for a stale token, a final refusal)
// is no delivery, and nobody was alerted (D423).
func (s *Service) sendAll(ctx context.Context, r *store.Recipient, category, pushType string, retryServerErrors bool,
	claimedAt time.Time, gate *writeGate,
	build func(lang string) (payload []byte, collapse string, expires time.Time)) (accepted int, lastErr error, held bool) {
	if len(r.Tokens) == 0 {
		return 0, nil, false
	}
	tr := traceFrom(ctx)
	releaseSlot, err := s.St.PushBindingSlot(ctx)
	if err != nil {
		if errors.Is(err, store.ErrPushBindingDeferred) {
			tr.gate(ReasonBindingBusy)
		}
		return 0, err, false
	}
	defer releaseSlot()

	gated := 0
	stopped := false
	var pushErr error
	var healthGrant *model.Consent // the grant the first health hold saw (store.HoldHealthPushBinding)
	kept := r.Tokens[:0:0]
	for _, t := range r.Tokens {
		var release func()
		releaseBinding := func() {
			if release != nil {
				release()
				release = nil
			}
		}
		check := func(ctx context.Context) error {
			releaseBinding() // On a resend, give back the connection before reading the flag.
			if stopped {
				return errGated
			}
			if gate != nil {
				return nil // BeforeWrite checks the grant, binding and flag together (D424).
			}
			if pushErr == nil {
				pushErr = s.checkPushFlag(ctx, category)
			}
			if pushErr != nil {
				return pushErr
			}
			var err error
			if carriesHealthData(category) {
				// The consent in force at the write, under the withdrawal's lock; the first device's grant
				// (no newer than the claim) is the delivery's, so a withdrawal and a new grant between two
				// devices stop the rest. A refused hold returns no grant and leaves the pin as it was.
				var grant *model.Consent
				release, grant, err = s.St.HoldHealthPushBinding(ctx, r.ID, t, healthGrant, claimedAt)
				if err == nil {
					healthGrant = grant
				}
			} else {
				release, err = s.St.HoldPushBinding(ctx, r.ID, t)
			}
			if errors.Is(err, store.ErrConsentRequired) {
				count(category, "consent")
				return err // sendAll stops the delivery and leaves the claim: a later grant does not replay it
			}
			return pushBindingError(err)
		}
		var beforeWrite func(context.Context) (func(), error)
		if gate != nil {
			beforeWrite = func(ctx context.Context) (func(), error) {
				// A transport retry gives back the previous transaction before taking either lock.
				releaseBinding()
				hold, enabled, err := s.CoachStore.HoldGuardedPushBinding(ctx, r.ID, t, gate.grant, func() error {
					if !gate.mayGo() {
						return errGated
					}
					return nil
				}, func(all []model.FeatureFlag) error {
					if !flags.Enabled(all, model.FlagNutrition, r.ID) || !flags.Enabled(all, model.FlagTodayRecommendation, r.ID) {
						return errGated
					}
					return nil
				})
				switch {
				case errors.Is(err, store.ErrConsentRequired):
					count(category, "stale")
					return nil, err
				case errors.Is(err, errGated):
					return nil, err
				case errors.Is(err, store.ErrPushFlagRead), errors.Is(err, store.ErrRolloutRead):
					return nil, s.pushFlagResult(ctx, category, false, err)
				case err != nil:
					return nil, pushBindingError(err)
				}
				release = hold
				if err := s.pushFlagResult(ctx, category, enabled, nil); err != nil {
					releaseBinding()
					return nil, err
				}
				if !gate.mayGo() { // the row and flag reads can take time
					releaseBinding()
					return nil, errGated
				}
				return func() {}, nil // Send owns the hold through the APNs response.
			}
		}
		var res apns.Result
		attempted := false
		err := check(ctx)
		if err == nil {
			payload, collapse, expires := build(Language(t.Locale))
			payload, err = WithAccount(payload, r.ID)
			if err != nil {
				releaseBinding()
			} else {
				attempted = true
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
				if gate != nil && (errors.Is(err, errPushDisabled) || errors.Is(err, errPushFlagRead)) {
					stopped = true // a disabled push flag or a failed flag read stops the delivery
				}
			}
		}
		tr.device(t.Env, res, err, attempted)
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
			if category != model.NotifyCoachGuardrail {
				s.Log.InfoContext(logx.WithoutFields(ctx), "push token dropped", "category", categoryLabel(category),
					"env", decisionAPNsEnv(t.Env), "status", res.Status, "reason", decisionAPNsReason(res.Reason))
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
				s.Log.WarnContext(ctx, "apns refused", "category", categoryLabel(category), "status", res.Status, "reason", res.Reason, "device_id", t.DeviceID)
				if retryServerErrors && (res.Status == http.StatusTooManyRequests || res.Status >= http.StatusInternalServerError) && lastErr == nil {
					lastErr = errAPNsUnavailable
				}
			}
		}
	}
	r.Tokens = kept // a later send of the same event skips the dropped ones
	return accepted, lastErr, gated > 0 && accepted == 0
}

var (
	errPushDisabled        = errors.New("push disabled")
	errPushFlagRead        = errors.New("push flag unavailable")
	errPushBindingDeferred = events.Defer(PushBindingRetryAfter)
	errAPNsUnavailable     = errors.New("APNs could not take the push") // a 429 or 5xx on every device, when retried
)

// checkPushFlag is the server's push kill switch (D416): only a stored push.enabled row with enabled false
// stops delivery, for every account. Its rollout and allow-list gate the app's push prompt, not the server's
// sends, so an operator's tester-only row never silences the accounts that already registered a device.
func (s *Service) checkPushFlag(ctx context.Context, category string) error {
	all, err := s.St.Flags(ctx)
	if err != nil {
		return s.pushFlagResult(ctx, category, false, err)
	}
	for _, flag := range all {
		if flag.Key == model.FlagPushEnabled && !flag.Enabled {
			return s.pushFlagResult(ctx, category, false, nil)
		}
	}
	return nil
}

func (s *Service) pushFlagResult(ctx context.Context, category string, enabled bool, err error) error {
	if err != nil {
		count(category, "flag_error")
		s.Log.WarnContext(logx.WithoutFields(ctx), "push flag unavailable", "category", categoryLabel(category))
		return errPushFlagRead
	}
	if !enabled {
		count(category, "disabled")
		return errPushDisabled
	}
	return nil
}

// errBindingChanged: the install's token is now another account's (D327).
var errBindingChanged = errors.New("push binding changed")

// errGated: sendAll's gate said the send may no longer go.
var errGated = errors.New("send gated")

// writeGate carries the admitting grant into the transport (D424). mayGo checks
// quiet hours and local day after the grant lock and again after the row and flag reads.
type writeGate struct {
	grant *model.Consent
	mayGo func() bool
}

// bindingSkipped logs err from a binding check and reports whether it says the
// binding changed, so the device is skipped rather than retried. Any other
// binding error is retryable. A busy binding gets its own count.
func (s *Service) bindingSkipped(ctx context.Context, category string, t model.PushToken, err error) bool {
	if errors.Is(err, errBindingChanged) {
		if category != model.NotifyCoachGuardrail { // the guardrail leaves no line next to a user (D361)
			s.Log.InfoContext(ctx, "push binding changed", "category", categoryLabel(category), "device_id", t.DeviceID)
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

// noRequestSent says err is a refusal from the guarded write,
// raised before any request went out: a real transport error is not.
func noRequestSent(err error) bool {
	var read bindingReadError
	return errors.Is(err, errGated) || errors.Is(err, errBindingChanged) || errors.As(err, &read) ||
		errors.Is(err, store.ErrConsentRequired) || errors.Is(err, errPushDisabled) || errors.Is(err, errPushFlagRead)
}

// bindingReadError is a binding the store could not read.
type bindingReadError struct{ err error }

func (e bindingReadError) Error() string { return "check push binding: " + e.err.Error() }
func (e bindingReadError) Unwrap() error { return e.err }

func pushBindingError(err error) error {
	if errors.Is(err, store.ErrPushBindingChanged) {
		return errBindingChanged
	}
	if err != nil {
		return bindingReadError{err}
	}
	return nil
}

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

// refresh is what follows scoring an ingested event's days: the silent push, then
// ACTIVITY_SCORED for the workouts the event scored (D435). A retry of the event
// meets the silent push's window and the activities' claims, so neither repeats.
func (s *Service) refresh(ctx context.Context, ev model.RefreshEvent) error {
	// Before the silent push and every activity's claim (D469): while push is paused neither is sent, and the
	// activities are not announced after the pause either (their claims are never taken).
	if paused, err := s.pushPaused(ctx, Refresh); paused {
		return err
	}
	silentErr := s.silentRefresh(ctx, ev)
	activityErr := s.activities(ctx, ev)
	for _, err := range []error{activityErr, silentErr} {
		if _, deferred := events.Deferred(err); deferred {
			return err
		}
	}
	return errors.Join(silentErr, activityErr)
}

// activities sends one ACTIVITY_SCORED per scored workout, once (D435). Only a sync's or a direct
// connection record's event announces: an import or a disconnect is history. A workout that ended
// more than SessionFresh ago is scored, not announced, as for a session. Each workout has its own
// claim in notifications_sent (store.ActivityClaim), taken before the send. The SESSION_SCORED
// preference gates it. A muted or quiet-hours workout is settled with a claim and no send, so it is
// not announced later, as a session in quiet hours is not.
func (s *Service) activities(ctx context.Context, ev model.RefreshEvent) error {
	if ev.Reason != model.ReasonSync && ev.Reason != model.ReasonConnect {
		return nil
	}
	if s.apns == nil {
		return nil
	}
	now := s.Now()
	list, err := s.St.ScoredActivities(ctx, ev.UserID, now.Add(-SessionFresh))
	if err != nil || len(list) == 0 {
		return err
	}
	r, ok, err := s.recipient(ctx, ev.UserID, model.NotifyActivityScored)
	if !ok {
		return err
	}
	settle := ""
	if !Allowed(r.Prefs, model.NotifySessionScored) {
		settle = "muted"
	} else if _, quiet := QuietUntil(r.Prefs, now.In(r.Loc)); quiet {
		settle = "quiet"
	}
	var errs []error
	for _, a := range list {
		if len(r.Tokens) == 0 {
			// Every device's binding changed since the read (a renewed registration, another account's
			// sign-in): the rest stay unclaimed for the next event's fresh read, not settled with no send.
			break
		}
		day, claim := a.StartAt.In(r.Loc).Format(dayLayout), store.ActivityClaim(a.ID)
		// The claim re-checks, under the lock the fold and duplicate writers take, that this workout is still
		// the kept copy and that nothing in its chain is claimed: one activity, one claim, in any order.
		claimed, err := s.St.ClaimActivity(ctx, r.ID, day, a.ID)
		if refused, settled := claimRefused(ctx, model.NotifyActivityScored, err); refused {
			return pausedOK(settled) // blocked or paused since the read: this and the rest claim nothing
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !claimed {
			count(model.NotifyActivityScored, "duplicate")
			continue
		}
		if settle != "" {
			count(model.NotifyActivityScored, settle)
			continue
		}
		strain := a.Strain
		err = s.deliverClaimed(ctx, &r, claim, day, time.Time{}, apns.PushAlert, nil, func(lang string) ([]byte, string, time.Time) {
			m := Activity(day, strain, now, lang)
			return m.Payload(), m.Category + "-" + a.ID.String()[:8], m.Expiration()
		})
		if _, deferred := events.Deferred(err); deferred {
			return err // the wait box brings the event back; the claims already settled stay
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(r.Tokens) == 0 {
			// No device is left (a device that took the push stays in r.Tokens), so nobody was alerted:
			// the claim goes back and the next event, with the renewed binding, sends it.
			s.giveBack(ctx, giveback{user: r.ID, day: day, category: claim})
		}
	}
	return errors.Join(errs...)
}

// CheckMorning sends the morning notification of a day without a night (D434, D435): MORNING_SCORE
// with NoNight, once per local day, from NoNightFromHour to StaleToHour local, outside quiet hours
// (a later tick sends it once they end), under the MORNING_SCORE claim the morning event uses, so
// the day gets one morning alert either way. If the night arrived between the read and the claim,
// it sends the scored morning instead. A morning alert a failed send left undelivered is listed
// again and sent by a later tick, scored if the night arrived meanwhile. It first gives back the
// claims whose give-back failed earlier. It does nothing without APNs, and stops between two users
// when ctx ends.
func (s *Service) CheckMorning(ctx context.Context) error {
	if s.apns == nil {
		return nil
	}
	if paused, err := s.tickPaused(ctx, "morning_check"); paused {
		return err // D469: nothing claimed, sent or given back; after the resume the check runs again inside its hours
	}
	s.retryGivebacks(ctx)
	now := s.Now()
	cands, err := s.St.NoNightCandidates(ctx, now)
	if err != nil {
		return err
	}
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		local := now.In(c.Loc)
		if local.Format(dayLayout) != c.Day {
			continue
		}
		if local.Hour() < NoNightFromHour || local.Hour() >= StaleToHour {
			s.decide(ctx, triggerMorningCheck, model.NotifyMorningScore, c.Day, &pushTrace{reason: ReasonOutsideHours}, nil)
			continue
		}
		if len(c.Tokens) == 0 {
			s.decide(ctx, triggerMorningCheck, model.NotifyMorningScore, c.Day, &pushTrace{reason: ReasonNoDevice}, nil)
			continue
		}
		if !Allowed(c.Prefs, model.NotifyMorningScore) {
			s.decide(ctx, triggerMorningCheck, model.NotifyMorningScore, c.Day, &pushTrace{reason: ReasonMuted}, nil)
			continue
		}
		if _, quiet := QuietUntil(c.Prefs, local); quiet {
			s.decide(ctx, triggerMorningCheck, model.NotifyMorningScore, c.Day,
				&pushTrace{reason: ReasonQuietHours, outcome: OutcomeDeferred}, nil)
			continue
		}
		f := logx.Fields{}
		if old := logx.FieldsFrom(ctx); old != nil {
			f = *old
		}
		f.UserID = c.ID.String()
		uctx, tr := withTrace(logx.WithFields(ctx, &f))
		err := s.noNight(uctx, &c.Recipient, c.Day)
		if err != nil && !errors.Is(err, errPushFlagRead) &&
			!errors.Is(err, errPushBindingDeferred) {
			// Only a day without a night gets here: the line names no account (second Codex review on #386).
			s.Log.ErrorContext(logx.WithoutFields(ctx), "morning check", "err", err)
		}
		s.decide(ctx, triggerMorningCheck, model.NotifyMorningScore, c.Day, tr, err)
	}
	return nil
}

func (s *Service) noNight(ctx context.Context, r *store.Recipient, day string) error {
	claimedAt, claimed, err := s.St.ClaimNotificationAt(ctx, r.ID, day, model.NotifyMorningScore)
	if refused, settled := claimRefused(ctx, model.NotifyMorningScore, err); refused {
		return pausedOK(settled) // blocked or paused since the tick's read: nothing claimed
	}
	if err != nil {
		return err
	}
	if !claimed {
		count(model.NotifyMorningScore, "duplicate")
		traceFrom(ctx).gate(ReasonAlreadyClaimed)
		return nil
	}
	undelivered := giveback{user: r.ID, day: day, category: model.NotifyMorningScore, undelivered: true, claimedAt: claimedAt}
	// The day as it is now the claim is held, not as the candidates' read saw it: the text must match it.
	score, err := s.St.MorningScore(ctx, r.ID, day)
	if err == nil && score.Recovery == nil && !score.NoNight {
		err = store.ErrNotFound // emptied since the read (a range rescore): the no-night alert would be false
	}
	if err != nil {
		// Undelivered, not deleted: a later tick sends it if the day gets its data or its night back.
		s.giveBack(ctx, undelivered)
		if errors.Is(err, store.ErrNotFound) {
			count(model.NotifyMorningScore, "stale")
			traceFrom(ctx).gate(ReasonNoScore)
			return nil
		}
		return err
	}
	brief := false
	if score.Recovery != nil && s.Coach != nil && model.NamesCoachBrief(s.Coach.Policy.Version) {
		// The scored morning the event gave way to, worded as the event would (coach.go's scored). The
		// wording depends on the rollout: a flag read that fails sends nothing, and a later tick tries again.
		all, err := s.St.Flags(ctx)
		if err != nil {
			s.giveBack(ctx, undelivered)
			count(model.NotifyMorningScore, "flag_error")
			return errPushFlagRead
		}
		brief = flags.Enabled(all, model.FlagTodayRecommendation, r.ID)
	}
	return s.deliverClaimed(ctx, r, model.NotifyMorningScore, day, claimedAt, apns.PushAlert, nil, func(lang string) ([]byte, string, time.Time) {
		m := NoNight(day, r.Loc)
		if score.Recovery != nil {
			m = Morning(day, *score.Recovery, score.Readiness, score.State, r.Loc, lang, brief)
		}
		return m.Payload(), m.Category + "-" + day, m.Expiration()
	})
}

// silentRefresh sends a silent push after scoring finishes the ingested event's days.
// Connect and disconnect use the provider window and check both windows. Sync,
// import and other reasons check only the user window, shared with the morning
// refresh. APNs collapses these pushes per day.
func (s *Service) silentRefresh(ctx context.Context, ev model.RefreshEvent) error {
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
	accepted, lastErr, held := s.sendAll(ctx, &r, Refresh, apns.PushBackground, true, time.Time{}, nil, func(string) ([]byte, string, time.Time) {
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
		if !errors.Is(lastErr, errPushFlagRead) && !errors.Is(lastErr, errAPNsUnavailable) {
			s.Log.WarnContext(ctx, "refresh push", "err", lastErr)
		}
	}
	count(Refresh, "failed")
	return lastErr
}

// giveBack returns a claim nothing reached a device for. A failed give-back is logged with the category
// and the error's class alone (no account, day, workout or error text on the line). A morning claim's is
// kept for the next tick (retryGivebacks), so a database blip does not leave the claim to block the day's
// alert. Notify runs one instance; a restart before the next tick loses the retry, and the log line is then
// what is left of it. Other categories' are logged only, and a guardrail's keeps its own line (D361,
// security review R2), as in coach.go.
func (s *Service) giveBack(ctx context.Context, g giveback) {
	var err error
	if g.undelivered {
		err = s.St.NotificationUndelivered(ctx, g.user, g.day, g.category)
	} else {
		err = s.St.ReleaseNotification(ctx, g.user, g.day, g.category)
	}
	if err == nil {
		return
	}
	if g.category == model.NotifyCoachGuardrail {
		s.pushError(ctx, g.category, "release claim", err)
		return
	}
	s.Log.WarnContext(logx.WithoutFields(ctx), "release claim", "category", categoryLabel(g.category), coach.ErrorAttribute(err))
	if g.category != model.NotifyMorningScore || g.claimedAt.IsZero() {
		return // only the day's morning alert has a generation to retry against; the rest is logged
	}
	s.givebackMu.Lock()
	if s.givebacks == nil {
		s.givebacks = make(map[giveback]struct{})
	}
	s.givebacks[g] = struct{}{}
	s.givebackMu.Unlock()
}

// retryGivebacks tries the failed morning give-backs again, each once per tick, before the tick reads its
// candidates. Each retry touches the claim only while it is still the held, unsettled claim of the same
// generation (store.RetryGiveback): a first attempt that did land, a takeover and a settlement since are
// left alone, so a retry never reopens an alert another sender holds or sent.
func (s *Service) retryGivebacks(ctx context.Context) {
	s.givebackMu.Lock()
	pending := make([]giveback, 0, len(s.givebacks))
	for g := range s.givebacks {
		pending = append(pending, g)
	}
	s.givebackMu.Unlock()
	for _, g := range pending {
		if ctx.Err() != nil {
			return
		}
		if err := s.St.RetryGiveback(ctx, g.user, g.day, g.category, g.undelivered, g.claimedAt); err != nil {
			s.Log.WarnContext(logx.WithoutFields(ctx), "release claim", "category", categoryLabel(g.category), coach.ErrorAttribute(err))
			continue
		}
		s.givebackMu.Lock()
		delete(s.givebacks, g)
		s.givebackMu.Unlock()
	}
}

func (s *Service) pushError(ctx context.Context, category, message string, err error) {
	if category == model.NotifyCoachGuardrail {
		s.Log.WarnContext(logx.WithoutFields(ctx), message, "category", "coach", coach.ErrorAttribute(err))
		return
	}
	s.Log.WarnContext(ctx, message, "err", err)
}
