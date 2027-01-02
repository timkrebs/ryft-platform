package garmin

import (
	"strconv"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// Synthetic only: a night of hours at one point every cadence seconds per series, and segments stage intervals of
// 30 s each. Values are invented and constant.
func longNight(hours, cadence, resp, spo2, segments int) []byte {
	window := int64(hours) * 3600
	series := func(n int, v float64) map[string]float64 {
		m := map[string]float64{}
		for i := range n {
			m[strconv.FormatInt(int64(i*cadence)%window, 10)] = v
		}
		return m
	}
	var deep []map[string]int64
	for i := range segments {
		s := nightStart.Unix() + int64(i)*30
		deep = append(deep, map[string]int64{"startTimeInSeconds": s, "endTimeInSeconds": s + 30})
	}
	return item(connect.KindSleep, "durationInSeconds", window, "calendarDate", nightStart.Add(time.Duration(window)*time.Second).Format(time.DateOnly),
		"sleepLevelsMap", map[string]any{"deep": deep},
		"timeOffsetSleepRespiration", series(resp, 15), "timeOffsetSleepSpo2", series(spo2, 96))
}

func count(r connect.Records, typ string) int {
	n := 0
	for _, s := range r.Samples {
		if s.Type == typ {
			n++
		}
	}
	return n
}

// A: 8, 10 and 12 hours at 60 s with both switches on keep both series whole and every segment, even with the
// segments at their own bound.
func TestLongNightsKeepBothSeriesAndEverySegment(t *testing.T) {
	p := New(Config{SleepRespiration: true, SleepOxygen: true})
	for _, hours := range []int{8, 10, 12} {
		for _, segments := range []int{1, connect.MaxRows} {
			n := hours * 60
			r, err := p.ParseRecord(connect.KindSleep, longNight(hours, 60, n, n, segments))
			if err != nil {
				t.Fatalf("%d h: %v", hours, err)
			}
			if len(r.Sleep) != segments || count(r, model.SampleRespiratoryRate) != n || count(r, model.SampleSpO2) != n || r.Dropped != 0 {
				t.Fatalf("%d h, %d segments: kept %d segments, %d respiration, %d oxygen of %d, dropped %d", hours, segments, len(r.Sleep),
					count(r, model.SampleRespiratoryRate), count(r, model.SampleSpO2), n, r.Dropped)
			}
		}
	}
}

// A: a series over its own bound drops whole and alone; the segments and the other series stay. Exactly the bound
// is kept.
func TestOversizedSeriesDropsAlone(t *testing.T) {
	p := New(Config{SleepRespiration: true, SleepOxygen: true})
	over := connect.MaxSeriesRows + 1
	for _, tc := range []struct {
		name               string
		resp, spo2         int
		keptResp, keptSpO2 int
	}{
		{"respiration over", over, 600, 0, 600},
		{"oxygen over", 600, over, 600, 0},
		{"both at the bound", connect.MaxSeriesRows, connect.MaxSeriesRows, connect.MaxSeriesRows, connect.MaxSeriesRows},
	} {
		r, err := p.ParseRecord(connect.KindSleep, longNight(24, 1, tc.resp, tc.spo2, 3))
		if err != nil {
			t.Fatal(tc.name, err)
		}
		if len(r.Sleep) != 3 || count(r, model.SampleRespiratoryRate) != tc.keptResp || count(r, model.SampleSpO2) != tc.keptSpO2 ||
			r.Dropped != tc.resp+tc.spo2-tc.keptResp-tc.keptSpO2 {
			t.Fatalf("%s: segments %d respiration %d oxygen %d dropped %d", tc.name, len(r.Sleep), count(r, model.SampleRespiratoryRate), count(r, model.SampleSpO2), r.Dropped)
		}
	}
}
