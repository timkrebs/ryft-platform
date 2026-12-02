package ryftage_test

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
)

// TestMidpointIsSleepMidpointMinOnTheNoonAxis pins D333: a night's midpoint is scoring.SleepMidpointMin (whole
// minutes after local midnight, in the night's own offset) moved onto the noon-to-noon axis, (m + 720) mod 1440, so
// 23:50 and 00:10 lie 20 minutes apart (710 and 730), and a DST offset of the night is the one used.
func TestMidpointIsSleepMidpointMinOnTheNoonAxis(t *testing.T) {
	base := time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		start, end time.Duration
		offset     int
		want       float64
	}{
		{-4 * time.Hour, 3*time.Hour + 40*time.Minute, 0, 710},                // midpoint 23:50
		{-3*time.Hour - 40*time.Minute, 4 * time.Hour, 0, 730},                // 00:10
		{-time.Hour, 6 * time.Hour, 3600, 930},                                // 02:30 UTC at +01:00 = 03:30 local: 210 + 720
		{20 * time.Hour, 28 * time.Hour, -5 * 3600, 420},                      // 00:00 UTC at −05:00 = 19:00 local: (1140 + 720) mod 1440
		{-time.Hour, 6*time.Hour + 59*time.Second, 7200, 990},                 // 04:30:29.5 local → 270 whole minutes, as SleepMidpointMin
		{10 * time.Hour, 14 * time.Hour, 0, 0},                                // noon is the axis' start
		{10*time.Hour - 2*time.Minute, 14*time.Hour - 2*time.Minute, 0, 1438}, // 11:58
	} {
		start, end := base.Add(tc.start), base.Add(tc.end)
		n := ryftage.Night{Start: start, End: end, OffsetSec: tc.offset}
		want := float64((scoring.SleepMidpointMin(start, end, tc.offset) + 720) % 1440)
		if got := n.Midpoint(); got != want || got != tc.want {
			t.Errorf("%v–%v at %+d s: got %.0f, SleepMidpointMin gives %.0f, pinned %.0f", tc.start, tc.end, tc.offset, got, want, tc.want)
		}
	}
}
