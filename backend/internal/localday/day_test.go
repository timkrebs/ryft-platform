package localday

import (
	"testing"
	"time"
)

// ClockIn is time.Date for every wall time that exists. On a date whose midnight is skipped (America/Santiago,
// 2026-09-06: 00:00 -04 jumps to 01:00 -03), midnight and the times in the skipped hour resolve to the day's first
// instant, the transition, instead of an hour early on the date before.
func TestClockIn(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	// Cairo springs forward at 00:00 on 2026-04-24 (+02 → +03), and time.Date resolves its skipped wall times an
	// hour late (00:30 → 01:30), not early as in Santiago (the architect's review of #308, finding 3).
	cairo, err := time.LoadLocation("Africa/Cairo")
	if err != nil {
		t.Fatal(err)
	}
	transition := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)
	cairoStart := time.Date(2026, 4, 23, 22, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name         string
		loc          *time.Location
		m            time.Month
		d, h, minute int
		want         time.Time
	}{
		{"skipped midnight", santiago, 9, 6, 0, 0, transition},
		{"inside the skipped hour", santiago, 9, 6, 0, 30, transition},
		{"after the skipped hour", santiago, 9, 6, 1, 30, time.Date(2026, 9, 6, 4, 30, 0, 0, time.UTC)},
		{"the evening before", santiago, 9, 5, 23, 30, time.Date(2026, 9, 6, 3, 30, 0, 0, time.UTC)},
		{"a regular zone", berlin, 9, 6, 0, 30, time.Date(2026, 9, 5, 22, 30, 0, 0, time.UTC)},
		{"Cairo: skipped midnight", cairo, 4, 24, 0, 0, cairoStart},
		{"Cairo: inside the skipped hour", cairo, 4, 24, 0, 30, cairoStart},
		{"Cairo: after the skipped hour", cairo, 4, 24, 1, 10, time.Date(2026, 4, 23, 22, 10, 0, 0, time.UTC)},
		{"Cairo: the evening before", cairo, 4, 23, 23, 30, time.Date(2026, 4, 23, 21, 30, 0, 0, time.UTC)},
	} {
		if got := ClockIn(2026, c.m, c.d, c.h, c.minute, c.loc); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got.UTC(), c.want)
		}
	}
	if got := DayStartIn(2026, 9, 6, santiago); !got.Equal(transition) {
		t.Errorf("DayStartIn skipped midnight = %v, want %v", got.UTC(), transition)
	}
	if got := DayStartIn(2026, 4, 24, cairo); !got.Equal(cairoStart) {
		t.Errorf("DayStartIn Cairo = %v, want %v", got.UTC(), cairoStart)
	}
}
