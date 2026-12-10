package scoring

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/train"
)

// strengthDay is what a day's completed strength sessions add to it.
type strengthDay struct {
	movedWorkouts []store.MovedWorkout
	TRIMP         float64 // Σ muscular load
	Minutes       int
	VolumeKG      float64
	Sessions      int
	Week          map[string]any // details.strength_week: the 7 days ending on this day
}

// strength scores the strength sessions started on [dayStart, dayEnd), stores
// each session's load, attaches it to a workout (a matching HealthKit workout,
// or one scoring creates, D60) and releases attachments that no longer hold.
// It runs before the per-workout heart-rate pass, so a created workout is
// scored like any other.
func (e *Engine) strength(ctx context.Context, userID uuid.UUID, dayStart, dayEnd time.Time, grant *model.Consent) (strengthDay, error) {
	var out strengthDay
	sessions, err := e.st.CompletedSessionsStartedBetween(ctx, userID, dayStart, dayEnd)
	if err != nil {
		return out, err
	}
	exercises, err := e.exercisesOf(ctx, userID, sessions)
	if err != nil {
		return out, err
	}
	// HealthKit workouts that could overlap a session of this day, the visible
	// ones only: a session's load on a hidden cross-source duplicate would
	// vanish from the list. computeDay stored this day's duplicates just before.
	candidates, err := e.st.VisibleWorkoutsBetween(ctx, userID, dayStart.Add(-dupMargin), dayEnd.Add(dupMargin))
	if err != nil {
		return out, err
	}
	taken := map[uuid.UUID]bool{}
	// What each session was attached to before this pass: its rating follows it to the workout it gets now.
	previous := map[uuid.UUID]uuid.UUID{}
	atts := make([]store.SessionAttachment, 0, len(sessions))
	for _, s := range sessions {
		if s.WorkoutID != nil {
			previous[s.ID] = *s.WorkoutID
		}
		load, err := e.loadOf(ctx, userID, s, exercises)
		if err != nil {
			return out, err
		}
		end := SessionEnd(s)
		att := store.SessionAttachment{SessionID: s.ID, WorkoutID: train.SessionWorkoutID(userID, s.ID), Own: true,
			Start: s.StartedAt, End: end, TRIMP: load.TRIMP, Strain: load.Strain, VolumeKG: load.VolumeKG}
		if w := MatchWorkout(s, candidates, taken); w != nil {
			att.WorkoutID, att.Own = w.ID, false
			taken[w.ID] = true
		}
		atts = append(atts, att)
		out.TRIMP += load.TRIMP
		out.VolumeKG += load.VolumeKG
		out.Minutes += int(math.Round(end.Sub(s.StartedAt).Minutes()))
		out.Sessions++
	}
	// The attachments, the session pointers, the rating moves and the releases are one transaction, planned from
	// the mapping read above: a failure leaves nothing half done, and the retry starts from the same mapping.
	if out.movedWorkouts, err = e.st.ApplySessionPass(ctx, userID, grant, atts, previous); err != nil {
		return out, err
	}
	out.Week, err = e.strengthWeek(ctx, userID, scoringDayOffset(dayStart, -6), dayEnd)
	return out, err
}

// loadOf computes one session's load: e1RMs over the E1RMWindow up to its
// history's end, its own sets included (E1RMsAsOf, HistoryUntil), its body
// weight or the last one logged (else 75 kg).
func (e *Engine) loadOf(ctx context.Context, userID uuid.UUID, s model.Session, exercises map[uuid.UUID]model.Exercise) (SessionLoad, error) {
	bw, err := e.bodyweight(ctx, userID, s)
	if err != nil {
		return SessionLoad{}, err
	}
	var exIDs []uuid.UUID
	for _, se := range s.Exercises {
		exIDs = append(exIDs, se.ExerciseID)
	}
	until := HistoryUntil(s)
	// Only the window E1RMsAsOf reads (and the session's own sets): an imported
	// history of years is not loaded to be dropped again.
	sets, err := e.st.LoggedSetsSince(ctx, userID, exIDs, until.Add(-E1RMWindow), until, s.ID)
	if err != nil {
		return SessionLoad{}, err
	}
	return LoadOfSession(s, exercises, E1RMsAsOf(sets, exercises, bw, until, s.ID), bw), nil
}

// SessionLoadNow is LoadOfSession with the store lookups the api needs to
// answer POST /v1/sessions/{id}/complete the same way scoring will score it.
func (e *Engine) SessionLoadNow(ctx context.Context, userID uuid.UUID, s model.Session) (SessionLoad, error) {
	exercises, err := e.exercisesOf(ctx, userID, []model.Session{s})
	if err != nil {
		return SessionLoad{}, err
	}
	return e.loadOf(ctx, userID, s, exercises)
}

func (e *Engine) bodyweight(ctx context.Context, userID uuid.UUID, s model.Session) (float64, error) {
	if s.BodyweightKG != nil {
		return *s.BodyweightKG, nil
	}
	last, err := e.st.LastBodyweight(ctx, userID, s.StartedAt)
	if err != nil || last == nil {
		return DefaultBodyweightKG, err
	}
	return *last, nil
}

func (e *Engine) exercisesOf(ctx context.Context, userID uuid.UUID, sessions []model.Session) (map[uuid.UUID]model.Exercise, error) {
	var ids []uuid.UUID
	for _, s := range sessions {
		for _, se := range s.Exercises {
			ids = append(ids, se.ExerciseID)
		}
	}
	return e.st.VisibleExercises(ctx, userID, ids)
}

// strengthWeek is details.strength_week: strength minutes and volume per
// muscle (primary in full, secondary half) of the sessions started in [from, to).
func (e *Engine) strengthWeek(ctx context.Context, userID uuid.UUID, from, to time.Time) (map[string]any, error) {
	sessions, err := e.st.CompletedSessionsStartedBetween(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}
	exercises, err := e.exercisesOf(ctx, userID, sessions)
	if err != nil {
		return nil, err
	}
	minutes := 0
	byMuscle := map[string]float64{}
	for _, s := range sessions {
		minutes += int(math.Round(SessionEnd(s).Sub(s.StartedAt).Minutes()))
		bw, err := e.bodyweight(ctx, userID, s)
		if err != nil {
			return nil, err
		}
		// Volume needs no e1RM.
		for m, v := range LoadOfSession(s, exercises, nil, bw).ByMuscle {
			byMuscle[m] += v
		}
	}
	for m, v := range byMuscle {
		byMuscle[m] = math.Round(v)
	}
	return map[string]any{"minutes": minutes, "sessions": len(sessions), "volume_kg": byMuscle}, nil
}

// DayStrainSessions attaches the day's completed sessions to its DayStrain.
func DayStrainSessions(ds *model.DayStrain, sessions []model.SessionSummary) {
	if ds == nil {
		return
	}
	ds.Sessions = sessions
	if ds.Sessions == nil {
		ds.Sessions = []model.SessionSummary{}
	}
}

// strainOf is a workout's strain with an attached session's muscular load.
func strainOf(hr StrainResult, w model.Workout) float64 {
	if w.MuscularLoad == nil || *w.MuscularLoad <= 0 {
		return hr.Score
	}
	return StrainFromTRIMP(hr.TRIMP + *w.MuscularLoad)
}
