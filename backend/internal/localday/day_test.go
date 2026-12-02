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
	transition := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name         string
		loc          *time.Location
		d, h, minute int
		want         time.Time
	}{
		{"skipped midnight", santiago, 6, 0, 0, transition},
		{"inside the skipped hour", santiago, 6, 0, 30, transition},
		{"after the skipped hour", santiago, 6, 1, 30, time.Date(2026, 9, 6, 4, 30, 0, 0, time.UTC)},
		{"the evening before", santiago, 5, 23, 30, time.Date(2026, 9, 6, 3, 30, 0, 0, time.UTC)},
		{"a regular zone", berlin, 6, 0, 30, time.Date(2026, 9, 5, 22, 30, 0, 0, time.UTC)},
	} {
		if got := ClockIn(2026, 9, c.d, c.h, c.minute, c.loc); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got.UTC(), c.want)
		}
	}
	if got := DayStartIn(2026, 9, 6, santiago); !got.Equal(transition) {
		t.Errorf("DayStartIn skipped midnight = %v, want %v", got.UTC(), transition)
	}
}
