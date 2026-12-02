package localday

import "time"

// DayStartIn is the first instant of the civil date year-month-day in loc (the date normalizes like
// time.Date). time.Date leaves a skipped local midnight unspecified and answers the instant an hour early,
// on the date before (America/Santiago springs forward at 00:00); the date then begins at the zone
// transition after it. A repeated midnight (America/Havana falls back at 01:00) begins at its first
// occurrence: that is what time.Date answers, and the check below keeps it so.
func DayStartIn(year int, month time.Month, day int, loc *time.Location) time.Time {
	t := time.Date(year, month, day, 0, 0, 0, 0, loc)
	want := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	// A transition moves the clock by hours, not days: two steps reach the date.
	for range 2 {
		if !civilDate(t).Before(want) {
			break
		}
		if _, next := t.ZoneBounds(); !next.IsZero() {
			t = next
		}
	}
	// The date may already have begun under the offset before t's zone (a repeated midnight).
	if start, _ := t.ZoneBounds(); !start.IsZero() {
		if before := start.Add(-time.Nanosecond); civilDate(before).Equal(want) {
			_, offset := before.Zone()
			if earlier := time.Date(year, month, day, 0, 0, 0, 0, time.FixedZone("", offset)); earlier.Before(start) {
				return earlier.In(loc)
			}
		}
	}
	return t
}

// ClockIn resolves a wall time on a civil date. Where the clock skips midnight, midnight and the times in the
// skipped hour resolve to the day's first instant (the transition). time.Date resolves those wall times either an
// hour early, on the date before (America/Santiago), or an hour late (Africa/Cairo: 00:30 becomes 01:30), so the
// requested wall time is compared with the wall clock at the day's first instant before time.Date is asked.
func ClockIn(year int, month time.Month, day, hour, minute int, loc *time.Location) time.Time {
	start := DayStartIn(year, month, day, loc)
	if sh, sm, _ := start.Clock(); hour*60+minute <= sh*60+sm {
		return start
	}
	return time.Date(year, month, day, hour, minute, 0, 0, loc)
}

// civilDate is t's local date as midnight UTC, for comparisons.
func civilDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
