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

// activeGranted says whether the day's active time may be scored for u: its current consent is to a policy version
// that names active time (model.NamesProfileBody, the one list ingest's Fitness gate and the day routes read). It
// does not depend on CONSENT_ENFORCE: no consent or an older one scores no active time in any mode; the column
// stays NULL (D311). Not rechecked under the consent lock when the row is stored: the day routes serve active_min
// only under a covering consent, so a value stored in a withdrawal race is never served.
func activeGranted(u model.User) bool {
	return u.Consent != nil && model.NamesProfileBody(u.Consent.PolicyVersion)
}

// activeTime is the day's active minutes (ActiveMinutes) over every visible workout that overlaps the day, clipped
// to it (D311): this date's (all of d.workouts but the duplicates d.dups hides), and the earlier dates' visible
// workouts that started up to activeLookback before midnight and run past it, visible as their own pass stored them.
func (e *Engine) activeTime(ctx context.Context, userID uuid.UUID, d strainDay, points []HRPoint, rhr, maxHR float64, dayStart, dayEnd time.Time) (*int, error) {
	var workouts [][2]time.Time
	for _, w := range d.workouts {
		if _, hidden := d.dups[w.ID]; !hidden {
			workouts = append(workouts, [2]time.Time{w.Start, w.End})
		}
	}
	earlier, err := e.st.VisibleWorkoutsBetween(ctx, userID, dayStart.Add(-activeLookback), dayStart)
	if err != nil {
		return nil, err
	}
	for _, w := range earlier {
		if w.End.After(dayStart) {
			workouts = append(workouts, [2]time.Time{w.Start, w.End})
		}
	}
	return ActiveMinutes(points, rhr, maxHR, workouts, dayStart, dayEnd), nil
}
