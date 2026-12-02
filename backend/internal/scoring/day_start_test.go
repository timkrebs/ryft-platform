package scoring

import (
	"testing"
	"time"
)

// DayStartIn is the first instant of a civil date: a skipped local midnight resolves forward to the
// transition, a repeated one to its first occurrence, a regular one to itself.
func TestDayStartIn(t *testing.T) {
	utc := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }
	cases := []struct {
		tz    string
		year  int
		month time.Month
		day   int
		want  time.Time
		why   string
	}{
		// Santiago springs forward at local midnight: 2026-09-06 00:00 -04 does not exist, the date
		// begins at 01:00 -03 (04:00 UTC). time.Date alone answers 2026-09-05 23:00 -04, an hour early.
		{"America/Santiago", 2026, 9, 6, utc(2026, 9, 6, 4), "skipped midnight"},
		{"America/Santiago", 2026, 9, 5, utc(2026, 9, 5, 4), "the day before, at -04"},
		{"America/Santiago", 2026, 9, 7, utc(2026, 9, 7, 3), "the day after, at -03"},
		// It falls back from 2026-04-05 00:00 -03 to 04-04 23:00 -04: the 23:00 hour repeats, midnight once.
		{"America/Santiago", 2026, 4, 5, utc(2026, 4, 5, 4), "fall back before midnight"},
		// Berlin switches at 02:00 and 03:00: midnight is regular on both 23 h and 25 h days.
		{"Europe/Berlin", 2026, 3, 29, utc(2026, 3, 28, 23), "23 h day"},
		{"Europe/Berlin", 2026, 3, 30, utc(2026, 3, 29, 22), "after the 23 h day"},
		{"Europe/Berlin", 2026, 10, 25, utc(2026, 10, 24, 22), "25 h day"},
		{"Europe/Berlin", 2026, 10, 26, utc(2026, 10, 25, 23), "after the 25 h day"},
		// Havana falls back from 01:00 -04 to 00:00 -05: midnight happens twice, the date begins at the first.
		{"America/Havana", 2026, 11, 1, utc(2026, 11, 1, 4), "repeated midnight"},
		// A day number past the month's end normalizes like time.Date.
		{"America/Santiago", 2026, 9, 36, utc(2026, 10, 6, 3), "normalized date"},
	}
	for _, c := range cases {
		loc, err := time.LoadLocation(c.tz)
		if err != nil {
			t.Fatal(err)
		}
		got := DayStartIn(c.year, c.month, c.day, loc)
		if !got.Equal(c.want) {
			t.Errorf("%s %d-%02d-%02d (%s) = %v, want %v", c.tz, c.year, c.month, c.day, c.why, got.UTC(), c.want)
		}
		if got.Location() != loc {
			t.Errorf("%s %d-%02d-%02d: location %v, want %v", c.tz, c.year, c.month, c.day, got.Location(), loc)
		}
		// Nothing before it is on the date or later.
		wy, wm, wd := time.Date(c.year, c.month, c.day, 0, 0, 0, 0, time.UTC).Date()
		if y, m, d := got.Date(); y != wy || m != wm || d != wd {
			t.Errorf("%s: local date %d-%02d-%02d, want %d-%02d-%02d", c.why, y, m, d, wy, wm, wd)
		}
		if y, m, d := got.Add(-time.Nanosecond).Date(); time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Equal(time.Date(wy, wm, wd, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("%s: the instant before %v is already on the date", c.why, got)
		}
	}
}

// DayBoundsIn is the skipped-midnight day from the transition to the next midnight, and refuses a date that is not
// one (it was TestHRRMeanSkippedMidnight's guard before HRRMean went, D352).
func TestDayBoundsIn(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	start, end, err := DayBoundsIn("2026-09-06", loc)
	if err != nil || !start.Equal(time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)) || !end.Equal(time.Date(2026, 9, 7, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("2026-09-06 = [%v, %v) (%v), want [04:00Z, next day 03:00Z)", start.UTC(), end.UTC(), err)
	}
	if _, _, err := DayBoundsIn("2026-13-01", loc); err == nil {
		t.Error("DayBoundsIn accepted month 13")
	}
}
