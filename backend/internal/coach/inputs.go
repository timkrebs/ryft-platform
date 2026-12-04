package coach

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// TrainingLoadStore reads the stored inputs shared by the day and brief reads.
type TrainingLoadStore interface {
	TrainingLoadDays(context.Context, uuid.UUID, string, string) ([]store.TrainingLoadDay, error)
	TrainingLoadWorkouts(context.Context, uuid.UUID, time.Time, time.Time) ([]store.TrainingLoadWorkout, error)
	FirstCompletedSessionStart(context.Context, uuid.UUID) (*time.Time, error)
}

// StatusStore reads the status periods under a checked policy.
type StatusStore interface {
	ConsentedStatusPeriods(context.Context, uuid.UUID, string, string, string) ([]model.StatusPeriod, error)
}

// StatusPeriods applies the status naming policy before reading periods.
func StatusPeriods(ctx context.Context, st StatusStore, u model.User, from, to string, names func(string) bool) ([]model.StatusPeriod, error) {
	if u.Consent == nil || names == nil || !names(u.Consent.PolicyVersion) {
		return []model.StatusPeriod{}, nil
	}
	return st.ConsentedStatusPeriods(ctx, u.ID, from, to, u.Consent.PolicyVersion)
}

// SleepPlanHistoryEnd returns the exclusive score-history bound for tonight’s planner.
func SleepPlanHistoryEnd(now time.Time) string {
	return civilDate(now.Format(dayLayout)).AddDate(0, 0, 1).Format(dayLayout)
}

// locations caches parsed timezones; there are only a few distinct ones.
var locations sync.Map

// Location resolves and caches the account’s time zone.
func Location(name string) (*time.Location, error) {
	if l, ok := locations.Load(name); ok {
		return l.(*time.Location), nil
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid account timezone: %w", err)
	}
	locations.Store(name, l)
	return l, nil
}

// TrainingLoadInputs reads the Fitness evidence shared by the day and brief reads.
// includePrevious extends the lookback to compute a target from the preceding day's load.
func TrainingLoadInputs(ctx context.Context, st TrainingLoadStore, userID uuid.UUID, loc *time.Location, from, to string,
	includePrevious, ratingsOn bool, strainSex *string) (map[string]scoring.TrainingLoadDay, string, string, error) {
	// Stored days are valid dates. Step in UTC before turning the bounds into
	// local midnights, independent of the length of a local day.
	first, err := time.Parse(dayLayout, from)
	if err != nil {
		return nil, "", "", fmt.Errorf("training load first day: %w", err)
	}
	last, err := time.Parse(dayLayout, to)
	if err != nil {
		return nil, "", "", fmt.Errorf("training load last day: %w", err)
	}
	// Postgres has no year 0: the lookback of a row in year 1 starts at 0001-01-01.
	minDay := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	lookbackDays := 1 - scoring.TrainingLoadWindowDays
	if includePrevious {
		lookbackDays--
	}
	first = first.AddDate(0, 0, lookbackDays)
	if first.Before(minDay) {
		first = minDay
	}
	firstDay := first.Format(dayLayout)
	// The workout read is padded by a day on each side, so no timezone or DST
	// transition can cut off an edge date; the local date key decides below.
	start := time.Date(first.Year(), first.Month(), first.Day()-1, 0, 0, 0, 0, loc)
	end := time.Date(last.Year(), last.Month(), last.Day()+2, 0, 0, 0, 0, loc)
	// Through the day after the last row: its hr_workouts decides for a workout
	// of the last date that crosses midnight. Its load is not summed: the rows
	// below take only dates up to their own (TrainingLoadOn).
	stored, err := st.TrainingLoadDays(ctx, userID, firstDay, last.AddDate(0, 0, 1).Format(dayLayout))
	if err != nil {
		return nil, "", "", fmt.Errorf("read training load days: %w", err)
	}
	workouts, err := st.TrainingLoadWorkouts(ctx, userID, start, end)
	if err != nil {
		return nil, "", "", fmt.Errorf("read training load workouts: %w", err)
	}
	firstSession, err := st.FirstCompletedSessionStart(ctx, userID)
	if err != nil {
		return nil, "", "", fmt.Errorf("read first completed session: %w", err)
	}
	firstSessionDay := ""
	if firstSession != nil {
		firstSessionDay = firstSession.In(loc).Format(dayLayout)
	}
	inputs := make(map[string]scoring.TrainingLoadDay, len(stored))
	rolled := make([]scoring.HRCoverageDay, 0, len(stored))
	for _, d := range stored {
		if d.Day <= to {
			inputs[d.Day] = scoring.TrainingLoadDay{
				CardioTRIMP: d.TRIMP, HasHR: d.HRMin > 0, MuscularTRIMP: d.MuscularTRIMP,
			}
		}
		rolled = append(rolled, scoring.HRCoverageDay{Day: d.Day, TRIMP: d.TRIMP, Listed: d.HRListed, Workouts: d.HRWorkouts})
	}
	cov := scoring.NewHRCoverage(rolled)
	// The workouts whose load depends on their heart rate: the visible, non-Train
	// ones with an avg_hr (its stored load counts when no rollup integrated its
	// curve) and the rated ones without (the rating counts then). A Train
	// session's workout carries its load in the muscular part (its sets), so
	// neither adds cardio (D308).
	for _, workout := range workouts {
		if workout.SessionID != nil || workout.Source == model.SessionSource {
			continue
		}
		day := workout.Start.In(loc).Format(dayLayout)
		if day < firstDay || day > to {
			continue
		}
		rated := ratingsOn && workout.SessionRPE != nil && scoring.ValidWorkoutRPE(*workout.SessionRPE)
		if workout.AvgHR == nil && !rated {
			continue
		}
		// A workout counts on its local date whether or not the date has a score
		// row: a phone-only day is exactly the case the rating is for.
		input := inputs[day]
		if rated {
			input.HasRating = true
		}
		// No rollup integrated a curve for it: its load is the average-heart-rate
		// one scoring stored (null: not scored yet), or the rating's.
		if !cov.Covers(workout.Workout, loc) {
			switch {
			case workout.AvgHR != nil:
				if workout.TRIMP != nil {
					input.CardioTRIMP += *workout.TRIMP
				}
				input.HasHR = true
			case rated:
				input.RatedTRIMP += scoring.RatedWorkoutTRIMP(workout.End.Sub(workout.Start).Minutes(), *workout.SessionRPE, strainSex)
			}
		}
		inputs[day] = input
	}
	return inputs, firstDay, firstSessionDay, nil
}

// TargetRecovery returns the recovery source that can set a strain target.
func TargetRecovery(day model.DailyScore, checkins map[string]int) (int, string, bool) {
	if day.WearableNight && day.Recovery != nil {
		if ShortRecoveryHistory(day) {
			return 0, "", false
		}
		return *day.Recovery, model.RecoverySourceWearable, true
	}
	score, ok := checkins[day.Day]
	return score, model.RecoverySourceCheckin, ok
}

// ShortRecoveryHistory reports whether the wearable recovery baseline is still calibrating.
func ShortRecoveryHistory(day model.DailyScore) bool {
	return day.Calibrating && (day.CalibratingReason == nil || *day.CalibratingReason == model.CalibratingShortHistory)
}
