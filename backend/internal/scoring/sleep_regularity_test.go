package scoring

import (
	"testing"
	"time"
)

func TestSleepRegularityVectors(t *testing.T) {
	a := Night{-60, 420} // 23:00–07:00
	missing := Night{}
	repeat := func(n int, step int) []Night {
		out := make([]Night, n)
		for i := range out {
			out[i] = Night{a.Start + i*step, a.End + i*step}
		}
		return out
	}
	for _, test := range []struct {
		name   string
		nights []Night
		want   int // -1 means null
	}{
		{"identical", repeat(8, 0), 100},
		{"an hour later", repeat(8, 60), 83},
		{"half-up", repeat(8, 135), 63},
		{"alternating", []Night{{-120, 360}, {120, 600}, {-120, 360}, {120, 600}, {-120, 360}, {120, 600}, {-120, 360}, {120, 600}}, 33},
		{"disjoint", []Night{a, {600, 1080}, a, {600, 1080}, a, {600, 1080}, a, {600, 1080}}, 0},
		{"capped mismatch", []Night{a, a, a, a, missing, missing, {-960, 240}, {480, 960}}, 50},
		{"four pairs", repeat(5, 0), 100},
		{"three pairs", repeat(4, 0), -1},
		{"missing day breaks two pairs", []Night{a, a, a, missing, {600, 1080}, {600, 1080}, {660, 1140}, {660, 1140}}, 97},
		{"inverted day breaks two pairs", []Night{a, a, a, {420, -60}, {600, 1080}, {600, 1080}, {660, 1140}, {660, 1140}}, 97},
	} {
		t.Run(test.name, func(t *testing.T) {
			end := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
			nights := map[string]Night{}
			for i, n := range test.nights {
				if n != missing {
					nights[end.AddDate(0, 0, i+1-len(test.nights)).Format(time.DateOnly)] = n
				}
			}
			checkSleepValue(t, SleepRegularity(end.Format(time.DateOnly), nights), test.want)
		})
	}
}

func TestSocialJetlagVectors(t *testing.T) {
	for _, test := range []struct {
		name     string
		weekdays []int
		weekends []int
		want     int
	}{
		{"weekend later", []int{180, 180, 180, 180, 180}, []int{270, 270}, 90},
		{"across midnight", []int{-10, -10, -10, -10, -10}, []int{20, 20}, 30},
		{"weekend earlier", []int{360, 360, 360, 360, 360}, []int{270, 270}, 90},
		{"one weekend night", []int{180, 180, 180, 180, 180}, []int{270}, -1},
		{"four weekdays", []int{180, 180, 180, 180}, []int{270, 270}, -1},
		{"weekend has no mean", []int{180, 180, 180, 180, 180}, []int{0, 720}, -1},
		{"clock mean crosses midnight", []int{30, 30, 30, 30, 30}, []int{-20, 20}, 30},
	} {
		t.Run(test.name, func(t *testing.T) {
			const day = "2026-11-29" // Sunday, ending a full Mon–Sun test week.
			end, _ := time.Parse(time.DateOnly, day)
			nights := map[string]Night{}
			for offset := -6; offset <= 0; offset++ {
				d := end.AddDate(0, 0, offset)
				group := &test.weekdays
				if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
					group = &test.weekends
				}
				if len(*group) > 0 {
					mid := (*group)[0]
					*group = (*group)[1:]
					nights[d.Format(time.DateOnly)] = Night{mid - 240, mid + 240}
				}
			}
			nights["2026-11-01"] = Night{480, 960} // D − 28: outside the window.
			checkSleepValue(t, SocialJetlag(day, nights), test.want)
		})
	}
}

func TestSocialJetlagRetainsHalfMinuteMidpoints(t *testing.T) {
	const day = "2026-11-29"
	nights := map[string]Night{
		"2026-11-23": {-150, 330}, "2026-11-24": {-150, 330}, "2026-11-25": {-150, 330},
		"2026-11-26": {-150, 330}, "2026-11-27": {-150, 330},
		"2026-11-28": {-60, 419}, day: {-60, 419},
	}
	checkSleepValue(t, SocialJetlag(day, nights), 90)
}

func checkSleepValue(t *testing.T, got *int, want int) {
	t.Helper()
	if want == -1 {
		if got != nil {
			t.Errorf("got %d, want null", *got)
		}
	} else if got == nil || *got != want {
		if got == nil {
			t.Errorf("got null, want %d", want)
		} else {
			t.Errorf("got %d, want %d", *got, want)
		}
	}
}

func TestParseNightClock(t *testing.T) {
	got, ok := ParseNight("2026-10-25", "2026-10-24T23:00:51+02:00", "2026-10-25T07:00:08+01:00")
	if !ok || got != (Night{-60, 420}) {
		t.Errorf("DST night on the wall clock: %+v, %v", got, ok)
	}
	for _, end := range []string{"invalid", "2026-10-25T04:00:00", "2026-10-24T21:00:00+02:00", "2026-10-24T23:00:00+02:00"} {
		if _, ok := ParseNight("2026-10-25", "2026-10-24T23:00:00+02:00", end); ok {
			t.Errorf("accepted end %s", end)
		}
	}
}
