package garmin

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// Synthetic values only (D471, D472).

// C: keys are canonical whole seconds since the UTC start inside [0, duration); values are positive finite numbers
// up to 100, fractions kept. Each case is one point of a respiration series next to one valid point.
func TestSleepSeriesBoundaries(t *testing.T) {
	last := strconv.Itoa(nightLen - 1)
	for _, tc := range []struct {
		name, key string
		value     json.RawMessage
		kept      bool
	}{
		{"zero offset", "0", json.RawMessage(`14`), true},
		{"last second", last, json.RawMessage(`14`), true},
		{"offset == duration", strconv.Itoa(nightLen), json.RawMessage(`14`), false},
		{"negative offset", "-60", json.RawMessage(`14`), false},
		{"minus zero", "-0", json.RawMessage(`14`), false},
		{"leading zero", "060", json.RawMessage(`14`), false},
		{"plus sign", "+60", json.RawMessage(`14`), false},
		{"fractional offset", "60.5", json.RawMessage(`14`), false},
		{"exponent offset", "6e1", json.RawMessage(`14`), false},
		{"spaced offset", " 60", json.RawMessage(`14`), false},
		{"word offset", "sixty", json.RawMessage(`14`), false},
		{"fractional value", "60", json.RawMessage(`14.75`), true},
		{"value 100", "60", json.RawMessage(`100`), true},
		{"value over 100", "60", json.RawMessage(`100.5`), false},
		{"value zero", "60", json.RawMessage(`0`), false},
		{"negative value", "60", json.RawMessage(`-3`), false},
		{"string value", "60", json.RawMessage(`"14"`), false},
		{"NaN string", "60", json.RawMessage(`"NaN"`), false},
		{"out of range", "60", json.RawMessage(`1e999`), false},
		{"null value", "60", json.RawMessage(`null`), false},
		{"boolean value", "60", json.RawMessage(`true`), false},
		{"object value", "60", json.RawMessage(`{"v":14}`), false},
	} {
		raw := item(connect.KindSleep, "timeOffsetSleepRespiration", map[string]json.RawMessage{"120": json.RawMessage(`16`), tc.key: tc.value})
		r, err := New(Config{SleepRespiration: true}).ParseRecord(connect.KindSleep, raw)
		want, dropped := 1, 1
		if tc.kept {
			want, dropped = 2, 0
		}
		if err != nil || len(r.Samples) != want || r.Dropped != dropped || len(r.Sleep) != 1 {
			t.Fatalf("%s: samples %d dropped %d %v", tc.name, len(r.Samples), r.Dropped, err)
		}
		for _, s := range r.Samples {
			if s.Unit != "breaths/min" || s.Type != model.SampleRespiratoryRate || s.Start != s.End || s.Start.Location() != time.UTC {
				t.Fatalf("%s: %s %s", tc.name, s.Type, s.Unit)
			}
		}
		// The key is seconds since the UTC start: the local offset (+01:00 in item) is never added.
		if tc.kept && tc.key == last && !r.Samples[1].Start.Equal(at(nightLen-1)) {
			t.Fatal("offset shifted")
		}
	}
}

// A fractional or mixed oxygen series must never be treated as percent or replace good samples.
func TestSpO2FractionSeriesIsRefused(t *testing.T) {
	p := New(Config{SleepRespiration: true, SleepOxygen: true})
	for _, tc := range []struct {
		name          string
		spo2          map[string]float64
		kept, dropped int
	}{
		{"fraction", map[string]float64{"0": 0.97, "60": 0.95, "120": 1}, 0, 3},
		{"fraction with a bad point", map[string]float64{"0": 0.97, "60": 0.95, "120": -1}, 0, 3},
		{"percent", map[string]float64{"0": 97, "60": 95.5, "120": 100}, 3, 0},
		{"mixed", map[string]float64{"0": 0.97, "60": 95}, 0, 2},
	} {
		r, err := p.ParseRecord(connect.KindSleep, item(connect.KindSleep, "timeOffsetSleepSpo2", tc.spo2, "timeOffsetSleepRespiration", map[string]float64{"0": 0.5, "60": 1}))
		if err != nil || count(r, model.SampleSpO2) != tc.kept || r.Dropped != tc.dropped || count(r, model.SampleRespiratoryRate) != 2 {
			t.Fatalf("%s: oxygen %d dropped %d %v", tc.name, count(r, model.SampleSpO2), r.Dropped, err)
		}
		want := []string{model.SampleRespiratoryRate}
		if tc.kept > 0 {
			want = append(want, model.SampleSpO2)
		}
		if !slices.Equal(r.Series, want) {
			t.Fatalf("%s: series %v", tc.name, r.Series)
		}
	}
}

// A valid correction may omit a series. A corrupt or oversized series is not an omission.
func TestInvalidSeriesCannotClearStoredPoints(t *testing.T) {
	large := make(map[string]int)
	for i := range connect.MaxSeriesRows + 1 {
		large[strconv.Itoa(i)] = 17
	}
	for _, data := range []any{large, []int{1}, map[string]int{"-1": 17}, map[string]int{"0": 0}} {
		r, err := New(Config{SleepRespiration: true, SleepOxygen: true}).ParseRecord(connect.KindSleep,
			item(connect.KindSleep, "timeOffsetSleepRespiration", data, "timeOffsetSleepSpo2", map[string]int{"60": 98}))
		if err != nil || !slices.Equal(r.Series, []string{model.SampleSpO2}) || len(r.Samples) != 1 || len(r.Sleep) != 1 {
			t.Fatal("invalid series would replace stored respiration or interfere with oxygen")
		}
	}
}

// An enabled, omitted series represents a correction.
func TestSleepSeriesNamesWhatWasRead(t *testing.T) {
	absent := item(connect.KindSleep)
	for _, tc := range []struct {
		cfg  Config
		want []string
	}{
		{Config{}, nil},
		{Config{SleepRespiration: true}, []string{model.SampleRespiratoryRate}},
		{Config{SleepOxygen: true}, []string{model.SampleSpO2}},
		{Config{SleepRespiration: true, SleepOxygen: true}, []string{model.SampleRespiratoryRate, model.SampleSpO2}},
	} {
		r, err := New(tc.cfg).ParseRecord(connect.KindSleep, absent)
		if err != nil || !slices.Equal(r.Series, tc.want) {
			t.Fatalf("%+v: series %v", tc.cfg, r.Series)
		}
	}
	if r := parse(t, connect.KindHRV, item(connect.KindHRV)); r.Series != nil {
		t.Fatal("hrv names a series")
	}
}

// A disabled series must be indistinguishable from an absent one, including metadata and counters.
func TestOffSleepSeriesIsOpaque(t *testing.T) {
	for _, cfg := range []Config{{}, {SleepRespiration: true}, {SleepOxygen: true}} {
		for _, data := range []any{map[string]any{"0": 97, "60": 95}, map[string]any{"0": "bad"}, []any{1}} {
			base := item(connect.KindSleep)
			with := item(connect.KindSleep, "timeOffsetSleepRespiration", data, "timeOffsetSleepSpo2", data)
			if cfg.SleepRespiration {
				base = item(connect.KindSleep, "timeOffsetSleepRespiration", data)
			}
			if cfg.SleepOxygen {
				base = item(connect.KindSleep, "timeOffsetSleepSpo2", data)
			}
			p := New(cfg)
			want, e := p.ParseRecord(connect.KindSleep, base)
			got, err := p.ParseRecord(connect.KindSleep, with)
			if e != nil || err != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("disabled series changed parsed record")
			}
		}
	}
}
