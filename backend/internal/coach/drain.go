package coach

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// DecisionStore reads pending work and commits its result transactionally.
type DecisionStore interface {
	CoachPending(context.Context, uuid.UUID, string) ([]store.CoachPending, error)
	DropExpiredCoachPending(context.Context, uuid.UUID, store.CoachPending) error
	WriteCoachDecision(context.Context, uuid.UUID, store.CoachPending, *model.Consent, func(string) bool, model.CoachDecision) error
	WriteCoachOutcome(context.Context, uuid.UUID, store.CoachPending, *model.Consent, func(string) bool, model.CoachOutcome) error
}

// Drain treats the event as a nudge. The pending rows dictate the work and the
// transaction that writes a result consumes its pending row.
func (c Coach) Drain(ctx context.Context, st DecisionStore, user uuid.UUID, through string, all []model.FeatureFlag) error {
	if c.Policy.NamesLog == nil || !c.Policy.NamesLog(c.Policy.Version) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	pending, err := st.CoachPending(ctx, user, through)
	if err != nil || len(pending) == 0 {
		return err
	}
	subject, err := c.St.CoachSubject(ctx, user)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	loc, err := Location(subject.TZ)
	if err != nil {
		return err
	}
	oldest := civilDate(c.Now().In(loc).Format(dayLayout)).AddDate(0, 0, 1-store.CoachHistoryDays).Format(dayLayout)
	cache := make(map[string]Result)
	for _, work := range pending {
		if work.Day < oldest {
			if err := st.DropExpiredCoachPending(ctx, user, work); err != nil {
				return err
			}
			continue
		}
		day := work.Day
		if work.Kind == "outcome" {
			day = civilDate(day).AddDate(0, 0, 1).Format(dayLayout)
		}
		out, ok := cache[day]
		if !ok {
			out, err = c.Day(ctx, subject, all, day, true)
			if errors.Is(err, store.ErrConsentRequired) {
				return nil
			}
			if err != nil {
				return err
			}
			cache[day] = out
		}
		if work.Kind == "row" {
			err = st.WriteCoachDecision(ctx, user, work, subject.Consent, c.Policy.NamesLog, model.CoachDecision{
				Day: work.Day, Brief: out.Brief, ModelVersion: out.ModelVersion, CoachingVersion: out.CoachingVersion,
			})
		} else {
			outcome := model.CoachOutcome{}
			if y := out.Brief.Yesterday; y != nil {
				outcome.Strain, outcome.EnergyKcal, outcome.EnergyTargetKcal = y.Strain, y.EnergyKcal, y.EnergyTargetKcal
			}
			if out.YesterdayStatus != "" {
				outcome.AthleteStatus = &out.YesterdayStatus
			}
			err = st.WriteCoachOutcome(ctx, user, work, subject.Consent, c.Policy.NamesLog, outcome)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
