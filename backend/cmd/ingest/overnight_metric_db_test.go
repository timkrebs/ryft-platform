package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/scoring"
)

// Exercise the actual inbox, direct writer, score engine and JSON read model.
// The two points disagree with the revised summary on purpose.
func TestOvernightMetricDeliveryAndCorrection(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	ctx := t.Context()
	g.consume(t, g.deliver(t, connect.KindSleep, shape(t, "sleep")))
	e := scoring.NewEngine(g.st, g.rg.hook.log)
	const day = "2023-11-15"
	assertNight := func(want float64) {
		t.Helper()
		if err := e.ComputeDay(ctx, g.user, day); err != nil {
			t.Fatal(err)
		}
		scores, err := g.st.DailyScores(ctx, g.user, day, day)
		if err != nil || len(scores) != 1 {
			t.Fatal("score read failed", err)
		}
		raw, err := json.Marshal(scores[0])
		var response struct {
			HRV      *float64 `json:"hrv_ms"`
			Coverage *struct {
				Metric string `json:"hrv_metric"`
			} `json:"coverage"`
		}
		if err != nil || json.Unmarshal(raw, &response) != nil {
			t.Fatal("bad score JSON")
		}
		if want == 0 {
			if response.HRV != nil || response.Coverage != nil {
				t.Fatal("invented HRV before delivery")
			}
			return
		}
		if response.HRV == nil || *response.HRV != want || response.Coverage == nil || response.Coverage.Metric != "rmssd" {
			t.Fatal("wrong summary or metric")
		}
	}
	assertNight(0)
	event := g.deliver(t, connect.KindHRV, shape(t, "hrv"))
	g.consume(t, event)
	g.consume(t, event)
	assertNight(33.5)
	revised := strings.NewReplacer(`"summary-1"`, `"summary-5"`, `"lastNightAvg":33.5`, `"lastNightAvg":51.5`).Replace(string(shape(t, "hrv")))
	g.consume(t, g.deliver(t, connect.KindHRV, []byte(revised)))
	assertNight(51.5)
	if g.count(t, hrvRows) != 3 {
		t.Fatal("duplicate records after correction")
	}
}
