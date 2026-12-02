package scoring

import (
	"time"

	"github.com/timkrebs/ryft/internal/localday"
)

// DayStartIn is the first instant of the civil date year-month-day in loc.
func DayStartIn(year int, month time.Month, day int, loc *time.Location) time.Time {
	return localday.DayStartIn(year, month, day, loc)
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

// localClockIn is the first instant at which loc's clock reads hour:00 on the civil date year-month-day or later
// (the date normalizes like time.Date). A clock time the zone skips resolves to the transition that skips it
// (America/Santiago's 2026-09-06 00:00 is 01:00 -03), a repeated one to its first occurrence (Europe/Berlin's
// 2026-10-25 02:00 is 02:00 +02); at hour 0 that is DayStartIn. The rule is monotonic in the clock time, so cutoffs
// built from consecutive clock times (the sleep windows, SCORING.md → Sleep) tile the timeline without a gap or an
// overlap (D351 item 10). Unlike localday.ClockIn it resolves a skipped or repeated hour at any time of day.
func localClockIn(year int, month time.Month, day, hour int, loc *time.Location) time.Time {
	t := time.Date(year, month, day, hour, 0, 0, 0, loc)
	want := time.Date(year, month, day, hour, 0, 0, 0, time.UTC)
	// A skipped clock time: time.Date answers before the transition (an hour early). A transition moves the clock
	// by hours, not days: two steps reach the time.
	for range 2 {
		if !wallClock(t).Before(want) {
			break
		}
		_, next := t.ZoneBounds()
		if next.IsZero() {
			break
		}
		t = next
	}
	// The clock time may already have been read under the offset before t's zone (a repeated hour): its first
	// occurrence, when that offset holds there.
	if start, _ := t.ZoneBounds(); !start.IsZero() {
		if before := start.Add(-time.Nanosecond); !wallClock(before).Before(want) {
			_, offset := before.Zone()
			earlier := time.Date(year, month, day, hour, 0, 0, 0, time.FixedZone("", offset))
			if _, o := earlier.In(loc).Zone(); earlier.Before(start) && o == offset {
				return earlier.In(loc)
			}
		}
	}
	return t
}

// wallClock is t's local clock reading as the same reading in UTC, for comparisons.
func wallClock(t time.Time) time.Time {
	y, m, d := t.Date()
	h, mi, s := t.Clock()
	return time.Date(y, m, d, h, mi, s, t.Nanosecond(), time.UTC)
}
