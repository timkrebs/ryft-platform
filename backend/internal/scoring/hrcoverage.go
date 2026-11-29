package scoring

import (
	"bytes"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// HRCoveredWorkouts lists the workouts whose window the date's integrated
// heart-rate curve covers: at least two of day (the date's heart-rate samples
// after DedupSources, the slice Strain integrates) start inside the workout's
// window [Start, WorkoutWindowEnd). Two is where the curve begins: fewer and
// workoutLoad falls back to the workout's average heart rate, which the day's
// TRIMP does not hold. The training load adds that fallback, or a rating, only
// for a workout no score row lists (daily_scores.hr_workouts, D321), so it
// follows what each rollup integrated rather than a recount of the live
// samples.
//
// workouts may reach into the date from the day before; each date judges its
// own samples only, so a workout across midnight is covered by a date that
// holds two of its samples, not by one sample on each side. The result is
// sorted byte-wise (Postgres' uuid order), without repeats, and never nil: an
// empty list is a rollup that covers nothing, not "unknown".
func HRCoveredWorkouts(day []model.Sample, workouts []model.Workout) []uuid.UUID {
	out := []uuid.UUID{}
	for _, w := range workouts {
		end, n := WorkoutWindowEnd(w), 0
		for _, s := range day {
			if !s.Start.Before(w.Start) && s.Start.Before(end) {
				if n++; n >= 2 {
					break
				}
			}
		}
		if n >= 2 {
			out = append(out, w.ID)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(out)
}

// HRCoverageDay is what one stored score row says about the curves its trimp
// holds: Listed with its Workouts (daily_scores.hr_workouts), or, for a row
// rolled up before 0074 (NULL), only its TRIMP.
type HRCoverageDay struct {
	Day      string // local date, YYYY-MM-DD
	TRIMP    float64
	Listed   bool
	Workouts []uuid.UUID
}

// HRCoverage answers, for the training load, whether some stored row's trimp
// may hold a workout's heart-rate curve, in which case its fallback (the
// average-heart-rate load or the rating) must not be added on top (D321).
type HRCoverage struct {
	listed   map[uuid.UUID]bool
	unlisted map[string]bool // dates of pre-0074 rows with a positive trimp
}

// NewHRCoverage indexes the rows read.
func NewHRCoverage(days []HRCoverageDay) HRCoverage {
	c := HRCoverage{listed: map[uuid.UUID]bool{}, unlisted: map[string]bool{}}
	for _, d := range days {
		switch {
		case d.Listed:
			for _, id := range d.Workouts {
				c.listed[id] = true
			}
		case d.TRIMP > 0:
			c.unlisted[d.Day] = true
		}
	}
	return c
}

// Covers reports whether a row lists the workout, or whether a row from
// before 0074 with a positive trimp is on a local date (in loc) the workout's
// window touches. Such a row may hold the curve and says nothing about which,
// so it is taken to cover every workout it might: the fallback is withheld
// (the load can be short until the rescore, never counted twice). A pre-0074
// row with no trimp holds no curve's load and covers nothing, so a phone-only
// date keeps its ratings. A date without a row covers nothing.
func (c HRCoverage) Covers(w model.Workout, loc *time.Location) bool {
	if c.listed[w.ID] {
		return true
	}
	if len(c.unlisted) == 0 {
		return false
	}
	// The start's date, then each next date through the date of the window's
	// last instant (w.End: the window ends a microsecond after it).
	start := w.Start.In(loc)
	last := WorkoutWindowEnd(w).Add(-time.Microsecond).In(loc).Format(time.DateOnly)
	for i := 0; ; i++ {
		day := time.Date(start.Year(), start.Month(), start.Day()+i, 0, 0, 0, 0, loc).Format(time.DateOnly)
		if c.unlisted[day] {
			return true
		}
		if day >= last {
			return false
		}
	}
}
