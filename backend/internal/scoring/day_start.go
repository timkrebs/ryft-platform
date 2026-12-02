package scoring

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

// DayBoundsIn is the local date day ("2006-01-02") in loc as the half-open [start, end): DayStartIn of the date
// and of the next. A skipped midnight starts the day at the transition, not an hour early on the date before.
func DayBoundsIn(day string, loc *time.Location) (start, end time.Time, err error) {
	d, err := time.Parse(dayLayout, day)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return DayStartIn(d.Year(), d.Month(), d.Day(), loc), DayStartIn(d.Year(), d.Month(), d.Day()+1, loc), nil
}

// civilDate is t's local date as midnight UTC, for comparisons.
func civilDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
