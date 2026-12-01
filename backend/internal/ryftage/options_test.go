package ryftage

import (
	"math"
	"testing"
)

func TestWhatIfPins(t *testing.T) {
	for _, tc := range []struct {
		input                                  int
		current, unit, target, gain, perEffort float64
	}{
		{steps, 6000, 800, 6800, .488, .488},
		{sleep, 330, 15, 345, .401, .401},
		{sleep, 336, 18, 355, .507, .480},
		{zone, 150, 40, 190, .587, .587},
		{zone, 50, 30, 140, .367, .122},
		{steps, 8800, 900, 9000, .122, .549},
		{steps, 8900, 500, 0, 0, 0},
		{sleep, 570, 15, 555, .643, .643},
		{sleep, 450, 15, 0, 0, 0},
	} {
		got, ok := optionFor(tc.input, tc.current, tc.unit)
		if ok != (tc.gain != 0) || (ok && (got.target != tc.target || math.Abs(got.gain-tc.gain) > .005 ||
			math.Abs(got.gain/got.effort-tc.perEffort) > .005)) {
			t.Errorf("%+v: got %+v", tc, got)
		}
	}
	if got := spread([]float64{6000, 6000, 6000}, 500); got != 500 {
		t.Fatal(got)
	}
	if got := spread([]float64{50, 60, 70}, 30); got != 30 {
		t.Fatal(got)
	}

	days := func(count, min, minutes int) []Day {
		return []Day{{Steps: count, Night: &Night{Minutes: min}, ZoneMinutes: ptr(minutes), AllHR: 400},
			{Steps: count, Night: &Night{Minutes: min}, ZoneMinutes: ptr(minutes), AllHR: 400}}
	}
	blocks := [][]Day{days(5200, 315, 16), days(6000, 330, 21), days(6800, 345, 27)}
	counted := append(append(append([]Day{}, blocks[0]...), blocks[1]...), blocks[2]...)
	parts := components(summarize(counted), Profile{}, 36, nil)
	got := options(blocks, parts, 36)
	if len(got) != 3 || got[0].Input != "heart_zone_minutes" || got[1].Input != "steps" || got[2].Input != "sleep_duration" {
		t.Fatalf("unexpected order %+v", got)
	}
}
