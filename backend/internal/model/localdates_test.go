package model

import (
	"slices"
	"testing"
	"time"
)

func TestLocalDatesOverlapping(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	at := func(loc *time.Location, y int, m time.Month, d, h, min int) time.Time {
		return time.Date(y, m, d, h, min, 0, 0, loc)
	}
	cases := []struct {
		name       string
		loc        *time.Location
		start, end time.Time
		want       []string
	}{
		{"inside one day", berlin, at(berlin, 2026, 1, 12, 10, 0), at(berlin, 2026, 1, 12, 11, 0), []string{"2026-01-12"}},
		{"across midnight", berlin, at(berlin, 2026, 1, 12, 23, 20), at(berlin, 2026, 1, 13, 0, 40), []string{"2026-01-12", "2026-01-13"}},
		{"ending exactly at local midnight does not add that date", berlin,
			at(berlin, 2026, 1, 12, 22, 0), at(berlin, 2026, 1, 13, 0, 0), []string{"2026-01-12"}},
		{"one nanosecond past midnight adds it", berlin,
			at(berlin, 2026, 1, 12, 22, 0), at(berlin, 2026, 1, 13, 0, 0).Add(time.Nanosecond), []string{"2026-01-12", "2026-01-13"}},
		{"starting exactly at local midnight belongs to that date", berlin,
			at(berlin, 2026, 1, 13, 0, 0), at(berlin, 2026, 1, 13, 1, 0), []string{"2026-01-13"}},
		{"a whole local day, midnight to midnight", berlin,
			at(berlin, 2026, 1, 13, 0, 0), at(berlin, 2026, 1, 14, 0, 0), []string{"2026-01-13"}},
		{"zero length is its start date", berlin, at(berlin, 2026, 1, 12, 10, 0), at(berlin, 2026, 1, 12, 10, 0), []string{"2026-01-12"}},
		{"zero length at midnight is its start date", berlin, at(berlin, 2026, 1, 12, 0, 0), at(berlin, 2026, 1, 12, 0, 0), []string{"2026-01-12"}},
		{"end before start is the start date", berlin, at(berlin, 2026, 1, 12, 10, 0), at(berlin, 2026, 1, 11, 10, 0), []string{"2026-01-12"}},
		{"three days", berlin, at(berlin, 2026, 1, 12, 23, 0), at(berlin, 2026, 1, 14, 0, 30),
			[]string{"2026-01-12", "2026-01-13", "2026-01-14"}},
		{"across a month and a year", berlin, at(berlin, 2026, 12, 31, 23, 0), at(berlin, 2027, 1, 2, 1, 0),
			[]string{"2026-12-31", "2027-01-01", "2027-01-02"}},
		{"a leap day", berlin, at(berlin, 2028, 2, 28, 23, 0), at(berlin, 2028, 3, 1, 1, 0),
			[]string{"2028-02-28", "2028-02-29", "2028-03-01"}},
		// Europe/Berlin spring forward, 2026-03-29: a 23-hour day. 23:30 CET on the 28th to 01:00 CEST on the 30th
		// covers the whole short day; start + 24 h is 00:30 CEST on the 30th, so the 29th was the one date missed.
		{"spring forward: a workout covering the whole 23-hour day", berlin,
			at(berlin, 2026, 3, 28, 23, 30), at(berlin, 2026, 3, 30, 1, 0), []string{"2026-03-28", "2026-03-29", "2026-03-30"}},
		{"spring forward: ending at midnight after the short day", berlin,
			at(berlin, 2026, 3, 28, 23, 30), at(berlin, 2026, 3, 30, 0, 0), []string{"2026-03-28", "2026-03-29"}},
		{"spring forward: inside the short day", berlin, at(berlin, 2026, 3, 29, 1, 30), at(berlin, 2026, 3, 29, 3, 30),
			[]string{"2026-03-29"}},
		{"spring forward: the short day from midnight to midnight is one date", berlin,
			at(berlin, 2026, 3, 29, 0, 0), at(berlin, 2026, 3, 30, 0, 0), []string{"2026-03-29"}},
		// Europe/Berlin fall back, 2026-10-25: a 25-hour day.
		{"fall back: a workout covering the whole 25-hour day", berlin,
			at(berlin, 2026, 10, 24, 23, 30), at(berlin, 2026, 10, 26, 0, 30), []string{"2026-10-24", "2026-10-25", "2026-10-26"}},
		{"fall back: the long day from midnight to midnight is one date", berlin,
			at(berlin, 2026, 10, 25, 0, 0), at(berlin, 2026, 10, 26, 0, 0), []string{"2026-10-25"}},
		{"fall back: 24 h after 00:30 is still the same date", berlin,
			at(berlin, 2026, 10, 25, 0, 30), at(berlin, 2026, 10, 25, 0, 30).Add(24 * time.Hour), []string{"2026-10-25"}},
		{"fall back: 25 h after 00:30 reaches the next date", berlin,
			at(berlin, 2026, 10, 25, 0, 30), at(berlin, 2026, 10, 25, 0, 30).Add(25*time.Hour + time.Minute), []string{"2026-10-25", "2026-10-26"}},
		{"a zone without clock changes", tokyo, at(tokyo, 2026, 3, 28, 23, 30), at(tokyo, 2026, 3, 30, 1, 0),
			[]string{"2026-03-28", "2026-03-29", "2026-03-30"}},
		{"instants in another zone are read in loc", berlin,
			time.Date(2026, 1, 12, 22, 30, 0, 0, time.UTC), time.Date(2026, 1, 12, 23, 30, 0, 0, time.UTC), []string{"2026-01-12", "2026-01-13"}},
		{"nil loc is UTC", nil, time.Date(2026, 1, 12, 23, 30, 0, 0, time.UTC), time.Date(2026, 1, 13, 0, 30, 0, 0, time.UTC),
			[]string{"2026-01-12", "2026-01-13"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := LocalDatesOverlapping(c.start, c.end, c.loc); !slices.Equal(got, c.want) {
				t.Errorf("LocalDatesOverlapping = %v, want %v", got, c.want)
			}
		})
	}
}

