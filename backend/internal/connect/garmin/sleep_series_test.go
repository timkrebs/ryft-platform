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

// C, D472: no factor for oxygen. A series whose every value lies in (0,1] reads as a fraction and drops whole, so
// it is never stored as percent; respiration has no such rule. A percent series is kept; a series with both is kept
// by the 0 < v <= 100 rule (the shape is unconfirmed: D472 leaves it open).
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
		{"mixed", map[string]float64{"0": 0.97, "60": 95}, 2, 0},
	} {
		r, err := p.ParseRecord(connect.KindSleep, item(connect.KindSleep, "timeOffsetSleepSpo2", tc.spo2, "timeOffsetSleepRespiration", map[string]float64{"0": 0.5, "60": 1}))
		if err != nil || count(r, model.SampleSpO2) != tc.kept || r.Dropped != tc.dropped || count(r, model.SampleRespiratoryRate) != 2 {
			t.Fatalf("%s: oxygen %d dropped %d %v", tc.name, count(r, model.SampleSpO2), r.Dropped, err)
		}
		if !slices.Equal(r.Series, []string{model.SampleRespiratoryRate, model.SampleSpO2}) {
			t.Fatalf("%s: series %v", tc.name, r.Series)
		}
	}
}

// B: Series names exactly the types whose switch is on, present in the record or not.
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
		if err != nil || !slices.Equal(r.Series, tc.want) || len(r.Shapes) != 0 {
			t.Fatalf("%+v: series %v shapes %v", tc.cfg, r.Series, r.Shapes)
		}
	}
	if r := parse(t, connect.KindHRV, item(connect.KindHRV)); r.Series != nil {
		t.Fatal("hrv names a series")
	}
}

// D: a disabled, non-empty series is described, never read: its entry count, the median gap between its valid
// offsets and its unit class. An enabled, empty, null or malformed series has no shape.
func TestSleepSeriesShapeWhileOff(t *testing.T) {
	n := func(v string) json.RawMessage { return json.RawMessage(v) }
	for _, tc := range []struct {
		name   string
		points map[string]json.RawMessage
		want   connect.SeriesShape
	}{
		{"percent at 60 s", map[string]json.RawMessage{"0": n(`96`), "60": n(`95.5`), "120": n(`100`), "180": n(`97`)},
			connect.SeriesShape{PointsBucket: "<100", SpacingS: 60, UnitClass: connect.UnitPercent}},
		{"fraction, uneven", map[string]json.RawMessage{"0": n(`0.96`), "60": n(`1`), "180": n(`0.9`), "190": n(`0.91`)},
			connect.SeriesShape{PointsBucket: "<100", SpacingS: 60, UnitClass: connect.UnitFraction}},
		{"even gap count takes the lower middle", map[string]json.RawMessage{"0": n(`14`), "30": n(`14`), "90": n(`14`)},
			connect.SeriesShape{PointsBucket: "<100", SpacingS: 30, UnitClass: connect.UnitPercent}},
		{"one point", map[string]json.RawMessage{"0": n(`14`)}, connect.SeriesShape{PointsBucket: "<100", UnitClass: connect.UnitPercent}},
		{"bad keys count, not spaced", map[string]json.RawMessage{"0": n(`14`), "x": n(`14`), "01": n(`14`), "-5": n(`14`), "300": n(`14`), strconv.Itoa(nightLen): n(`14`)},
			connect.SeriesShape{PointsBucket: "<100", SpacingS: 300, UnitClass: connect.UnitPercent}},
		{"a string is other", map[string]json.RawMessage{"0": n(`96`), "60": n(`"96"`)}, connect.SeriesShape{PointsBucket: "<100", SpacingS: 60, UnitClass: connect.UnitOther}},
		{"over 100 is other", map[string]json.RawMessage{"0": n(`96`), "60": n(`101`)}, connect.SeriesShape{PointsBucket: "<100", SpacingS: 60, UnitClass: connect.UnitOther}},
		{"zero is other", map[string]json.RawMessage{"0": n(`0`), "60": n(`0.5`)}, connect.SeriesShape{PointsBucket: "<100", SpacingS: 60, UnitClass: connect.UnitOther}},
		{"null is other", map[string]json.RawMessage{"0": n(`null`)}, connect.SeriesShape{PointsBucket: "<100", UnitClass: connect.UnitOther}},
		{"over the bound still described", nil, connect.SeriesShape{PointsBucket: ">1440", SpacingS: 1, UnitClass: connect.UnitPercent}},
	} {
		if tc.points == nil {
			tc.points = map[string]json.RawMessage{}
			for i := range connect.MaxSeriesRows + 1 {
				tc.points[strconv.Itoa(i)] = n(`15`)
			}
		}
		raw := item(connect.KindSleep, "timeOffsetSleepRespiration", tc.points, "timeOffsetSleepSpo2", tc.points)
		for _, cfg := range []Config{{}, {SleepRespiration: true}, {SleepOxygen: true}} {
			r, err := New(cfg).ParseRecord(connect.KindSleep, raw)
			if err != nil {
				t.Fatal(err)
			}
			var want []connect.SeriesShape
			if !cfg.SleepRespiration {
				w := tc.want
				w.Series = "respiration"
				want = append(want, w)
			}
			if !cfg.SleepOxygen {
				w := tc.want
				w.Series = "spo2"
				want = append(want, w)
			}
			if !reflect.DeepEqual(r.Shapes, want) {
				t.Fatalf("%s %+v: %+v", tc.name, cfg, r.Shapes)
			}
			for _, s := range r.Samples {
				if cfg.SleepRespiration != (s.Type == model.SampleRespiratoryRate) {
					t.Fatalf("%s: a disabled series was read", tc.name)
				}
			}
		}
	}
	for _, empty := range []any{map[string]any{}, nil, []any{1}, "x"} {
		if r := parse(t, connect.KindSleep, item(connect.KindSleep, "timeOffsetSleepRespiration", empty, "timeOffsetSleepSpo2", empty)); len(r.Shapes) != 0 || r.Dropped != 0 {
			t.Fatalf("%v: shapes %v dropped %d", empty, r.Shapes, r.Dropped)
		}
	}
}
