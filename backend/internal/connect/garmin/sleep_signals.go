package garmin

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The optional overnight series of a sleep summary (D471 respiration, D472 oxygen), each behind its own switch.
var sleepSeries = []struct {
	key, typ, unit string
	on             func(Config) bool
}{
	{"timeOffsetSleepRespiration", model.SampleRespiratoryRate, "breaths/min", func(c Config) bool { return c.SleepRespiration }},
	{"timeOffsetSleepSpo2", model.SampleSpO2, "%", func(c Config) bool { return c.SleepOxygen }},
}

// sleepSignals decodes only explicitly enabled series from a sleep record. Offsets are whole seconds since the UTC
// start. Do not shift them by the local offset, infer measurements from gaps or treat a missing value as zero.
//
// Each series has its own bound (connect.MaxSeriesRows), apart from the segments' and from the other series': an
// oversized series drops whole, never an arbitrary subset, and never displaces the stages or the other series. An
// omitted, enabled type clears previous points. Invalid data is not an omission.
func (f fields) sleepSignals(r *connect.Records, cfg Config, start, end time.Time) {
	window := int64(end.Sub(start) / time.Second)
	for _, s := range sleepSeries {
		raw := f[s.key]
		delete(f, s.key)
		if !s.on(cfg) {
			continue // No point decoding, derived metadata or log line while off.
		}
		if raw == nil || string(raw) == "null" {
			r.Series = append(r.Series, s.typ)
			continue
		}
		var points map[string]json.RawMessage
		if json.Unmarshal(raw, &points) != nil || points == nil {
			r.Dropped++
			continue
		}
		if len(points) > connect.MaxSeriesRows {
			r.Dropped += len(points)
			continue
		}
		series := make([]model.Sample, 0, len(points))
		ambiguous := false
		for k, v := range points {
			off, okOff := seriesOffset(k, window)
			value, okValue := seriesValue(v)
			// Respiration in breaths per minute, oxygen in percent: both at most 100 (#498's parser bound).
			if !okOff || !okValue || value > 100 {
				r.Dropped++
				continue
			}
			if s.typ == model.SampleSpO2 && value <= 1 {
				ambiguous = true
			}
			at := start.Add(time.Duration(off) * time.Second)
			series = append(series, model.Sample{Type: s.typ, Unit: s.unit, Start: at, End: at, Value: value})
		}
		// D472: never infer a factor or combine fractions with percentages.
		// An entirely malformed non-empty series is also not a valid correction.
		if ambiguous || (len(points) > 0 && len(series) == 0) {
			r.Dropped += len(series)
			continue
		}
		r.Series = append(r.Series, s.typ)
		slices.SortFunc(series, func(a, b model.Sample) int { return a.Start.Compare(b.Start) })
		r.Samples = append(r.Samples, series...)
	}
}

// seriesOffset is a canonical decimal second offset inside the half-open window [0, window).
func seriesOffset(k string, window int64) (int64, bool) {
	off, err := strconv.ParseInt(k, 10, 64)
	return off, err == nil && off >= 0 && off < window && strconv.FormatInt(off, 10) == k
}

// seriesValue is a positive finite JSON number. A string, a boolean or null is not one.
func seriesValue(v json.RawMessage) (float64, bool) {
	var value float64
	if string(v) == "null" || json.Unmarshal(v, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, value > 0
}
