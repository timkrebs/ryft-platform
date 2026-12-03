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
	ClaimGuardrail(context.Context, uuid.UUID, string, string, bool, *model.Consent) (bool, error)
}

func (s *Service) scored(ctx context.Context, ev model.ScoredEvent) error {
	if s.Coach == nil {
		if ev.Due == model.CoachDueEndOfDay {
			return nil
		}
		return s.morning(ctx, ev, false)
	}
	all, err := s.Coach.St.Flags(ctx)
	if err != nil {
		return coach.SafeError(err)
	}
	if ev.Due == model.CoachDueEndOfDay {
		return s.drainCoach(ctx, ev, all)
	}
	served := flags.Enabled(all, model.FlagTodayRecommendation, ev.UserID)
	// Send the morning alert before doing any brief read or decision work.
	morningErr := s.morning(ctx, ev, served)
	drainErr := s.drainCoach(ctx, ev, all)
	var guardrailErr error
	if served && s.APNs != nil {
		guardrailErr = s.guardrail(ctx, ev, all)
	}
	// Only the morning alert defers an event: the guardrail never does (see guardrailDelivery).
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
	return coach.SafeError(s.guardrailDelivery(ctx, ev, all))
}

// guardrailDelivery claims the period under the grant used by the brief (D380). It never
// defers the event: a deferral that exists only for a guardrail would be logged by the event
// bus, and say that the account had one (D361). In quiet hours it sends nothing and takes no
// claim: when the morning alert defers, the redelivery runs this again once they end; when it
// does not, the next day in the same period sends it.
func (s *Service) guardrailDelivery(ctx context.Context, ev model.ScoredEvent, all []model.FeatureFlag) error {
	const category = model.NotifyCoachGuardrail
	r, ok, err := s.recipient(ctx, ev.UserID, category)
	if !ok {
		return err
	}
	now := s.Now().In(r.Loc)
	if now.Format(dayLayout) != ev.Day || !Allowed(r.Prefs, category) {
		return nil
	}
	subject, err := s.Coach.St.CoachSubject(ctx, ev.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	result, err := s.Coach.Day(ctx, subject, all, ev.Day, true)
	if err != nil || len(result.Brief.Guardrails) == 0 {
		return err
	}
	if _, quiet := QuietUntil(r.Prefs, now); quiet {
		count(category, "quiet")
		return nil
	}
	since := result.Brief.Guardrails[0].Since
	for _, guardrail := range result.Brief.Guardrails[1:] {
		since = min(since, guardrail.Since)
	}
	claimed, err := s.CoachStore.ClaimGuardrail(ctx, r.ID, ev.Day, since, result.GuardrailOpen, result.NutritionGrant)
	if err != nil {
		return err
	}
	if !claimed {
		count(category, "duplicate")
		return nil
	}
	return s.deliverClaimed(ctx, &r, category, ev.Day, apns.PushAlert, func(string) ([]byte, string, time.Time) {
		m := Guardrail(ev.Day)
		return m.Payload(), m.Category + "-" + ev.Day, m.Expiration()
	})
}
