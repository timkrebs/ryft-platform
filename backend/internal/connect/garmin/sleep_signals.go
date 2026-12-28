package garmin

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// sleepSignals decodes only explicitly enabled series from a sleep record.
// Offsets are relative to the UTC start. Do not shift them by the local
// offset, infer measurements from gaps or treat a missing value as zero.
func (f fields) sleepSignals(r *connect.Records, cfg Config, start, end time.Time) {
	for _, signal := range []struct {
		key, typ, unit string
		enabled        bool
		upper          float64
	}{
		{"timeOffsetSleepRespiration", model.SampleRespiratoryRate, "breaths/min", cfg.SleepRespiration, 100},
		{"timeOffsetSleepSpo2", model.SampleSpO2, "%", cfg.SleepOxygen, 100},
	} {
		raw := f[signal.key]
		delete(f, signal.key)
		if !signal.enabled || raw == nil || string(raw) == "null" {
			continue
		}
		var points map[string]json.RawMessage
		if json.Unmarshal(raw, &points) != nil || points == nil {
			r.Dropped++
			continue
		}
		// Drop an oversized optional series intact. Never retain an arbitrary
		// subset based on map order or reject the already valid sleep stages.
		if len(points) > connect.MaxRows-len(r.Sleep)-len(r.Samples) {
			r.Dropped += len(points)
			continue
		}
		first := len(r.Samples)
		for k, v := range points {
			off, err := strconv.ParseInt(k, 10, 64)
			var value float64
			if err != nil || off < 0 || strconv.FormatInt(off, 10) != k || off >= int64(end.Sub(start)/time.Second) || json.Unmarshal(v, &value) != nil || value <= 0 || value > signal.upper {
				r.Dropped++
				continue
			}
			at := start.Add(time.Duration(off) * time.Second)
			r.Samples = append(r.Samples, model.Sample{Type: signal.typ, Unit: signal.unit, Start: at, End: at, Value: value})
		}
		slices.SortFunc(r.Samples[first:], func(a, b model.Sample) int { return a.Start.Compare(b.Start) })
	}
}
