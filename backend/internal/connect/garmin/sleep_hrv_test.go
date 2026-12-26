package garmin

// The sleep and HRV mapping against the outer structure the owner observed (D468). Every value and id here is
// invented. The inner shapes are assumptions, marked "Assumption (D468)" in provisional.go and push.go, to be
// confirmed against the owner's failed-*.json:
//
//	A1 hrvValues: keys are canonical decimal second offsets from startTimeInSeconds, values RMSSD in ms of a
//	   5-minute window; each is an instant sample at start+offset.
//	A2 lastNightAvg: the night's RMSSD mean in ms, one sample spanning start..start+duration.
//	A3 (confirmed by failed-sleep-1.json) sleepLevelsMap: level name -> array of {startTimeInSeconds,
//	endTimeInSeconds} (Unix UTC seconds);
//	   deep -> deep, light -> core, rem -> rem, awake -> awake; any other level is skipped and counted.
//	A4 validation: only ENHANCED_FINAL and AUTO_FINAL finalise; anything else, or none, is provisional.
//	A5 startTimeOffsetInSeconds: the night's local offset, |offset| <= 14 h, never added to an instant.
//	A6 sleepLevelsMap absent, null, empty or with no stage level: one in_bed segment over the window and no
//	   asleep stage. Stage intervals that all fail (malformed or outside the window) refuse the night (levels).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// 22:30 local (+01:00) on 23 Dec to 06:40 local on 24 Dec.
var nightStart = time.Date(2026, 12, 23, 21, 30, 0, 0, time.UTC)

const nightLen = 29400

const drop = "\x00drop"

// item is a new-shape summary with overrides; a value of drop removes the key. Raw JSON goes in as
// json.RawMessage.
func item(kind string, kv ...any) []byte {
	m := map[string]any{
		"userId": "user-1", "summaryId": "summary-1", "calendarDate": "2026-12-24",
		"startTimeInSeconds": nightStart.Unix(), "startTimeOffsetInSeconds": 3600, "durationInSeconds": nightLen,
	}
	if kind == connect.KindHRV {
		m["lastNightAvg"] = 41.5
	}
	for i := 0; i < len(kv); i += 2 {
		k := kv[i].(string)
		if kv[i+1] == drop {
			delete(m, k)
			continue
		}
		m[k] = kv[i+1]
	}
	raw, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return raw
}

// iv is an interval at second offsets from nightStart.
func iv(from, to int64) map[string]any {
	return map[string]any{"startTimeInSeconds": nightStart.Unix() + from, "endTimeInSeconds": nightStart.Unix() + to}
}

func parse(t *testing.T, kind string, raw []byte) connect.Records {
	t.Helper()
	r, err := New(Config{}).ParseRecord(kind, raw)
	if err != nil {
		t.Fatalf("%s refused: %s", kind, connect.ParseReason(err))
	}
	return r
}

func at(sec int64) time.Time { return nightStart.Add(time.Duration(sec) * time.Second) }

