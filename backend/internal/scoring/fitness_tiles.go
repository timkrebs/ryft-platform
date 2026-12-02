package scoring

import (
	"slices"
	"sort"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// Plausible readings (D307 leaves the range check to the readers, D311). A
// value outside is ignored as if it had not arrived: HealthKit's VO₂ max
// estimates lie around 15-90 ml/kg/min, a one-minute recovery drop around
// 5-80 bpm; the bounds leave room on both sides and drop only sensor or unit errors.
// Recovery takes 0 like ingest (D312 stores 0-120 bpm): a 0 bpm drop is a reading.
const (
	vo2MaxMin, vo2MaxMax = 10.0, 100.0 // ml/kg/min
	hrrMin, hrrMax       = 0.0, 120.0  // bpm
)

// VO2MaxBounds and HRRBounds are the plausible ranges (inclusive) for a reader that filters in SQL before the
// functions below see the readings: the day routes read only the newest plausible VO₂ max and the mean of the
// plausible recovery readings per day (Codex round 3 on #271). The functions apply the same bounds again.
func VO2MaxBounds() (lo, hi float64) { return vo2MaxMin, vo2MaxMax }

// HRRBounds is the plausible recovery range (inclusive), for the same readers as VO2MaxBounds.
func HRRBounds() (lo, hi float64) { return hrrMin, hrrMax }

// VO2MaxOn returns the latest reading in the 30 calendar days ending on day,
// and, if a reading arrived in the last 7 of them, its change from the value
// shown for day − 7: that day's own VO2MaxOn value, from whichever source, so
// the change is the difference of the two values the user saw (both rounded,
// as shown). Nil when nothing was shown for day − 7: weekAgoScored says whether
// day − 7 has a stored score (the tiles are attached to stored scores only, so
// a day without one published no value), and without it the change is nil
// whatever readings lie in that day's window.
func VO2MaxOn(day string, loc *time.Location, readings []model.Sample, weekAgoScored bool) (vo2, delta *float64) {
	// Local day starts resolved per date: a skipped midnight starts its day at 01:00 (D351).
	start, _, err := DayBoundsIn(day, loc)
	if err != nil {
		return nil, nil
	}
	latest := shownVO2Max(readings, start)
	if latest == nil {
		return nil, nil
	}
	vo2 = fitnessDecimal(latest.Value)
	weekAgo := scoringDayOffset(start, -7)
	if latest.Start.Before(scoringDayOffset(weekAgo, 1)) {
		return vo2, nil // no reading in the last 7 days: an older reading alone is not a change
	}
	if !weekAgoScored {
		return vo2, nil
	}
	if previous := shownVO2Max(readings, weekAgo); previous != nil {
		delta = fitnessDecimal(*vo2 - *fitnessDecimal(previous.Value))
	}
	return vo2, delta
}

// shownVO2Max is the reading the tile shows on the local day starting at
// start: the newest plausible one from the start of day − 29 to the start of
// day + 1.
func shownVO2Max(readings []model.Sample, start time.Time) *model.Sample {
	return latestVO2Max(readings, scoringDayOffset(start, -29), scoringDayOffset(start, 1))
}

// latestVO2Max is the newest plausible reading with start in [from, to).
func latestVO2Max(readings []model.Sample, from, to time.Time) *model.Sample {
	var latest *model.Sample
	for i := range readings {
		s := &readings[i]
		if s.Start.Before(from) || !s.Start.Before(to) || !(s.Value >= vo2MaxMin && s.Value <= vo2MaxMax) {
			continue
		}
		if latest == nil || s.Start.After(latest.Start) || (s.Start.Equal(latest.Start) && s.Value > latest.Value) {
			latest = s
		}
	}
	return latest
}

// HRRMean returns the mean of the plausible heart-rate recovery readings
// (hrrMin-hrrMax bpm) whose start falls on the local day: the sum divided by
// the count, rounded once (D349), as MeanSamplePerDay in PostgreSQL. The day is DayBoundsIn's, the window the
// day routes read with.
func HRRMean(day string, loc *time.Location, readings []model.Sample) *float64 {
	start, end, err := DayBoundsIn(day, loc)
	if err != nil {
		return nil
	}
	var sum float64
	var count int
	for _, s := range readings {
		// The negated range test also drops NaN.
		if s.Start.Before(start) || !s.Start.Before(end) || !(s.Value >= hrrMin && s.Value <= hrrMax) {
			continue
		}
		count++
		sum += s.Value
	}
	if count == 0 {
		return nil
	}
	return fitnessDecimal(sum / float64(count))
}

// fitnessDecimal rounds a (bounded, so finite) tile value to one decimal.
func fitnessDecimal(value float64) *float64 {
	value = round1(value)
	return &value
}

// ActiveMinutes counts the union of workout time and heart-rate time in zone 1
// or above, clipped to the day. Nil means neither input had enough data.
func ActiveMinutes(points []HRPoint, rhr, maxHR float64, workouts [][2]time.Time, dayStart, dayEnd time.Time) *int {
	if len(points) < 2 && len(workouts) == 0 {
		return nil
	}
	intervals := make([][2]time.Time, 0, len(workouts))
	add := func(start, end time.Time) {
		start, end = maxTime(start, dayStart), minTime(end, dayEnd)
		if end.After(start) {
			intervals = append(intervals, [2]time.Time{start, end})
		}
	}
	for _, w := range workouts {
		add(w[0], w[1])
	}
	if len(points) >= 2 && maxHR > rhr {
		points = slices.Clone(points)
		sort.Slice(points, func(i, j int) bool { return points[i].T.Before(points[j].T) })
		for i := 0; i+1 < len(points); i++ {
			dt, reserve := strainInterval(points[i], points[i+1], rhr, maxHR)
			if dt > 0 && hrrZone(reserve) >= 0 {
				add(points[i].T, points[i].T.Add(dt))
			}
		}
	}
	slices.SortFunc(intervals, func(a, b [2]time.Time) int { return a[0].Compare(b[0]) })
	var total time.Duration
	end := dayStart
	for _, w := range intervals {
		if w[1].After(end) {
			total += w[1].Sub(maxTime(w[0], end))
			end = w[1]
		}
	}
	minutes := roundInt(total.Minutes())
	return &minutes
}
