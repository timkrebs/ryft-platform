package scoring

import (
	"math"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
)

// namesRyftAge defaults to the published policy list. Tests inject a naming policy.
var namesRyftAge = model.NamesRyftAge

// heartZoneGrant is the consent the day's two D334 keys may be computed under (D336's storage gate): the user's
// current one when its policy version names RYFT Age **and** the account has a birth year that makes it certainly 18
// in the day's calendar year (model.RyftAgeAdult: year(day) − birth_year ≥ 19); else nil, and the keys stay absent
// (never 0). Not tied to age.enabled or CONSENT_ENFORCE. The grant travels with the row (store.ScoreRow.HeartZoneGrant):
// UpsertDailyScore rechecks the local window, grant and birth year under lockApply, as active_min (D311).
func heartZoneGrant(u model.User, day, today time.Time) *model.Consent {
	if !ryftage.WithinHeartZoneWindow(day, today) || u.Consent == nil || !namesRyftAge(u.Consent.PolicyVersion) ||
		u.BirthYear == nil || !model.RyftAgeAdult(day.Year(), *u.BirthYear) {
		return nil
	}
	return u.Consent
}

// heartZoneMinutes uses the sorted, de-duplicated points that Strain uses (D334).
// hasHeartRate distinguishes a measured zero from a day without a usable interval or average (D339): a sample
// interval counts only under heartRateInterval, a workout average only when it is above 0. A 0 is a missing reading
// (an omitted value decodes as 0), never a measured low heart rate.
func heartZoneMinutes(points []HRPoint, workouts []model.Workout, rhr, maxHR float64, dayStart, dayEnd time.Time, sleep SleepTotals) (zones, awake int, hasHeartRate bool) {
	type edge struct {
		at             time.Time
		weight, change int
	}
	var edges []edge
	if maxHR > rhr {
		for _, w := range workouts {
			if w.AvgHR == nil || *w.AvgHR <= 0 || !w.End.After(dayStart) || !w.Start.Before(dayEnd) {
				continue
			}
			if sampledWorkout(points, w) {
				continue
			}
			start, end := maxTime(w.Start, dayStart), minTime(w.End, dayEnd)
			if !end.After(start) {
				continue
			}
			weight := heartZoneWeight((*w.AvgHR - rhr) / (maxHR - rhr))
			edges = append(edges, edge{start, weight, 1}, edge{end, weight, -1})
		}
	}
	slices.SortFunc(edges, func(a, b edge) int { return a.at.Compare(b.at) })
	var whole, awakeTime time.Duration
	var active [3]int
	var averageSpans [][2]time.Time
	for i, edge := range edges {
		if i > 0 && active[0]+active[1]+active[2] > 0 {
			start := edges[i-1].at
			dt := edge.at.Sub(start)
			averageSpans = append(averageSpans, [2]time.Time{start, edge.at})
			if active[2] > 0 {
				whole += 2 * dt
			} else if active[1] > 0 {
				whole += dt
			}
		}
		active[edge.weight] += edge.change
	}
	hasHeartRate = len(edges) > 0
	for i, p := range points[:max(0, len(points)-1)] {
		if !heartRateInterval(p, points[i+1]) {
			continue
		}
		dt := min(points[i+1].T.Sub(p.T), maxSampleGap)
		hasHeartRate = true
		if sleep.Start.IsZero() || p.T.Before(sleep.Start) || !p.T.Before(sleep.End) {
			awakeTime += dt
		}
		if maxHR <= rhr {
			continue
		}
		// Subtract each intersection with the average-only spans, including workouts at weight zero.
		for len(averageSpans) > 0 && !averageSpans[0][1].After(p.T) {
			averageSpans = averageSpans[1:]
		}
		end := p.T.Add(dt)
		for _, span := range averageSpans {
			if !span[0].Before(end) {
				break
			}
			dt -= minTime(end, span[1]).Sub(maxTime(p.T, span[0]))
		}
		_, hrr := strainInterval(p, points[i+1], rhr, maxHR)
		whole += time.Duration(heartZoneWeight(hrr)) * dt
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

// sampledWorkout reports whether the points hold a usable interval that starts at or after w.Start and whose next
// point is before WorkoutWindowEnd(w): then the samples, not the workout's average, describe it. Two samples at one
// instant or zero readings are no coverage, so they do not erase a valid average (D339).
func sampledWorkout(points []HRPoint, w model.Workout) bool {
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
