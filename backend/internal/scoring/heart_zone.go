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
func heartZoneMinutes(points []HRPoint, workouts []model.Workout, rhr, maxHR float64, dayStart, dayEnd time.Time, sleep SleepTotals) (zones, awake int) {
	type edge struct {
		at             time.Time
		weight, change int
	}
	var averages []model.Workout
	var edges []edge
	if maxHR > rhr {
		for _, w := range workouts {
			if w.AvgHR == nil || !w.End.After(dayStart) || !w.Start.Before(dayEnd) {
				continue
			}
			first := slices.IndexFunc(points, func(p HRPoint) bool { return !p.T.Before(w.Start) })
			if first >= 0 && first+1 < len(points) && points[first+1].T.Before(WorkoutWindowEnd(w)) {
				continue
			}
			start, end := w.Start, w.End
			if start.Before(dayStart) {
				start = dayStart
			}
			if end.After(dayEnd) {
				end = dayEnd
			}
			if !end.After(start) {
				continue
			}
			averages = append(averages, w)
			weight := heartZoneWeight((*w.AvgHR - rhr) / (maxHR - rhr))
			edges = append(edges, edge{start, weight, 1}, edge{end, weight, -1})
		}
	}
	slices.SortFunc(edges, func(a, b edge) int { return a.at.Compare(b.at) })
	var whole, awakeTime time.Duration
	var active [3]int
	for i, edge := range edges {
		if i > 0 {
			dt := edge.at.Sub(edges[i-1].at)
			if active[2] > 0 {
				whole += 2 * dt
			} else if active[1] > 0 {
				whole += dt
			}
		}
		active[edge.weight] += edge.change
	}
	for i, p := range points[:max(0, len(points)-1)] {
		dt := min(points[i+1].T.Sub(p.T), maxSampleGap)
		if dt <= 0 {
			continue
		}
		if sleep.Start.IsZero() || p.T.Before(sleep.Start) || !p.T.Before(sleep.End) {
			awakeTime += dt
		}
		if maxHR <= rhr || slices.ContainsFunc(averages, func(w model.Workout) bool {
			return !p.T.Before(w.Start) && p.T.Before(WorkoutWindowEnd(w))
		}) {
			continue
		}
		_, hrr := strainInterval(p, points[i+1], rhr, maxHR)
		whole += time.Duration(heartZoneWeight(hrr)) * dt
	}
	return int(math.Round(whole.Minutes())), int(math.Round(awakeTime.Minutes()))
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
