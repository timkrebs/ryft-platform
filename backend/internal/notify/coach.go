package notify

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// CoachStore contains the notification producer's decision writes and period claim.
type CoachStore interface {
	coach.DecisionStore
	HoldGuardedPushBinding(context.Context, uuid.UUID, model.PushToken, *model.Consent, func() error, func([]model.FeatureFlag) error) (func(), bool, error)
	ClaimGuardrail(context.Context, uuid.UUID, string, string, bool, *model.Consent) (bool, error)
	ObserveGuardrailPeriod(context.Context, uuid.UUID, store.GuardrailObservation, *model.Consent) error
}

func (s *Service) scored(ctx context.Context, ev model.ScoredEvent) error {
	if s.Coach == nil {
		if ev.Due == model.CoachDueEndOfDay {
			return nil
		}
		return s.morning(ctx, ev)
	}
	all, err := s.Coach.St.Flags(ctx)
	if err != nil {
		if ev.Due != model.CoachDueEndOfDay {
			s.decide(ctx, triggerScored, model.NotifyMorningScore, ev.Day, &pushTrace{reason: ReasonFlagUnreadable}, err)
		}
		return coach.SafeError(err)
	}
	if ev.Due == model.CoachDueEndOfDay {
		return s.drainCoach(ctx, ev, all)
	}
	served := model.NamesCoachBrief(s.Coach.Policy.Version) && flags.Enabled(all, model.FlagTodayRecommendation, ev.UserID)
	// Send the morning alert before doing any brief read or decision work.
	morningErr := s.morning(ctx, ev)
	drainErr := s.drainCoach(ctx, ev, all)
	var guardrailErr error
	if served { // the observation needs no APNs client (see guardrailDelivery)
		guardrailErr = s.guardrail(ctx, ev, all)
	}
	if _, deferred := events.Deferred(guardrailErr); deferred {
		return guardrailErr
	}
	if _, deferred := events.Deferred(morningErr); deferred {
		return morningErr
	}
	return errors.Join(morningErr, drainErr, guardrailErr)
}

func (s *Service) drainCoach(ctx context.Context, ev model.ScoredEvent, all []model.FeatureFlag) error {
	err := s.Coach.Drain(ctx, s.CoachStore, ev.UserID, ev.Day, all)
	if err != nil {
		s.Log.ErrorContext(ctx, "coach log write failed", "op", "coach_log_write", coach.ErrorAttribute(err))
	}
	return coach.SafeError(err)
}

func (s *Service) guardrail(ctx context.Context, ev model.ScoredEvent, all []model.FeatureFlag) error {
	err := s.guardrailDelivery(ctx, ev, all)
	if errors.Is(err, errPushBindingDeferred) {
		return err
	}
	return coach.SafeError(err)
}

// guardrailDelivery claims the period under the grant used by the brief (D380).
// A binding slot timeout releases the claim and its period, then defers the event to the wait box.
// Quiet hours suppress the guardrail and leave no claim (see guardrailMayGo, read again right
// before the claim and the send). A morning deferral can bring it back when quiet hours end.
//
// Every brief is also an observation of the account's period (store.ObserveGuardrailPeriod),
// sent or not: a GREEN day ends it, a day without a guardrail or in quiet hours keeps it. A period has
// no timeout, so the observation comes first and depends on nothing of the push channel: not the device
// token, the category preference or the APNs client, which are checked afterwards.
func (s *Service) guardrailDelivery(ctx context.Context, ev model.ScoredEvent, all []model.FeatureFlag) error {
	const category = model.NotifyCoachGuardrail
	if !flags.Enabled(all, model.FlagNutrition, ev.UserID) {
		return nil
	}
	subject, err := s.Coach.St.CoachSubject(ctx, ev.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.Coach.Policy.Pilot.Grant(subject.Consent, s.Coach.Policy.Version) == nil {
		return nil
	}
	loc, err := coach.Location(subject.TZ)
	if err != nil {
		return err
	}
	if s.Now().In(loc).Format(dayLayout) != ev.Day {
		return nil
	}
	result, err := s.Coach.Day(ctx, subject, all, ev.Day, true)
	if errors.Is(err, store.ErrConsentRequired) {
		return nil
	}
	if err != nil {
		return err
	}
	if result.NutritionGrant == nil {
		return nil
	}
	observed := store.GuardrailObservation{Day: ev.Day, Availability: result.Availability, LastGreen: result.LastGreen}
	if len(result.Brief.Guardrails) != 0 {
		observed.Since, observed.Open = result.Brief.Guardrails[0].Since, result.GuardrailOpen
		for _, guardrail := range result.Brief.Guardrails[1:] {
			observed.Since = min(observed.Since, guardrail.Since)
		}
	}
	if err := s.CoachStore.ObserveGuardrailPeriod(ctx, ev.UserID, observed, result.NutritionGrant); err != nil {
		return err
	}
	if observed.Since == "" {
		return nil
	}
	// The push channel comes after the observation: a period has no timeout, so every served account is
	// observed, whether it has a device, allows the category or has an APNs client.
	if s.apns == nil {
		count(category, "unconfigured")
		return nil
	}
	// The observation above is no push and runs in a pause; the claim and the send do not (D469).
	if paused, err := s.pushPaused(ctx, category); paused {
		return err
	}
	r, ok, err := s.recipient(ctx, ev.UserID, category)
	if !ok {
		return err
	}
	if !Allowed(r.Prefs, category) {
		count(category, "muted")
		return nil
	}
	if !s.guardrailMayGo(&r, ev.Day) {
		return nil
	}
	claimed, err := s.CoachStore.ClaimGuardrail(ctx, r.ID, ev.Day, observed.Since, result.GuardrailOpen, result.NutritionGrant)
	if refused, settled := claimRefused(ctx, category, err); refused {
		return pausedOK(settled) // blocked or paused since the reads above: nothing claimed (D469)
	}
	if err != nil {
		return err
	}
	if !claimed {
		count(category, "duplicate")
		return nil
	}
	if !s.guardrailMayGo(&r, ev.Day) { // quiet hours began after the claim: give it back, with its period
		// A failed release is logged without the user and not retried (security review R2): a redelivery would
		// find the period and send nothing, and its failure line would carry the user's fields.
		if err := s.St.ReleaseNotification(ctx, r.ID, ev.Day, category); err != nil {
			s.pushError(ctx, category, "release claim", err)
		}
		return nil
	}
	gate := &writeGate{
		grant: result.NutritionGrant,
		mayGo: func() bool { return s.guardrailMayGo(&r, ev.Day) },
	}
	return s.deliverClaimed(ctx, &r, category, ev.Day, time.Time{}, apns.PushAlert, gate, func(lang string) ([]byte, string, time.Time) {
		m := Message{Category: model.NotifyCoachGuardrail, Day: ev.Day, Lang: lang}
		return m.Payload(), m.Category + "-" + ev.Day, m.Expiration()
	})
}

// guardrailMayGo reads a fresh clock: the guardrail goes out only while the user's local day still is
// day and no quiet hours cover it (D380: quiet hours win). The handler's first reading is stale by
// the brief read, a slow one can cross 22:00 or midnight; so this runs right before the claim, again
// after it, and after the late binding and grant checks for each send or resend.
func (s *Service) guardrailMayGo(r *store.Recipient, day string) bool {
	now := s.Now().In(r.Loc)
	if now.Format(dayLayout) != day {
		count(model.NotifyCoachGuardrail, "stale")
		return false
	}
	if _, quiet := QuietUntil(r.Prefs, now); quiet {
		count(model.NotifyCoachGuardrail, "quiet")
		return false
	}
	return true
}
