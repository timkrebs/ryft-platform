package scoring

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestNightMetricSwitch(t *testing.T) {
	st, e, id := engineStore(t)
	ctx := context.Background()
	seedSignals(t, st, id, false, true)
	var samples []model.Sample
	for k := range 16 {
		d := time.Date(2026, 9, k+1, 2, 0, 0, 0, time.UTC)
		typ, v := model.SampleHRVSDNN, 39.
		if k >= 8 {
			typ, v = model.SampleHRVRMSSD, 85.
		}
		samples = append(samples, model.Sample{Type: typ, Value: v, Start: d, End: d, Source: "sensor", Unit: "ms"})
	}
	if _, err := st.UpsertSamples(ctx, id, samples); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.ComputeRange(ctx, id, "2026-09-01", "2026-09-16"); err != nil {
			t.Fatal(err)
		}
		days := scoresByDay(t, st, id, "2026-09-01", "2026-09-16")
		first, last := days["2026-09-09"], days["2026-09-16"]
		if first.HRVms == nil || *first.HRVms != 85 || first.HRVBaselineMS != nil || calibOf(t, first).hrv != 0 || calibOf(t, first).reason != model.CalibratingShortHistory {
			t.Fatal("metric switch must restart calibration without SDNN")
		}
		if last.HRVBaselineMS == nil || *last.HRVBaselineMS != 85 || calibOf(t, last).hrv != 7 || last.Calibrating {
			t.Fatal("expected seven matching baseline days")
		}
		raw, err := json.Marshal(last)
		var wire struct {
			Coverage struct {
				Metric string `json:"hrv_metric"`
			} `json:"coverage"`
		}
		if err != nil || json.Unmarshal(raw, &wire) != nil || wire.Coverage.Metric != "rmssd" {
			t.Fatal("missing metric on scored day")
		}
		pts, base, err := st.Trend(ctx, id, model.MetricHRV, "2026-09-01", "2026-09-16")
		if err != nil || len(pts) != 8 || base == nil || *base != 85 {
			t.Fatal("mixed trend or baseline", err)
		}
	}
}

// A missing night, then its RMSSD delivered late (the 5-minute points beside the summary): the late night is
// RMSSD with a history of its own, the SDNN days after it are rescored in the same pass and keep their baseline,
// and the HRV trend stays SDNN-only. ComputeDay is what ingest calls for the touched day.
func TestNightMetricLateDeliveryAndMissingNight(t *testing.T) {
	st, e, id := engineStore(t)
	ctx := context.Background()
	seedSignals(t, st, id, false, true)
	day := func(k int) string { return time.Date(2026, 9, k, 0, 0, 0, 0, time.UTC).Format(time.DateOnly) }
	var sdnn []model.Sample
	for k := 1; k <= 16; k++ {
		if k == 13 {
			continue // the missing night
		}
		at := time.Date(2026, 9, k, 3, 0, 0, 0, time.UTC)
		sdnn = append(sdnn, model.Sample{Type: model.SampleHRVSDNN, Value: 45, Start: at, End: at, Source: "watch", Unit: "ms"})
	}
	if _, err := st.UpsertSamples(ctx, id, sdnn); err != nil {
		t.Fatal(err)
	}
	if err := e.ComputeRange(ctx, id, day(1), day(16)); err != nil {
		t.Fatal(err)
	}
	before := scoresByDay(t, st, id, day(1), day(16))
	if g := before[day(13)]; g.HRVms != nil || g.Coverage != nil || g.Recovery == nil {
		t.Fatalf("missing night: hrv %v coverage %v recovery %v; want no HRV, no metric, a recovery from the rest", g.HRVms, g.Coverage, g.Recovery)
	}
	if g := before[day(14)]; g.HRVms == nil || g.Coverage != nil || g.HRVBaselineMS == nil || g.BaselineHRVDays == nil {
		t.Fatal("an SDNN day reads without a metric (legacy representation) and with its baseline")
	}
	start := time.Date(2026, 9, 12, 23, 30, 0, 0, time.UTC)
	point := start.Add(2 * time.Hour)
	late := []model.Sample{
		{Type: model.SampleHRVRMSSD, Value: 90, Start: start, End: start.Add(7 * time.Hour), Source: effectGarmin, Unit: "ms"},
		{Type: model.SampleHRVRMSSD, Value: 10, Start: point, End: point, Source: effectGarmin, Unit: "ms"},
	}
	if _, err := st.UpsertSamples(ctx, id, late); err != nil {
		t.Fatal(err)
	}
	if err := e.ComputeDay(ctx, id, day(13)); err != nil {
		t.Fatal(err)
	}
	after := scoresByDay(t, st, id, day(1), day(16))
	g := after[day(13)]
	if g.HRVms == nil || *g.HRVms != 90 || g.Coverage == nil || g.Coverage.HRVMetric != model.HRVRMSSD || g.HRVBaselineMS != nil || calibOf(t, g).hrv != 0 {
		t.Fatalf("late RMSSD night: hrv %v coverage %v baseline %v", g.HRVms, g.Coverage, g.HRVBaselineMS)
	}
	for k := 14; k <= 16; k++ {
		b, a := before[day(k)], after[day(k)]
		if a.Coverage != nil || *a.HRVms != *b.HRVms || *a.HRVBaselineMS != *b.HRVBaselineMS || *a.BaselineHRVDays != *b.BaselineHRVDays {
			t.Fatalf("%s: the late RMSSD night leaked into the SDNN series", day(k))
		}
		if !a.ComputedAt.After(b.ComputedAt) {
			t.Fatalf("%s was not rescored after the late night (computed_at %v, before %v)", day(k), a.ComputedAt, b.ComputedAt)
		}
	}
	pts, base, err := st.Trend(ctx, id, model.MetricHRV, day(1), day(16))
	if err != nil || len(pts) != 15 || base == nil {
		t.Fatalf("trend: %d points, base %v, %v; want the 15 SDNN days", len(pts), base, err)
	}
	for _, p := range pts {
		if p.Day == day(13) {
			t.Fatal("the RMSSD night in the SDNN trend")
		}
	}
}

func TestNightMetricChoice(t *testing.T) {
	sd := []model.Sample{{Source: "watch", Value: 40}}
	start := time.Unix(1000, 0)
	rm := []model.Sample{{Source: effectGarmin, Start: start, End: start.Add(time.Hour), Value: 70},
		{Source: effectGarmin, Start: start, End: start, Value: 10}}
	var n overnight
	n.chooseHRV(sd, rm, nil)
	if n.hrv == nil || *n.hrv != 70 || n.hrvMetric != model.HRVRMSSD {
		t.Fatal("tie must use summary alone")
	}
	hist := []store.History{{HRV: &sd[0].Value}}
	n.chooseHRV(sd, rm, hist)
	if n.hrv == nil || *n.hrv != 40 || n.hrvMetric != model.HRVSDNN {
		t.Fatal("legacy label should count as SDNN")
	}
	hist = append(hist, store.History{HRV: &rm[0].Value, HRVMetric: model.HRVRMSSD}, store.History{HRV: &rm[0].Value, HRVMetric: model.HRVRMSSD})
	n.chooseHRV(sd, rm, hist)
	if n.hrvMetric != model.HRVRMSSD {
		t.Fatal("more matching days must win")
	}
	n.chooseHRV(nil, rm[1:], hist)
	if n.hrv != nil {
		t.Fatal("orphaned detail point used as a summary")
	}
}