// Every fixture, including the owner's failed-hrv-*.json and failed-sleep-*.json once they arrive, maps for the
// kind its file name names.
func TestShapesDirectoryParses(t *testing.T) {
	files, err := filepath.Glob("testdata/shapes/*.json")
	if err != nil || len(files) < 6 {
		t.Fatal("fixtures missing")
	}
	for _, file := range files {
		name := strings.TrimPrefix(filepath.Base(file), "failed-")
		kind, _, _ := strings.Cut(name, "-")
		t.Run(filepath.Base(file), func(t *testing.T) {
			if !connect.KnownKind(kind) {
				t.Fatal("unknown kind in file name")
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			items, err := SplitPush(kind, fmt.Appendf(nil, `{"%s":[%s]}`, envelopes[kind], raw))
			if err != nil || len(items) != 1 || items[0].Kind != kind {
				t.Fatal("header")
			}
			parse(t, kind, items[0].Payload)
		})
	}
}

// Core fields of the window reject with a bounded code; errors.Is stays ErrBadRecord.
func TestNightCoreFieldsReject(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	cases := []struct {
		code string
		kv   []any
	}{
		{"start", []any{"startTimeInSeconds", drop}},
		{"start", []any{"startTimeInSeconds", raw("1766525400.5")}},
		{"start", []any{"startTimeInSeconds", raw("1.7665254e9")}},
		{"start", []any{"startTimeInSeconds", "1766525400"}},
		{"start", []any{"startTimeInSeconds", -5}},
		{"start", []any{"startTimeInSeconds", 0}},
		{"start", []any{"startTimeInSeconds", int64(253402300800)}},
		{"duration", []any{"durationInSeconds", drop}},
		{"duration", []any{"durationInSeconds", 0}},
		{"duration", []any{"durationInSeconds", -1}},
		{"duration", []any{"durationInSeconds", raw("1.5")}},
		{"duration", []any{"durationInSeconds", int64(connect.MaxSpan/time.Second) + 1}},
		{"duration", []any{"startTimeInSeconds", int64(253402300799 - 10), "durationInSeconds", 100}},
		{"offset", []any{"startTimeOffsetInSeconds", drop}},
		{"offset", []any{"startTimeOffsetInSeconds", 50401}},
		{"offset", []any{"startTimeOffsetInSeconds", -50401}},
		{"offset", []any{"startTimeOffsetInSeconds", raw("3600.5")}},
		{"offset", []any{"startTimeOffsetInSeconds", "3600"}},
		{"offset", []any{"startTimeOffsetInSeconds", raw("-0")}},
		{"duration", []any{"durationInSeconds", raw("-0")}},
		{"day", []any{"calendarDate", drop}},
		{"day", []any{"calendarDate", "2026-12-4"}},
		{"day", []any{"calendarDate", "24.12.2026"}},
		{"day", []any{"calendarDate", "2026-13-01"}},
		{"day", []any{"calendarDate", 20261224}},
		{"day", []any{"calendarDate", "2026-12-26"}},
		{"day", []any{"calendarDate", "2026-12-22"}},
	}
	for _, kind := range []string{connect.KindSleep, connect.KindHRV} {
		for i, tc := range cases {
			_, err := New(Config{}).ParseRecord(kind, item(kind, tc.kv...))
			if !errors.Is(err, connect.ErrBadRecord) || connect.ParseReason(err) != tc.code {
				t.Errorf("%s case %d: got %q, want %q", kind, i, connect.ParseReason(err), tc.code)
			}
		}
		// The edges pass: a day either side, the longest span, the widest offset.
		for _, kv := range [][]any{{"calendarDate", "2026-12-23"}, {"calendarDate", "2026-12-25"},
			{"durationInSeconds", int64(connect.MaxSpan / time.Second)}, {"startTimeOffsetInSeconds", 50400}, {"startTimeOffsetInSeconds", -36000}} {
			parse(t, kind, item(kind, kv...))
		}
	}
}

// Instants are UTC and never shifted by the offset; the offset and the wake day are carried as given.
func TestNightWakeDayAndOffsets(t *testing.T) {
	check := func(t *testing.T, r connect.Records, start time.Time, d int64, off int32, day string) {
		t.Helper()
		end := start.Add(time.Duration(d) * time.Second)
		if r.Offset != off || r.Day != day {
			t.Fatalf("offset %d day %s", r.Offset, r.Day)
		}
		for _, s := range r.Sleep {
			if s.Start.Location() != time.UTC || s.Start.Before(start) || s.End.After(end) {
				t.Fatal("sleep instant shifted")
			}
		}
		if len(r.Samples) > 0 && (!r.Samples[0].Start.Equal(start) || !r.Samples[0].End.Equal(end) || r.Samples[0].Start.Location() != time.UTC) {
			t.Fatal("hrv instant shifted")
		}
	}
	night := func(kind string, start time.Time, d int64, off int, day string) []byte {
		return item(kind, "startTimeInSeconds", start.Unix(), "durationInSeconds", d, "startTimeOffsetInSeconds", off, "calendarDate", day,
			"sleepLevelsMap", map[string]any{"deep": []any{map[string]any{"startTimeInSeconds": start.Unix() + 600, "endTimeInSeconds": start.Unix() + 1200}}},
			"hrvValues", map[string]any{"600": 40})
	}
	for _, kind := range []string{connect.KindSleep, connect.KindHRV} {
		t.Run(kind+"/across midnight", func(t *testing.T) {
			// 22:30 local to 06:40 local the next day; the wake day is the end's local date.
			r := parse(t, kind, night(kind, nightStart, nightLen, 3600, "2026-12-24"))
			check(t, r, nightStart, nightLen, 3600, "2026-12-24")
			if kind == connect.KindSleep && (!r.Sleep[0].Start.Equal(at(600)) || !r.Sleep[0].End.Equal(at(1200))) {
				t.Fatal("interval moved")
			}
		})
		// Europe/Berlin: summer time starts 2026-03-29 01:00 UTC and ends 2026-10-25 01:00 UTC. Either offset
		// around the change gives the same instants.
		for _, dst := range []struct {
			name  string
			start time.Time
			d     int64
			day   string
		}{
			{"spring", time.Date(2026, 3, 28, 21, 0, 0, 0, time.UTC), 28800, "2026-03-29"},
			{"autumn", time.Date(2026, 10, 24, 20, 30, 0, 0, time.UTC), 32400, "2026-10-25"},
		} {
			t.Run(kind+"/dst "+dst.name, func(t *testing.T) {
				var first connect.Records
				for i, off := range []int{3600, 7200} {
					r := parse(t, kind, night(kind, dst.start, dst.d, off, dst.day))
					check(t, r, dst.start, dst.d, int32(off), dst.day)
					r.Offset = 0
					if i == 0 {
						first = r
					} else if !reflect.DeepEqual(first, r) {
						t.Fatal("the offset moved an instant")
					}
				}
			})
		}
		t.Run(kind+"/travel", func(t *testing.T) {
			// +09:00 while away: 22:30 local is 13:30 UTC. The mapping has no profile zone to consult.
			start := time.Date(2026, 12, 23, 13, 30, 0, 0, time.UTC)
			check(t, parse(t, kind, night(kind, start, nightLen, 32400, "2026-12-24")), start, nightLen, 32400, "2026-12-24")
		})
		t.Run(kind+"/offset never added twice", func(t *testing.T) {
			// Instants that already read like local wall time (22:30 as UTC) stay exactly as delivered.
			start := time.Date(2026, 12, 23, 22, 30, 0, 0, time.UTC)
			a := parse(t, kind, night(kind, start, nightLen, 3600, "2026-12-24"))
			b := parse(t, kind, night(kind, start, nightLen, 0, "2026-12-24"))
			check(t, a, start, nightLen, 3600, "2026-12-24")
			a.Offset = 0
			if !reflect.DeepEqual(a, b) {
				t.Fatal("offset applied to an instant")
			}
		})
	}
}

func TestSleepIntervals(t *testing.T) {
	broken := map[string]any{"startTimeInSeconds": json.RawMessage("1.5"), "endTimeInSeconds": nightStart.Unix() + 10}
	r := parse(t, connect.KindSleep, item(connect.KindSleep,
		"deepSleepDurationInSeconds", 99999, "lightSleepDurationInSeconds", 99999, "remSleepInSeconds", 99999, "awakeDurationInSeconds", 99999,
		"totalNapDurationInSeconds", 7200, "unmeasurableSleepInSeconds", 3600,
		// deep: a duplicate and a contained one; light: clipped, outside, before the window, broken times;
		// rem: empty and reversed; unmeasurable is no stage.
		"sleepLevelsMap", map[string]any{
			"deep":         []any{iv(1000, 2000), iv(1000, 2000), iv(1500, 1800)},
			"light":        []any{iv(0, 1200), iv(29000, 30000), iv(30000, 31000), iv(-600, -100), broken},
			"rem":          []any{iv(3000, 4000), iv(5000, 5000), iv(6000, 5500)},
			"awake":        []any{iv(4000, 4300)},
			"unmeasurable": []any{iv(7000, 8000)},
		}))
	// deep is trimmed to start at light's end; the gap before rem stays a gap; the late light is clipped.
	want := []model.SleepSegment{
		{Start: at(0), End: at(1200), Stage: model.SleepCore},
		{Start: at(1200), End: at(2000), Stage: model.SleepDeep},
		{Start: at(3000), End: at(4000), Stage: model.SleepREM},
		{Start: at(4000), End: at(4300), Stage: model.SleepAwake},
		{Start: at(29000), End: at(nightLen), Stage: model.SleepCore},
	}
	if !reflect.DeepEqual(r.Sleep, want) || r.Dropped != 8 || r.UnknownFields != 0 {
		t.Fatalf("segments %+v dropped %d", r.Sleep, r.Dropped)
	}
	t.Run("array order does not change the night", func(t *testing.T) {
		levels := map[string]any{"light": []any{iv(3000, 4000), iv(0, 1000)}, "deep": []any{iv(1000, 3000)}}
		a := parse(t, connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", levels))
		levels["light"] = []any{iv(0, 1000), iv(3000, 4000)}
		b := parse(t, connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", levels))
		if !reflect.DeepEqual(a, b) || len(a.Sleep) != 3 || !a.Sleep[1].Start.Equal(at(1000)) {
			t.Fatal("order changed the night")
		}
	})
	t.Run("contained interval: the earlier stage wins", func(t *testing.T) {
		r := parse(t, connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", map[string]any{"light": []any{iv(0, 100)}, "deep": []any{iv(10, 20)}}))
		if !reflect.DeepEqual(r.Sleep, []model.SleepSegment{{Start: at(0), End: at(100), Stage: model.SleepCore}}) || r.Dropped != 1 {
			t.Fatalf("%+v dropped %d", r.Sleep, r.Dropped)
		}
	})
	t.Run("time in bed without stage levels", func(t *testing.T) {
		for _, levels := range []any{drop, nil, map[string]any{}, map[string]any{"unmeasurable": []any{iv(0, 100)}}, map[string]any{"rem": []any{}}, map[string]any{"deep": nil}} {
			r := parse(t, connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", levels, "deepSleepDurationInSeconds", 3600))
			if len(r.Sleep) != 1 || r.Sleep[0] != (model.SleepSegment{Start: at(0), End: at(nightLen), Stage: model.SleepInBed}) {
				t.Fatalf("%v: %+v", levels, r.Sleep)
			}
		}
	})
	t.Run("elements that are no object are dropped", func(t *testing.T) {
		r := parse(t, connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", map[string]any{"deep": []any{nil, 1, "x", map[string]any{}, iv(0, 100)}}))
		if len(r.Sleep) != 1 || r.Sleep[0].Stage != model.SleepDeep || r.Dropped != 4 {
			t.Fatalf("%+v dropped %d", r.Sleep, r.Dropped)
		}
	})
	t.Run("broken structure or no usable stage interval", func(t *testing.T) {
		for _, levels := range []any{
			[]any{}, "deep", 5, map[string]any{"deep": map[string]any{}}, map[string]any{"rem": "x"},
			// All outside the window; all malformed; only a non-stage level survives.
			map[string]any{"deep": []any{iv(40000, 41000)}, "light": []any{iv(-900, -1)}},
			map[string]any{"deep": []any{nil, 1, "x", map[string]any{}}, "rem": []any{iv(50, 50)}},
			map[string]any{"deep": []any{iv(40000, 41000)}, "unmeasurable": []any{iv(0, 100)}},
		} {
			if _, err := New(Config{}).ParseRecord(connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", levels)); connect.ParseReason(err) != "levels" {
				t.Errorf("%v: %v", levels, err)
			}
		}
	})
	t.Run("size", func(t *testing.T) {
		many := func(n int) []any {
			out := make([]any, n)
			for i := range out {
				out[i] = iv(int64(i)*10, int64(i)*10+5)
			}
			return out
		}
		if r := parse(t, connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", map[string]any{"deep": many(connect.MaxRows)})); len(r.Sleep) != connect.MaxRows {
			t.Fatal("limit")
		}
		_, err := New(Config{}).ParseRecord(connect.KindSleep, item(connect.KindSleep, "sleepLevelsMap", map[string]any{"deep": many(connect.MaxRows - 1), "rem": many(2)}))
		if !errors.Is(err, connect.ErrBadRecord) || connect.ParseReason(err) != "size" {
			t.Fatal("over the row limit")
		}
	})
}

func TestSleepValidation(t *testing.T) {
	for v, want := range map[any]string{
		"ENHANCED_FINAL": model.RecordFinal, "AUTO_FINAL": model.RecordFinal,
		"ENHANCED_TENTATIVE": model.RecordProvisional, "AUTO_TENTATIVE": model.RecordProvisional, "FINAL": model.RecordProvisional,
		"enhanced_final": model.RecordProvisional, "": model.RecordProvisional, "SOMETHING_NEW": model.RecordProvisional,
		drop: model.RecordProvisional, nil: model.RecordProvisional, 7: model.RecordProvisional,
	} {
		if r := parse(t, connect.KindSleep, item(connect.KindSleep, "validation", v)); r.NightState != want {
			t.Errorf("%v: %s", v, r.NightState)
		}
	}
}

func TestHRVMapping(t *testing.T) {
	for _, avg := range []any{drop, nil, 0, -1, "41.5", map[string]any{}} {
		if _, err := New(Config{}).ParseRecord(connect.KindHRV, item(connect.KindHRV, "lastNightAvg", avg)); !errors.Is(err, connect.ErrBadRecord) || connect.ParseReason(err) != "average" {
			t.Errorf("average %v accepted", avg)
		}
	}
	// Four points are kept; the rest have a non-canonical key, an offset outside the window or no positive value.
	r := parse(t, connect.KindHRV, item(connect.KindHRV, "lastNight5MinHigh", 77.25, "hrvValues", map[string]any{
		"0": 30, "300": 31, "1500": 1.5, "29400": 34,
		"00": 32, "-300": 33, "+300": 33, "29401": 35, "600": 0, "900": -1, "1200": "36", "abc": 3, "1800": nil,
	}))
	if r.Dropped != 9 || len(r.Samples) != 5 || r.Samples[0] != (model.Sample{Type: model.SampleHRVRMSSD, Start: at(0), End: at(nightLen), Value: 41.5, Unit: "ms"}) {
		t.Fatalf("dropped %d samples %d", r.Dropped, len(r.Samples))
	}
	for i, want := range []struct {
		off int64
		v   float64
	}{{0, 30}, {300, 31}, {1500, 1.5}, {29400, 34}} {
		s := r.Samples[i+1]
		if s.Type != model.SampleHRVRMSSD || !s.Start.Equal(at(want.off)) || !s.End.Equal(s.Start) || s.Value != want.v || s.Unit != "ms" {
			t.Fatalf("point %d", i)
		}
	}
	for _, s := range r.Samples {
		if s.Value == 77.25 || s.Value <= 0 {
			t.Fatal("the 5-minute high or a zero became a sample")
		}
	}
	for _, values := range []any{[]any{1, 2}, "x", 5} {
		r := parse(t, connect.KindHRV, item(connect.KindHRV, "hrvValues", values))
		if r.Dropped != 1 || len(r.Samples) != 1 {
			t.Errorf("non-object values %v", values)
		}
	}
	if r := parse(t, connect.KindHRV, item(connect.KindHRV, "hrvValues", drop, "lastNight5MinHigh", drop)); len(r.Samples) != 1 || r.Dropped != 0 {
		t.Fatal("the average alone")
	}
	values := func(n int) map[string]any {
		m := map[string]any{}
		for i := range n {
			m[fmt.Sprint(i*10)] = 40
		}
		return m
	}
	if r := parse(t, connect.KindHRV, item(connect.KindHRV, "hrvValues", values(connect.MaxRows-1))); len(r.Samples) != connect.MaxRows {
		t.Fatal("limit")
	}
	if _, err := New(Config{}).ParseRecord(connect.KindHRV, item(connect.KindHRV, "hrvValues", values(connect.MaxRows))); connect.ParseReason(err) != "size" {
		t.Fatal("over the row limit")
	}
}

// Known optional fields of the wrong type never fail a night; unknown ones are counted by name only.
func TestOptionalFieldsNeverReject(t *testing.T) {
	r := parse(t, connect.KindSleep, item(connect.KindSleep,
		"overallSleepScore", "x", "sleepScores", 5, "timeOffsetSleepRespiration", []any{}, "timeOffsetSleepSpo2", "bad",
		"awakeDurationInSeconds", -5, "remSleepInSeconds", json.RawMessage("1.5"), "totalNapDurationInSeconds", "x", "deepSleepDurationInSeconds", nil,
		"validation", 7, "futureField", "private-value"))
	if r.UnknownFields != 1 || !reflect.DeepEqual(r.UnknownNames, []string{"futureField"}) || r.Dropped != 4 || r.NightState != model.RecordProvisional || len(r.Sleep) != 1 {
		t.Fatalf("sleep: unknown %d dropped %d", r.UnknownFields, r.Dropped)
	}
	r = parse(t, connect.KindHRV, item(connect.KindHRV, "lastNight5MinHigh", "x", "hrvValues", map[string]any{}, "futureField", 1))
	if r.UnknownFields != 1 || len(r.Samples) != 1 {
		t.Fatal("hrv")
	}
}

// Parsing is pure: the same payload maps to the same records every time.
func TestParseRepeatable(t *testing.T) {
	for _, kind := range []string{connect.KindSleep, connect.KindHRV} {
		raw, err := os.ReadFile("testdata/shapes/" + kind + "-1.json")
		if err != nil {
			t.Fatal(err)
		}
		first := parse(t, kind, raw)
		for range 20 {
			if !reflect.DeepEqual(first, parse(t, kind, raw)) {
				t.Fatal(kind)
			}
		}
	}
}

// Identity is SplitPush's: a new-shape item without an account or a summary is no item.
func TestNewShapeIdentity(t *testing.T) {
	for _, missing := range []string{"userId", "summaryId"} {
		items, err := SplitPush(connect.KindHRV, fmt.Appendf(nil, `{"hrv":[%s]}`, item(connect.KindHRV, missing, drop)))
		if err != nil || len(items) != 1 || items[0].Kind != "" {
			t.Errorf("admitted without %s", missing)
		}
	}
}

// The daily, activity, permission and deregistration mappings are unchanged by D468.
func TestUnchangedMappings(t *testing.T) {
	p := New(Config{})
	t0 := time.Unix(1700000000, 0).UTC()
	r, err := p.ParseRecord(connect.KindDaily, []byte(`{"userId":"user-1","summaryId":"summary-3","startTimeInSeconds":1700000000,"restingHeartRate":52,"steps":4321}`))
	if err != nil || !reflect.DeepEqual(r.Samples, []model.Sample{
		{Type: model.SampleRestingHR, Start: t0, End: t0, Value: 52, Unit: "bpm"}, {Type: model.SampleSteps, Start: t0, End: t0, Value: 4321, Unit: "count"}}) {
		t.Fatal("daily")
	}
	r, err = p.ParseRecord(connect.KindActivity, []byte(`{"userId":"user-1","summaryId":"summary-4","startTimeInSeconds":1700000000,"durationInSeconds":1800,"activityType":"CYCLING"}`))
	if err != nil || !reflect.DeepEqual(r.Workouts, []model.Workout{{Start: t0, End: t0.Add(30 * time.Minute), Activity: "cycling"}}) {
		t.Fatal("activity")
	}
	r, err = p.ParseRecord(connect.KindPermissions, []byte(`{"userId":"user-1","summaryId":"summary-5","changeTimeInSeconds":3,"permissions":["HEALTH_EXPORT","ACTIVITY_EXPORT"]}`))
	if err != nil || !reflect.DeepEqual(r.Permissions, []string{health, activity}) || r.UnknownFields != 0 {
		t.Fatal("permissions")
	}
	r, err = p.ParseRecord(connect.KindDeregistration, []byte(`{}`))
	if err != nil || len(r.Samples)+len(r.Sleep)+len(r.Workouts)+r.UnknownFields+r.Dropped != 0 || r.Day != "" || r.Offset != 0 {
		t.Fatal("deregistration")
	}
	for kind, raw := range map[string]string{
		connect.KindDaily:       `{"startTimeInSeconds":1700000000,"steps":-1}`,
		connect.KindActivity:    `{"startTimeInSeconds":1700000000,"durationInSeconds":1800}`,
		connect.KindPermissions: `{"permissions":null}`,
	} {
		if _, err := p.ParseRecord(kind, []byte(raw)); !errors.Is(err, connect.ErrBadRecord) || connect.ParseReason(err) != kind {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if _, err := p.ParseRecord(connect.KindSleep, []byte(`[]`)); connect.ParseReason(err) != "type" {
		t.Error("not an object")
	}
}
