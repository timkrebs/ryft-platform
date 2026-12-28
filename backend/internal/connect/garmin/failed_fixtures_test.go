package garmin

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The owner's synthetic shapes of the two deliveries that failed with parse on 24 Dec (cmd/garmin-shapes -failed,
// D468). The tool keeps keys, JSON types, the order of instants and integer keys, and the validation enum; every
// value is replaced, arrays are cut to five elements. So these tests pin structure and order, never magnitudes.
// On main before #483 both failed with connect.ErrBadRecord: HRV lacked nightlyAverage, sleep lacked segments.

func readFixture(t *testing.T, name string) (json.RawMessage, map[string]json.RawMessage) {
	t.Helper()
	raw, err := os.ReadFile("testdata/shapes/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	return raw, top
}

func fixtureInt(t *testing.T, top map[string]json.RawMessage, key string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(string(top[key]), 10, 64)
	if err != nil {
		t.Fatalf("%s: not an integer", key)
	}
	return n
}

func TestFailedHRVFixture(t *testing.T) {
	raw, top := readFixture(t, "failed-hrv-1.json")
	for _, k := range []string{"summaryId", "userId", "calendarDate", "startTimeInSeconds", "startTimeOffsetInSeconds", "durationInSeconds", "lastNightAvg", "lastNight5MinHigh", "hrvValues"} {
		if top[k] == nil {
			t.Fatalf("fixture lacks %s", k)
		}
	}
	r, err := New(Config{}).ParseRecord(connect.KindHRV, raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	start := time.Unix(fixtureInt(t, top, "startTimeInSeconds"), 0).UTC()
	end := start.Add(time.Duration(fixtureInt(t, top, "durationInSeconds")) * time.Second)
	if r.Offset != int32(fixtureInt(t, top, "startTimeOffsetInSeconds")) || r.Day != "2020-09-13" {
		t.Fatalf("offset %d day %s", r.Offset, r.Day)
	}
	if r.UnknownFields != 0 || r.Dropped != 0 || r.NightState != "" {
		t.Fatalf("unknown %d %v dropped %d state %q", r.UnknownFields, r.UnknownNames, r.Dropped, r.NightState)
	}
	var values map[string]float64
	if err := json.Unmarshal(top["hrvValues"], &values); err != nil {
		t.Fatal("hrvValues: integer keys with numbers expected")
	}
	// lastNightAvg: one RMSSD sample over the night; every hrvValues entry a point; the 5-minute high no sample.
	agg := r.Samples[0]
	avg, _ := strconv.ParseFloat(string(top["lastNightAvg"]), 64)
	high, _ := strconv.ParseFloat(string(top["lastNight5MinHigh"]), 64)
	if agg.Type != model.SampleHRVRMSSD || agg.Value != avg || !agg.Start.Equal(start) || !agg.End.Equal(end) || agg.Unit != "ms" {
		t.Fatalf("aggregate %+v", agg)
	}
	points := r.Samples[1:]
	if len(points) != len(values) || len(values) != 87 {
		t.Fatalf("%d points for %d values", len(points), len(values))
	}
	for i, p := range points {
		if p.Type != model.SampleHRVRMSSD || !p.Start.Equal(p.End) || p.Start.Before(start) || p.Start.After(end) || p.Value == high {
			t.Fatalf("point %d: %+v", i, p)
		}
		if i > 0 && !p.Start.After(points[i-1].Start) {
			t.Fatal("points not sorted")
		}
		off := strconv.FormatInt(int64(p.Start.Sub(start)/time.Second), 10)
		if values[off] != p.Value {
			t.Fatalf("point at offset %s", off)
		}
	}
}

func TestFailedSleepFixture(t *testing.T) {
	raw, top := readFixture(t, "failed-sleep-1.json")
	r, err := New(Config{}).ParseRecord(connect.KindSleep, raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	start := time.Unix(fixtureInt(t, top, "startTimeInSeconds"), 0).UTC()
	end := start.Add(time.Duration(fixtureInt(t, top, "durationInSeconds")) * time.Second)
	if r.Offset != int32(fixtureInt(t, top, "startTimeOffsetInSeconds")) || r.Day != "2020-09-13" {
		t.Fatalf("offset %d day %s", r.Offset, r.Day)
	}
	// validation ENHANCED_FINAL is on the allowlist: the night is final.
	if string(top["validation"]) != `"ENHANCED_FINAL"` || r.NightState != model.RecordFinal {
		t.Fatalf("validation %s state %q", top["validation"], r.NightState)
	}
	// Garmin's scores, the qualifier keys, the duration sums and the offset maps are consumed: no unknown field, no
	// drop, no sample.
	if r.UnknownFields != 0 || r.Dropped != 0 || len(r.Samples) != 0 || len(r.Workouts) != 0 {
		t.Fatalf("unknown %d %v dropped %d samples %d", r.UnknownFields, r.UnknownNames, r.Dropped, len(r.Samples))
	}
	var overall struct {
		QualifierKey string `json:"qualifierKey"`
		Value        *int64 `json:"value"`
	}
	var scores map[string]struct {
		QualifierKey string `json:"qualifierKey"`
	}
	var respiration, spo2 map[string]float64
	if json.Unmarshal(top["overallSleepScore"], &overall) != nil || overall.QualifierKey == "" || overall.Value == nil ||
		json.Unmarshal(top["sleepScores"], &scores) != nil || len(scores) != 7 ||
		json.Unmarshal(top["timeOffsetSleepRespiration"], &respiration) != nil || len(respiration) != 429 ||
		json.Unmarshal(top["timeOffsetSleepSpo2"], &spo2) != nil || spo2 == nil || len(spo2) != 0 {
		t.Fatal("fixture structure changed")
	}
	// D: with both switches off the respiration series is described, never read; the empty oxygen map has no shape.
	// The keys are renumbered and the values scrambled, so neither the spacing nor the unit class is evidence.
	if len(r.Shapes) != 1 || r.Shapes[0].Series != "respiration" || r.Shapes[0].PointsBucket != "100-499" || r.Series != nil {
		t.Fatalf("shapes %d series %v", len(r.Shapes), r.Series)
	}
	for name, s := range scores {
		if s.QualifierKey == "" {
			t.Fatalf("sleepScores.%s has no qualifierKey", name)
		}
	}
	for k := range respiration {
		if _, err := strconv.ParseInt(k, 10, 64); err != nil {
			t.Fatal("respiration key not an integer")
		}
	}
	// The stage intervals: per level as delivered (five at most, the tool's cut), sorted, no overlap, in the window.
	want := map[string]int{model.SleepCore: 5, model.SleepDeep: 4, model.SleepREM: 4, model.SleepAwake: 3}
	got := map[string]int{}
	for i, s := range r.Sleep {
		got[s.Stage]++
		if !s.End.After(s.Start) || s.Start.Before(start) || s.End.After(end) {
			t.Fatalf("segment %d outside the night: %+v", i, s)
		}
		if i > 0 && (s.Start.Before(r.Sleep[i-1].End) || !s.Start.After(r.Sleep[i-1].Start)) {
			t.Fatalf("segment %d overlaps or is unsorted", i)
		}
	}
	if len(r.Sleep) != 16 || !maps.Equal(got, want) {
		t.Fatalf("stages %v", got)
	}
	if slices.ContainsFunc(r.Sleep, func(s model.SleepSegment) bool { return s.Stage == model.SleepInBed || s.Stage == model.SleepAsleep }) {
		t.Fatal("a stage built from the sums")
	}
}
