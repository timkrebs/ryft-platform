package scoring

import (
	"math"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// namesRyftAge defaults to the published policy list. Tests inject a naming policy.
var namesRyftAge = model.NamesRyftAge

// heartZoneGrant is the consent the day's two D334 keys may be computed under (D336's storage gate): the user's
// current one when its policy version names RYFT Age **and** the account has a birth year that makes it certainly 18
// in the day's calendar year (model.RyftAgeAdult: year(day) − birth_year ≥ 19); else nil, and the keys stay absent
// (never 0). Not tied to age.enabled or CONSENT_ENFORCE. The grant travels with the row (store.ScoreRow.HeartZoneGrant):
// UpsertDailyScore rechecks the grant and the birth year under lockApply, as active_min (D311).
func heartZoneGrant(u model.User, day time.Time) *model.Consent {
	if u.Consent == nil || !namesRyftAge(u.Consent.PolicyVersion) ||
		u.BirthYear == nil || !model.RyftAgeAdult(day.Year(), *u.BirthYear) {
		return nil
	}
	return u.Consent
}

// heartZoneMinutes uses the sorted, de-duplicated points that Strain uses (D334).
// hasHeartRate distinguishes a measured zero from a day without a usable interval or average (D339): a sample
// interval counts only under heartRateInterval, a workout average only when it is above 0. A 0 is a missing reading
// (an omitted value decodes as 0), never a measured low heart rate.
//
// The curve's spans (curveSpans) count in full. A workout's average counts, clipped to the day, only on the part of
// its window no span credits (uncredited), and not at all when its own samples describe it (ownCurve): the split
// workoutLoad stores and the training load sums (HRCoveredWorkouts, RFT-186 F3), so a minute is never counted from
// both.
func heartZoneMinutes(points []HRPoint, workouts []model.Workout, rhr, maxHR float64, dayStart, dayEnd time.Time, sleep SleepTotals) (zones, awake int, hasHeartRate bool) {
	type edge struct {
		at             time.Time
		weight, change int
	}
	spans := curveSpans(points)
	var edges []edge
	if maxHR > rhr {
		for _, w := range workouts {
			if w.AvgHR == nil || *w.AvgHR <= 0 || !w.End.After(dayStart) || !w.Start.Before(dayEnd) {
				continue
			}
			if ownCurve(points, w) {
				continue
			}
			weight := heartZoneWeight((*w.AvgHR - rhr) / (maxHR - rhr))
			for _, gap := range uncredited(spans, maxTime(w.Start, dayStart), minTime(w.End, dayEnd)) {
				edges = append(edges, edge{gap[0], weight, 1}, edge{gap[1], weight, -1})
			}
		}
	}
	slices.SortFunc(edges, func(a, b edge) int { return a.at.Compare(b.at) })
	var whole, awakeTime time.Duration
	var active [3]int
	for i, edge := range edges {
		if i > 0 && active[0]+active[1]+active[2] > 0 {
			dt := edge.at.Sub(edges[i-1].at)
			if active[2] > 0 {
				whole += 2 * dt
			} else if active[1] > 0 {
				whole += dt
			}
		}
		active[edge.weight] += edge.change
	}
	hasHeartRate = len(edges) > 0
	for _, s := range spans {
		dt := s.To.Sub(s.From)
		hasHeartRate = true
		if sleep.Start.IsZero() || s.From.Before(sleep.Start) || !s.From.Before(sleep.End) {
			awakeTime += dt
		}
		if maxHR <= rhr {
			continue
		}
		whole += time.Duration(heartZoneWeight(reserve(s.BPM, rhr, maxHR))) * dt
	}
	return int(math.Round(whole.Minutes())), int(math.Round(awakeTime.Minutes())), hasHeartRate
}

// heartRateInterval is the one rule for a usable sample interval [p, next) (D339): a reading above 0 and a positive
// duration. It decides the zones, the awake time, hasHeartRate and whether samples cover a workout.
func heartRateInterval(p, next HRPoint) bool { return p.BPM > 0 && next.T.After(p.T) }

func hasHeartRateInterval(points []HRPoint) bool {
	for i := 1; i < len(points); i++ {
		if heartRateInterval(points[i-1], points[i]) {
			return true
		}
	}
	return false
}

// hrSpan is the time the curve credits from one point, [From, To), at its BPM.
type hrSpan struct {
	From, To time.Time
	BPM      float64
}

// curveSpans is the time Strain integrates from one date's sorted points: from each point of a usable interval
// (heartRateInterval) to the next point, at most maxSampleGap (as strainInterval). The spans are sorted and do not
// overlap. The part of a workout's window its average stands in for is the part no span credits (RFT-186 F3): in
// the stored workout load (workoutLoad) and in the heart-zone minutes.
func curveSpans(points []HRPoint) []hrSpan { return curveSpansIn(points, nil) }

// curveSpansIn is curveSpans over points that may span several local dates in loc: an interval from one date to
// the next is not credited, as each date's rollup integrates its own samples only (D321). A nil loc is one date.
func curveSpansIn(points []HRPoint, loc *time.Location) []hrSpan {
	var out []hrSpan
	for i := 0; i+1 < len(points); i++ {
		if !heartRateInterval(points[i], points[i+1]) {
			continue
		}
		if loc != nil {
			y1, m1, d1 := points[i].T.In(loc).Date()
			y2, m2, d2 := points[i+1].T.In(loc).Date()
			if y1 != y2 || m1 != m2 || d1 != d2 {
				continue
			}
		}
		dt := min(points[i+1].T.Sub(points[i].T), maxSampleGap)
		out = append(out, hrSpan{From: points[i].T, To: points[i].T.Add(dt), BPM: points[i].BPM})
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

// uncredited is [from, to) without the spans, as sorted pieces of positive length.
func uncredited(spans []hrSpan, from, to time.Time) [][2]time.Time {
	var out [][2]time.Time
	at := from
	for _, s := range spans {
		if !s.To.After(at) {
			continue
		}
		if !s.From.Before(to) {
			break
		}
		if s.From.After(at) {
			out = append(out, [2]time.Time{at, s.From})
		}
		at = s.To
	}
	if to.After(at) {
		out = append(out, [2]time.Time{at, to})
	}
	return out
}

// reserve is a reading's heart-rate reserve, clamped to 0..1 (strainInterval's).
func reserve(bpm, rhr, maxHR float64) float64 { return clamp((bpm-rhr)/(maxHR-rhr), 0, 1) }

// ownCurve reports whether the points hold a usable interval that starts at or after w.Start and whose next
// point is before WorkoutWindowEnd(w): then the workout's own samples, not its average, describe it (D9). Two samples
// at one instant or zero readings are no curve, so they do not erase a valid average (D339).
func ownCurve(points []HRPoint, w model.Workout) bool {
	end := WorkoutWindowEnd(w)
	first := slices.IndexFunc(points, func(p HRPoint) bool { return !p.T.Before(w.Start) })
	if first < 0 {
		return false
	}
	for i := first; i+1 < len(points) && points[i+1].T.Before(end); i++ {
		if heartRateInterval(points[i], points[i+1]) {
			return true
		}
	}
	return false
}

func heartZoneWeight(hrr float64) int {
	switch {
	case hrr >= 0.60:
		return 2
	case hrr >= 0.40:
		return 1
	default:
		return 0
	}
}
