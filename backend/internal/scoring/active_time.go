package scoring

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// activeLookback is how far before the day's midnight the pass reads the earlier dates' workouts that run past it:
// dupMargin + dupLongest, the longest workout the duplicate decision sees whole. A workout that started earlier (one
// longer than 48 h, on a date whose midnight is more than 48 h after its start) is not counted on that date (D311).
const activeLookback = dupMargin + dupLongest

// activeGrant is the consent the day's active time may be scored under: the user's current one when its policy
// version names active time (model.NamesProfileBody, the one list ingest's Fitness gate and the day routes read),
// else nil. It does not depend on CONSENT_ENFORCE: no consent or an older one scores no active time in any mode;
// the column stays NULL (D311). The grant travels with the row (store.ScoreRow.ActiveGrant): UpsertDailyScore
// stores active_min only while it still is the current consent, checked under the consent lock.
func activeGrant(u model.User) *model.Consent {
	if u.Consent == nil || !model.NamesProfileBody(u.Consent.PolicyVersion) {
		return nil
	}
	return u.Consent
}

// visibleDayWorkouts excludes the duplicate workouts hidden by this pass.
func visibleDayWorkouts(d strainDay) []model.Workout {
	var workouts []model.Workout
	for _, w := range d.workouts {
		if _, hidden := d.dups[w.ID]; !hidden {
			workouts = append(workouts, w)
		}
	}
	return workouts
}

// visibleOverlappingWorkouts adds earlier workouts that run past midnight (D311, D334).
func (e *Engine) visibleOverlappingWorkouts(ctx context.Context, userID uuid.UUID, d strainDay, dayStart time.Time) ([]model.Workout, error) {
	earlier, err := e.st.VisibleWorkoutsBetween(ctx, userID, dayStart.Add(-activeLookback), dayStart)
	if err != nil {
		return nil, err
	}
	return overlappingWorkouts(d, earlier, dayStart), nil
}

// overlappingWorkouts is the day's workouts less this pass's hidden duplicates (visibleDayWorkouts), then the earlier
// dates' visible ones (earlier, as VisibleWorkoutsBetween reads them) that end after dayStart.
func overlappingWorkouts(d strainDay, earlier []model.Workout, dayStart time.Time) []model.Workout {
	workouts := visibleDayWorkouts(d)
	for _, w := range earlier {
		if w.End.After(dayStart) {
			workouts = append(workouts, w)
		}
	}
	return workouts
}
