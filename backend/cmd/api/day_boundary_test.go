package main

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/scoring"
)

// dayBoundaryClocks pins the clock in the hour where the user's day and UTC's differ
// (main's CI went red at 23:08 UTC on 2026-11-28, already 2026-11-29 in Berlin), on
// both sides of UTC and in the DST weeks: Berlin changes on 2026-03-29 and
// 2026-10-25 at 01:00 UTC, Los Angeles on 2026-03-08 and 2026-11-01 at 10:00 and
// 09:00 UTC (D317). want is the user's local day of now; from is the local day of
// the instant 72 hours earlier (a merged record, as TestAdminMerge's sample), which
// for the rows marked "spans" lies on the other side of the clock change.
var dayBoundaryClocks = []struct {
	name, tz, now, want, from string
}{
	// East of UTC: the user's day starts before UTC's.
	{"Berlin winter, 22:59 UTC is 23:59 CET", "Europe/Berlin", "2026-11-28T22:59:00Z", "2026-11-28", "2026-11-25"},
	{"Berlin winter, 23:00 UTC is midnight CET", "Europe/Berlin", "2026-11-28T23:00:00Z", "2026-11-29", "2026-11-26"},
	{"Berlin winter, the CI run at 23:10 UTC", "Europe/Berlin", "2026-11-28T23:10:00Z", "2026-11-29", "2026-11-26"},
	{"Berlin summer, 21:59 UTC is 23:59 CEST", "Europe/Berlin", "2026-07-15T21:59:00Z", "2026-07-15", "2026-07-12"},
	{"Berlin summer, 22:10 UTC is 00:10 CEST", "Europe/Berlin", "2026-07-15T22:10:00Z", "2026-07-16", "2026-07-13"},
	{"Berlin spring forward, the night before, CET", "Europe/Berlin", "2026-03-28T23:10:00Z", "2026-03-29", "2026-03-26"},
	{"Berlin spring forward, that evening, CEST (spans: from is 23:10 CET)", "Europe/Berlin", "2026-03-29T22:10:00Z", "2026-03-30", "2026-03-26"},
	{"Berlin fall back, the night before, CEST", "Europe/Berlin", "2026-10-24T22:10:00Z", "2026-10-25", "2026-10-22"},
	{"Berlin fall back, that evening 22:30 UTC is 23:30 CET (spans: from is 00:30 CEST)", "Europe/Berlin", "2026-10-25T22:30:00Z", "2026-10-25", "2026-10-23"},
	{"Berlin fall back, that evening 23:10 UTC is 00:10 CET (spans)", "Europe/Berlin", "2026-10-25T23:10:00Z", "2026-10-26", "2026-10-23"},
	// West of UTC: UTC's day starts before the user's.
	{"Los Angeles winter, 00:10 UTC is 16:10 PST the day before", "America/Los_Angeles", "2026-11-29T00:10:00Z", "2026-11-28", "2026-11-25"},
	{"Los Angeles winter, 07:59 UTC is 23:59 PST", "America/Los_Angeles", "2026-11-29T07:59:00Z", "2026-11-28", "2026-11-25"},
	{"Los Angeles winter, 08:00 UTC is midnight PST", "America/Los_Angeles", "2026-11-29T08:00:00Z", "2026-11-29", "2026-11-26"},
	{"Los Angeles spring forward, 07:30 UTC is 23:30 PST", "America/Los_Angeles", "2026-03-08T07:30:00Z", "2026-03-07", "2026-03-04"},
	{"Los Angeles spring forward, 06:59 UTC next day is 23:59 PDT (spans: from is 22:59 PST)", "America/Los_Angeles", "2026-03-09T06:59:00Z", "2026-03-08", "2026-03-05"},
	{"Los Angeles fall back, 06:59 UTC is 23:59 PDT", "America/Los_Angeles", "2026-11-01T06:59:00Z", "2026-10-31", "2026-10-28"},
	{"Los Angeles fall back, 07:59 UTC next day is 23:59 PST (spans: from is 00:59 PDT)", "America/Los_Angeles", "2026-11-02T07:59:00Z", "2026-11-01", "2026-10-30"},
	// UTC itself: no gap.
	{"UTC, 23:59", "UTC", "2026-11-28T23:59:00Z", "2026-11-28", "2026-11-25"},
}

func TestTodayInAtTheDayBoundary(t *testing.T) {
	for _, c := range dayBoundaryClocks {
		t.Run(c.name, func(t *testing.T) {
			loc, now := boundaryClock(t, c.tz, c.now)
			got := todayIn(now, loc)
			if got.Format(dayLayout) != c.want || got.Location() != time.UTC || got.Hour() != 0 || got.Minute() != 0 {
				t.Fatalf("todayIn(%s in %s) = %s, want civil date %s in UTC", c.now, c.tz, got, c.want)
			}
		})
	}
}

// TestRescoreWindow: a merge rescores to's local days, from the first moved record
// to today, both in to's zone. TestAdminMerge failed when it expected the UTC day.
func TestRescoreWindow(t *testing.T) {
	for _, c := range dayBoundaryClocks {
		t.Run(c.name, func(t *testing.T) {
			loc, now := boundaryClock(t, c.tz, c.now)
			first := now.Add(-72 * time.Hour)
			if got, want := rescoreWindow(now, first, loc), (dayRange{From: c.from, To: c.want}); got != want {
				t.Fatalf("rescoreWindow(%s, 72 h earlier, %s) = %+v, want %+v", c.now, c.tz, got, want)
			}
		})
	}
	// A first record older than the window starts at the oldest day the scorer takes.
	loc, now := boundaryClock(t, "Europe/Berlin", "2026-11-28T23:10:00Z")
	old := rescoreWindow(now, now.AddDate(-3, 0, 0), loc)
	if want := todayIn(now, loc).AddDate(0, 0, -(scoring.MaxRangeDays - 1)).Format(dayLayout); old.From != want || old.To != "2026-11-29" {
		t.Fatalf("clamped window: %+v, want from %s", old, want)
	}
}

func boundaryClock(t *testing.T, tz, now string) (*time.Location, time.Time) {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, now)
	if err != nil {
		t.Fatal(err)
	}
	return loc, at
}