// A malformed record (ingest only checks end > start) is enumerated only within MaxOverlapSpan of its start: a date
// whose local midnight is at most 48 h after the start, plus the start date; the last date the interval overlaps is
// kept, since that is the one a late record would otherwise lose.
func TestLocalDatesOverlappingIsBoundedByTheActiveTimeHorizon(t *testing.T) {
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC) // midnights: 01-02 at +12 h, 01-03 at +36 h, 01-04 at +60 h
	cases := []struct {
		name string
		end  time.Time
		want []string
	}{
		{"months long: the horizon dates and the end date", time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
			[]string{"2020-01-01", "2020-01-02", "2020-01-03", "2026-06-15"}},
		{"months long, ending at midnight: the last date it overlaps", time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC),
			[]string{"2020-01-01", "2020-01-02", "2020-01-03", "2026-06-15"}},
		{"ending inside the horizon: nothing added", time.Date(2020, 1, 3, 20, 0, 0, 0, time.UTC),
			[]string{"2020-01-01", "2020-01-02", "2020-01-03"}},
		{"just past the horizon: the day after is the end date", time.Date(2020, 1, 4, 1, 0, 0, 0, time.UTC),
			[]string{"2020-01-01", "2020-01-02", "2020-01-03", "2020-01-04"}},
	}
	for _, c := range cases {
		if got := LocalDatesOverlapping(start, c.end, time.UTC); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// A midnight exactly at start + 48 h is within the horizon.
	edge := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if got, want := LocalDatesOverlapping(edge, edge.AddDate(0, 0, 5), time.UTC),
		[]string{"2020-01-01", "2020-01-02", "2020-01-03", "2020-01-05"}; !slices.Equal(got, want) {
		t.Errorf("midnight at +48 h: %v, want %v", got, want)
	}
}
