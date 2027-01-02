package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// D471, D472. Synthetic nights only: every id, value and offset is invented at runtime.

// seriesNight is the synthetic sleep fixture stretched to hours, under another summary id, with one stage interval
// and both overnight series at one point every cadence seconds (n points each; respiration 15, oxygen 96). Every
// key and literal comes from the fixture.
func seriesNight(t *testing.T, summary string, hours, cadence, resp, spo2 int) []byte {
	t.Helper()
	return seriesNightAt(t, summary, 0, hours, cadence, resp, spo2)
}

// seriesNightAt is seriesNight moved by shift seconds.
func seriesNightAt(t *testing.T, summary string, shift int64, hours, cadence, resp, spo2 int) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(shape(t, "sleep"), &m); err != nil {
		t.Fatal(err)
	}
	start := int64(m["startTimeInSeconds"].(float64)) + shift
	m["startTimeInSeconds"] = start
	window := hours * 3600
	series := func(n int, v float64) map[string]float64 {
		out := map[string]float64{}
		for i := range n {
			out[strconv.Itoa(i*cadence%window)] = v
		}
		return out
	}
	levels := m["sleepLevelsMap"].(map[string]any)
	first := levels["deep"].([]any)[0].(map[string]any)
	for k, v := range first {
		first[k] = int64(v.(float64)) + shift
	}
	m["sleepLevelsMap"] = map[string]any{"deep": []any{first}}
	m["summaryId"], m["durationInSeconds"] = summary, window
	m["calendarDate"] = time.Unix(start+int64(window), 0).UTC().Format(time.DateOnly)
	m["timeOffsetSleepRespiration"], m["timeOffsetSleepSpo2"] = series(resp, 15), series(spo2, 96)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func garminSeriesRig(t *testing.T, resp, spo2 bool) *hookRig {
	t.Helper()
	rg := applyRig(t, true)
	reg, err := pushRegistry(config.Connect{Providers: []string{"garmin"}, GarminApply: true, GarminSleepRespiration: resp, GarminSleepOxygen: spo2})
	if err != nil {
		t.Fatal(err)
	}
	rg.hook.reg = reg
	return rg
}

func typeCount(samples []model.Sample, typ string) int {
	n := 0
	for _, s := range samples {
		if s.Type == typ {
			n++
		}
	}
	return n
}

// A through the consumer: 8, 10 and 12 h nights at 60 s with both switches on reach the store with both series
// whole, the segment kept and the types named; a series over its own bound drops alone.
func TestLongNightsReachTheStoreWhole(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		hours, cadence, resp, o2 int
		keptResp, keptO2         int
	}{
		{"8 h", 8, 60, 480, 480, 480, 480},
		{"10 h", 10, 60, 600, 600, 600, 600},
		{"12 h", 12, 60, 720, 720, 720, 720},
		{"respiration over its bound", 12, 1, connect.MaxSeriesRows + 1, 720, 0, 720},
		{"oxygen over its bound", 12, 1, 720, connect.MaxSeriesRows + 1, 720, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := garminSeriesRig(t, true, true)
			row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
			row.Payload = seriesNight(t, "summary-2", tc.hours, tc.cadence, tc.resp, tc.o2)
			if err := rg.consume(row); err != nil {
				t.Fatal(err)
			}
			if len(rg.st.applied) != 1 || len(rg.st.finished) != 0 {
				t.Fatalf("applied %d finished %v", len(rg.st.applied), rg.st.finished)
			}
			r := rg.st.applied[0]
			if len(r.Sleep) != 1 || typeCount(r.Samples, model.SampleRespiratoryRate) != tc.keptResp || typeCount(r.Samples, model.SampleSpO2) != tc.keptO2 ||
				slices.Contains(r.Series, model.SampleRespiratoryRate) != (tc.resp <= connect.MaxSeriesRows) || slices.Contains(r.Series, model.SampleSpO2) != (tc.o2 <= connect.MaxSeriesRows) {
				t.Fatalf("segments %d respiration %d oxygen %d series %v", len(r.Sleep), typeCount(r.Samples, model.SampleRespiratoryRate), typeCount(r.Samples, model.SampleSpO2), r.Series)
			}
		})
	}
}

