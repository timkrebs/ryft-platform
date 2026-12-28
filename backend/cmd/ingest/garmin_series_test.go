package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/logx"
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
				!slices.Equal(r.Series, []string{model.SampleRespiratoryRate, model.SampleSpO2}) {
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

// D: with a switch off, one line per non-empty unread series, on the delivery's first attempt only, and nothing on
// it but the counts and classes: no value, offset, account, record, inbox id, date or request field.
func TestShapeLineHoldsNothingElse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		resp, o2  bool
		hold      bool
		wantLines []string
	}{
		{"both off, held", false, false, true, []string{"respiration", "spo2"}},
		{"oxygen off", true, false, false, []string{"spo2"}},
		{"both on", true, true, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := garminSeriesRig(t, tc.resp, tc.o2)
			rg.hook.apply = !tc.hold
			user := uuid.New()
			row := garminRow(t, 41, user, connect.KindSleep, "pending")
			row.RecordID = "rec-secret-7"
			row.Payload = seriesNight(t, "summary-secret-7", 8, 60, 480, 240)
			ctx, f := logx.NewContext(context.Background())
			f.RequestID, f.UserID, f.Route, f.ClientRequestID = "req-secret-7", user.String(), "POST /secret-route", "client-secret-7"
			ev := model.InboxReceivedEvent{InboxID: row.ID, UserID: row.UserID, Provider: row.Provider, Kind: row.Kind, Revision: row.Revision}
			// A failed first write is retried: the line comes with the write that holds or stores the row.
			if tc.hold {
				rg.st.holdErr = errors.New("transient")
			} else {
				rg.st.applyErr = errors.New("transient")
			}
			rg.st.row = row
			if err := rg.hook.consume(ctx, ev); err == nil || len(shapeLines(t, rg)) != 0 {
				t.Fatal("a failed write logged a shape")
			}
			rg.st.holdErr, rg.st.applyErr = nil, nil
			if err := rg.hook.consume(ctx, ev); err != nil {
				t.Fatal(err)
			}
			// The event again, the row no longer pending: nothing.
			rg.st.row.State = "processed"
			if err := rg.hook.consume(ctx, ev); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, line := range shapeLines(t, rg) {
				series := line["series"].(string)
				got = append(got, series)
				want := map[string][3]any{"respiration": {"100-499", 60.0, connect.UnitPercent}, "spo2": {"100-499", 60.0, connect.UnitPercent}}[series]
				if line["points_bucket"] != want[0] || line["spacing_s"] != want[1] || line["unit_class"] != want[2] || line["level"] != "INFO" {
					t.Fatalf("line %v", line)
				}
			}
			for _, secret := range []string{"secret", user.String(), "41", "2023-11-1", "1700000000", `"96"`, `"15"`, "480", "240"} {
				for _, l := range strings.Split(rg.log.String(), "\n") {
					if strings.Contains(l, "garmin sleep series shape") && strings.Contains(l, secret) {
						t.Fatalf("the shape line holds %q", secret)
					}
				}
			}
			if !slices.Equal(got, tc.wantLines) {
				t.Fatalf("lines %v, want %v", got, tc.wantLines)
			}
		})
	}
}

// shapeLines are the log's shape lines; each must hold exactly the shape fields and the logger's own.
func shapeLines(t *testing.T, rg *hookRig) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(rg.log.String()))
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		if line["msg"] != "garmin sleep series shape" {
			continue
		}
		if keys := slices.Sorted(maps.Keys(line)); !slices.Equal(keys, []string{"level", "msg", "points_bucket", "series", "service", "spacing_s", "time", "unit_class"}) {
			t.Fatalf("keys %v", keys)
		}
		out = append(out, line)
	}
	return out
}

// D472, once per row: a row stored with another in one transaction (alsoPending) logs its own shapes with that
// transaction; one left out logs nothing until its own delivery; its own event afterwards finds it processed.
func TestShapeLineOncePerBatchedRow(t *testing.T) {
	rg := garminSeriesRig(t, false, false)
	user := uuid.New()
	row := garminRow(t, 1, user, connect.KindSleep, "pending")
	row.Payload = seriesNight(t, "summary-2", 8, 60, 480, 0)
	other := garminRow(t, 2, user, connect.KindSleep, "pending")
	// another night, a day earlier: not a copy of main's, so it joins the batch
	other.Payload = seriesNightAt(t, "summary-3", -24*3600, 8, 60, 0, 120)
	rg.st.pending = []store.InboxItem{other}
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.applied) != 1 || len(rg.st.applied[0].Also) != 1 {
		t.Fatalf("batch %d", len(rg.st.applied[0].Also))
	}
	if got := shapeLines(t, rg); len(got) != 2 || got[0]["series"] != "respiration" || got[1]["series"] != "spo2" || got[1]["points_bucket"] != "100-499" {
		t.Fatalf("lines %v", got)
	}
	other.State, other.Payload = "processed", nil
	rg.st.pending = nil
	if err := rg.consume(other); err != nil {
		t.Fatal(err)
	}
	if len(shapeLines(t, rg)) != 2 {
		t.Fatal("the batched row logged again on its own event")
	}
}

// D472, once per row: a row held while the switch is off logs with the hold; its drain later does not log again.
func TestShapeLineOncePerHeldRow(t *testing.T) {
	rg := garminSeriesRig(t, false, false)
	rg.hook.apply = false
	row := garminRow(t, 1, uuid.New(), connect.KindSleep, "pending")
	row.Payload = seriesNight(t, "summary-2", 8, 60, 480, 0)
	if err := rg.consume(row); err != nil {
		t.Fatal(err)
	}
	if len(rg.st.held) != 1 || len(shapeLines(t, rg)) != 1 {
		t.Fatalf("held %d lines %d", len(rg.st.held), len(shapeLines(t, rg)))
	}
	rg.hook.apply = true
	row.State = "held"
	rg.st.heldRows = []store.InboxItem{row}
	for range 2 {
		if err := rg.hook.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(rg.st.appliedHeld) == 0 || len(shapeLines(t, rg)) != 1 {
		t.Fatalf("drained %d lines %d", len(rg.st.appliedHeld), len(shapeLines(t, rg)))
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
