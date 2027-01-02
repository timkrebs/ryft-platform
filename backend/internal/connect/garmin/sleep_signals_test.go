package garmin

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

func TestOptionalSleepSignals(t *testing.T) {
	raw := item(connect.KindSleep, "timeOffsetSleepRespiration", map[string]any{
		"0": 14.25, "60": 17, "-1": 12, "01": 5, "29401": 11, "11": 0, "13": nil, "17": "9"},
		"timeOffsetSleepSpo2", map[string]any{"42": 98, "99": 101})
	off := parse(t, connect.KindSleep, raw)
	if len(off.Samples) != 0 {
		t.Fatal("disabled parser retained signals")
	}
	p := New(Config{SleepRespiration: true, SleepOxygen: true})
	r, err := p.ParseRecord(connect.KindSleep, raw)
	if err != nil || len(r.Samples) != 3 || r.Dropped != 7 || !reflect.DeepEqual(r.Sleep, off.Sleep) {
		t.Fatal("unexpected mapping", len(r.Samples), r.Dropped, err)
	}
	for i, x := range r.Samples {
		if x.Start != at([]int64{0, 60, 42}[i]) || x.Start != x.End || x.Value != []float64{14.25, 17, 98}[i] || x.Type != []string{model.SampleRespiratoryRate, model.SampleRespiratoryRate, model.SampleSpO2}[i] {
			t.Fatal("sample mismatch")
		}
	}
	again, err := p.ParseRecord(connect.KindSleep, raw)
	if err != nil || !reflect.DeepEqual(r, again) {
		t.Fatal("non-repeatable record")
	}
	for _, cfg := range []Config{{SleepRespiration: true}, {SleepOxygen: true}} {
		r, err := New(cfg).ParseRecord(connect.KindSleep, raw)
		if err != nil || len(r.Samples) == 0 {
			t.Fatal("missing signal")
		}
		for _, x := range r.Samples {
			if cfg.SleepRespiration != (x.Type == model.SampleRespiratoryRate) {
				t.Fatal("disabled series leaked")
			}
		}
	}
}

func TestSleepSignalLimitPreservesStages(t *testing.T) {
	points := map[string]float64{}
	for i := range connect.MaxSeriesRows + 1 {
		points[strconv.Itoa(i)] = 18
	}
	raw := item(connect.KindSleep, "timeOffsetSleepRespiration", points, "timeOffsetSleepSpo2", []any{})
	r, err := New(Config{SleepRespiration: true, SleepOxygen: true}).ParseRecord(connect.KindSleep, raw)
	if err != nil || len(r.Sleep) != 1 || len(r.Samples) != 0 || r.Dropped != connect.MaxSeriesRows+2 {
		t.Fatal("oversized or malformed optional data displaced sleep", err)
	}
}