// A in the screen: segments, workouts and other samples share MaxRows; each named series has MaxSeriesRows of its
// own; a sample of an unnamed type counts against MaxRows.
func TestScreenBoundsEachSeriesApart(t *testing.T) {
	rg := applyRig(t, true)
	at := time.Unix(1700000000, 0).UTC()
	segments := func(n int) []model.SleepSegment {
		out := make([]model.SleepSegment, n)
		for i := range out {
			s := at.Add(time.Duration(i) * time.Minute)
			out[i] = model.SleepSegment{Start: s, End: s.Add(time.Minute), Stage: model.SleepDeep}
		}
		return out
	}
	points := func(typ, unit string, n int) []model.Sample {
		out := make([]model.Sample, n)
		for i := range out {
			s := at.Add(time.Duration(i) * time.Second)
			out[i] = model.Sample{Type: typ, Unit: unit, Start: s, End: s, Value: 50}
		}
		return out
	}
	both := []string{model.SampleRespiratoryRate, model.SampleSpO2}
	resp := func(n int) []model.Sample { return points(model.SampleRespiratoryRate, "breaths/min", n) }
	o2 := func(n int) []model.Sample { return points(model.SampleSpO2, "%", n) }
	for _, tc := range []struct {
		name string
		rec  connect.Records
		code string
	}{
		{"segments and both series at their bounds", connect.Records{Sleep: segments(connect.MaxRows), Series: both,
			Samples: append(resp(connect.MaxSeriesRows), o2(connect.MaxSeriesRows)...)}, ""},
		{"segments over", connect.Records{Sleep: segments(connect.MaxRows + 1), Series: both}, "parse"},
		{"respiration over", connect.Records{Sleep: segments(1), Series: both, Samples: resp(connect.MaxSeriesRows + 1)}, "parse"},
		{"oxygen over", connect.Records{Sleep: segments(1), Series: both, Samples: o2(connect.MaxSeriesRows + 1)}, "parse"},
		{"an unnamed series shares MaxRows", connect.Records{Sleep: segments(1), Series: []string{model.SampleSpO2}, Samples: resp(connect.MaxRows)}, "parse"},
		{"an unnamed series within MaxRows", connect.Records{Sleep: segments(1), Series: []string{model.SampleSpO2}, Samples: resp(connect.MaxRows - 1)}, ""},
		{"no series named", connect.Records{Sleep: segments(300), Samples: o2(301)}, "parse"},
	} {
		row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
		r, code := rg.hook.screenRecord(row, tc.rec, time.UTC)
		if code != tc.code {
			t.Fatalf("%s: code %q, want %q", tc.name, code, tc.code)
		}
		if code == "" && (len(r.Sleep) != len(tc.rec.Sleep) || len(r.Samples) != len(tc.rec.Samples) || !slices.Equal(r.Series, tc.rec.Series)) {
			t.Fatalf("%s: screened %d segments %d samples series %v", tc.name, len(r.Sleep), len(r.Samples), r.Series)
		}
	}
}

// Disabled series stay out of all consumer logs, including a retry, an additional
// batched night and a held row drained later. Use only synthetic fixtures here.
func TestDisabledSeriesLeaveNoTelemetry(t *testing.T) {
	for _, hold := range []bool{false, true} {
		rg := garminSeriesRig(t, false, false)
		rg.hook.apply = !hold
		row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
		row.Payload = seriesNight(t, "summary-2", 8, 60, 480, 240)
		if hold {
			rg.st.holdErr = errors.New("transient")
		} else {
			other := garminRow(t, 2, row.UserID, connect.KindSleep, "pending")
			other.Payload = seriesNightAt(t, "summary-3", -24*3600, 8, 60, 240, 240)
			rg.st.pending = []store.InboxItem{other}
			rg.st.applyErr = errors.New("transient")
		}
		if err := rg.consume(row); err == nil {
			t.Fatal("expected transient write failure")
		}
		rg.st.holdErr, rg.st.applyErr = nil, nil
		if err := rg.consume(row); err != nil {
			t.Fatal(err)
		}
		if hold {
			rg.hook.apply = true
			row.State = "held"
			rg.st.heldRows = []store.InboxItem{row}
			if err := rg.hook.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(rg.st.appliedHeld) == 0 {
				t.Fatal("held row did not drain")
			}
		} else if len(rg.st.applied) == 0 || len(rg.st.applied[len(rg.st.applied)-1].Also) != 1 {
			t.Fatal("second night did not join the batch")
		}
		for _, key := range []string{"garmin sleep series shape", "points_bucket", "spacing_s", "unit_class", "timeOffsetSleep"} {
			if strings.Contains(rg.log.String(), key) {
				t.Fatalf("logged disabled series metadata: %s", key)
			}
		}
	}
}

// The batch budget counts the main record's rows as the store does, so a long night does not collect others the
// store would only skip.
func TestBatchBudgetCountsTheMainRecord(t *testing.T) {
	rg := garminSeriesRig(t, true, true)
	row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
	row.Payload = seriesNight(t, "summary-2", 12, 60, 720, 720)
	rg.st.pending = []store.InboxItem{garminRow(t, 2, row.UserID, connect.KindHRV, "pending")}
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || len(rg.st.applied[0].Also) != 1 {
		t.Fatalf("applied %+v", len(rg.st.applied))
	}
	big := seriesNight(t, "summary-3", 24, 60, connect.MaxSeriesRows, connect.MaxSeriesRows)
	rg = garminSeriesRig(t, true, true)
	row.Payload = big
	rg.st.pending = []store.InboxItem{garminRow(t, 2, row.UserID, connect.KindHRV, "pending")}
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || len(rg.st.applied[0].Also) != 0 {
		t.Fatalf("a %d-row night still batched", 1+2*connect.MaxSeriesRows)
	}
}
