package scoring

import (
	"bytes"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// HRCoveredWorkouts lists the workouts whose own curve the date's integrated
// heart-rate curve holds: a usable interval from the date's source-selected and
// timestamp-deduplicated samples with both points inside [Start,
// WorkoutWindowEnd) (sampledWorkout). workoutLoad stores that curve as the
// workout's load, so the day's TRIMP already holds all of it. Every other
// workout's stored trimp is its average heart rate for only the part of its
// window the day's curve does not credit (curveSpansIn: a span crossing its
// start or end is the day's, RFT-186 F3), so the day's TRIMP holds none of it.
// The training load adds that trimp, or a rating, only for a workout no score
// row lists (daily_scores.hr_workouts, D321), so it follows what each rollup
// integrated rather than a recount of the live samples, and with that split
// each minute counts once: from the curve where the date's curve credits it,
// else from the average.
//
// workouts may reach into the date from the day before; each date judges its
// own samples only, so a workout across midnight is covered by a date that
// holds two of its samples, not by one sample on each side. The result is
// sorted byte-wise (Postgres' uuid order), without repeats, and never nil: an
// empty list is a rollup that covers nothing, not "unknown".
func HRCoveredWorkouts(day []model.Sample, workouts []model.Workout) []uuid.UUID {
	out := []uuid.UUID{}
	points := hrPoints(day)
	for _, w := range workouts {
		if sampledWorkout(points, w) {
			out = append(out, w.ID)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(out)
}

// HRCoverageDay is what one stored score row says about the curves its trimp
// holds: Listed with its Workouts (daily_scores.hr_workouts), or, for a row
// rolled up before 0075 (NULL), only its TRIMP.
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
	unlisted map[string]bool // dates of pre-0075 rows with a positive trimp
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
// before 0075 with a positive trimp is on a local date (in loc) the workout's
// window touches. Such a row may hold the curve and says nothing about which,
// so it is taken to cover every workout it might: the fallback is withheld
// (the load can be short until the rescore, never counted twice). A pre-0075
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

// hrSpan is the time the curve credits from one point, [From, To).
type hrSpan struct{ From, To time.Time }

// curveSpansIn is the time Strain integrates from sorted points that may span
// several local dates in loc: from each point of a usable interval
// (heartRateInterval) to the next point, at most maxSampleGap (as
// strainInterval). An interval from one date to the next is not credited, as
// each date's rollup integrates its own samples only (D321). The spans are
// sorted and do not overlap. workoutLoad charges an average-only workout's
// trimp for the part of its window no span credits (RFT-186 F3).
func curveSpansIn(points []HRPoint, loc *time.Location) []hrSpan {
	var out []hrSpan
	for i := 0; i+1 < len(points); i++ {
		if !heartRateInterval(points[i], points[i+1]) {
			continue
		}
		y1, m1, d1 := points[i].T.In(loc).Date()
		y2, m2, d2 := points[i+1].T.In(loc).Date()
		if y1 != y2 || m1 != m2 || d1 != d2 {
			continue
		}
		dt := min(points[i+1].T.Sub(points[i].T), maxSampleGap)
		out = append(out, hrSpan{From: points[i].T, To: points[i].T.Add(dt)})
	}
	return out
}

// credited is how much of [from, to) the spans cover.
func credited(spans []hrSpan, from, to time.Time) time.Duration {
	var d time.Duration
	for _, s := range spans {
		if lo, hi := maxTime(s.From, from), minTime(s.To, to); hi.After(lo) {
			d += hi.Sub(lo)
		}
	}
	return d
}
