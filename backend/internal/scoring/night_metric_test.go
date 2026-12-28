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
