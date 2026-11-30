package model

import "time"

// MaxOverlapSpan is how far after a workout's start active time still counts it: on a date whose local midnight is
// at most this long after the start. It equals scoring's activeLookback (dupMargin + dupLongest; a scoring test pins
// the two). Ingest checks only that a workout ends after it starts, so a malformed record can run for months;
// LocalDatesOverlapping enumerates dates only within this horizon (past it, the end date alone) so such a record
// queues a few rescores, not hundreds.
const MaxOverlapSpan = 48 * time.Hour

// LocalDatesOverlapping lists, in order, every local calendar date (YYYY-MM-DD in loc, nil is UTC) that the interval
// [start, end) overlaps. It is the set of days whose score can change when a workout or session over the interval is
// stored, moved or removed: active time counts the interval, clipped, on each of them (D311).
//
//   - The date of start is always in it, so an empty or inverted interval (end <= start) is that one date.
//   - An end exactly at local midnight does not add that date: [22:00, 24:00) is one date.
//   - Dates are stepped as calendar dates, not as 24 hours, so a 23-hour or 25-hour clock-change day is neither
//     skipped nor repeated: 23:30 on the day before a spring-forward day to 01:00 on the day after it is three dates.
//   - Within the horizon: a date other than start's is listed only when its local midnight is at most MaxOverlapSpan
//     after start (active time never counts the workout later than that). When the interval runs past the horizon,
//     the last date it overlaps is added too, so the date a long record ends on is still queued.
func LocalDatesOverlapping(start, end time.Time, loc *time.Location) []string {
	if loc == nil {
		loc = time.UTC
	}
	const layout = "2006-01-02"
	s := start.In(loc)
	y, m, d := s.Date()
	out := []string{s.Format(layout)}
	if !end.After(start) {
		return out
	}
	horizon := start.Add(MaxOverlapSpan)
	for i := 1; ; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, loc)
		if !day.Before(end) {
			return out // this date starts at or after the end: not overlapped
		}
		if day.After(horizon) {
			return append(out, lastOverlapped(end, loc).Format(layout))
		}
		out = append(out, day.Format(layout))
	}
}

// lastOverlapped is the last date [.., end) overlaps: end's date, or the day before when end is local midnight.
func lastOverlapped(end time.Time, loc *time.Location) time.Time {
	e := end.In(loc)
	y, m, d := e.Date()
	if midnight := time.Date(y, m, d, 0, 0, 0, 0, loc); midnight.Equal(end) {
		return time.Date(y, m, d-1, 12, 0, 0, 0, loc)
	}
	return time.Date(y, m, d, 12, 0, 0, 0, loc)
}
