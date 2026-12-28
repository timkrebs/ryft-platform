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
	key, name, typ, unit string
	on                   func(Config) bool
}{
	{"timeOffsetSleepRespiration", "respiration", model.SampleRespiratoryRate, "breaths/min", func(c Config) bool { return c.SleepRespiration }},
	{"timeOffsetSleepSpo2", "spo2", model.SampleSpO2, "%", func(c Config) bool { return c.SleepOxygen }},
}

// sleepSignals decodes only explicitly enabled series from a sleep record. Offsets are whole seconds since the UTC
// start. Do not shift them by the local offset, infer measurements from gaps or treat a missing value as zero.
//
// Each series has its own bound (connect.MaxSeriesRows), apart from the segments' and from the other series': an
// oversized series drops whole, never an arbitrary subset, and never displaces the stages or the other series. An
// enabled type goes into r.Series whether the record carries it or not, so a correction that omits it replaces the
// stored points; a disabled one is never read, only described (r.Shapes, D472).
func (f fields) sleepSignals(r *connect.Records, cfg Config, start, end time.Time) {
	window := int64(end.Sub(start) / time.Second)
	for _, s := range sleepSeries {
		raw := f[s.key]
		delete(f, s.key)
		enabled := s.on(cfg)
		if enabled {
			r.Series = append(r.Series, s.typ)
		}
		if raw == nil || string(raw) == "null" {
			continue
		}
		var points map[string]json.RawMessage
		if json.Unmarshal(raw, &points) != nil || points == nil {
			if enabled {
				r.Dropped++
			}
			continue
		}
		if !enabled {
			if len(points) > 0 {
				r.Shapes = append(r.Shapes, seriesShape(s.name, points, window))
			}
			continue
		}
		if len(points) > connect.MaxSeriesRows {
			r.Dropped += len(points)
			continue
		}
		series := make([]model.Sample, 0, len(points))
		fraction := true
		for k, v := range points {
			off, okOff := seriesOffset(k, window)
			value, okValue := seriesValue(v)
			// Respiration in breaths per minute, oxygen in percent: both at most 100 (#498's parser bound).
			if !okOff || !okValue || value > 100 {
				r.Dropped++
				continue
			}
			fraction = fraction && value <= 1
			at := start.Add(time.Duration(off) * time.Second)
			series = append(series, model.Sample{Type: s.typ, Unit: s.unit, Start: at, End: at, Value: value})
		}
		// D472: the oxygen unit is unconfirmed and no factor is assumed. A series that reads as a fraction (every
		// value in (0,1]) is never stored as percent: it drops whole.
		if s.typ == model.SampleSpO2 && fraction && len(series) > 0 {
			r.Dropped += len(series)
			continue
		}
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

// seriesShape describes an unread series without a value or an offset (D472): its bucketed entry count, the median gap
// between its sorted valid offsets in whole seconds, and the class of its values (connect.UnitFraction when every
// entry is a number in (0,1], connect.UnitPercent when every entry is one in (1,100], else connect.UnitOther).
func seriesShape(name string, points map[string]json.RawMessage, window int64) connect.SeriesShape {
	offsets := make([]int64, 0, len(points))
	fraction, percent := true, true
	for k, v := range points {
		if off, ok := seriesOffset(k, window); ok {
			offsets = append(offsets, off)
		}
		value, ok := seriesValue(v)
		fraction = fraction && ok && value <= 1
		percent = percent && ok && value > 1 && value <= 100
	}
	class := connect.UnitOther
	switch {
	case fraction:
		class = connect.UnitFraction
	case percent:
		class = connect.UnitPercent
	}
	return connect.SeriesShape{Series: name, PointsBucket: connect.PointsBucket(len(points)), SpacingS: medianGap(offsets), UnitClass: class}
}

// medianGap is the median of the gaps between the sorted offsets (the lower of the two middle ones for an even
// count, so it is always a gap that occurs); 0 under two offsets. The offsets are distinct map keys.
func medianGap(offsets []int64) int64 {
	if len(offsets) < 2 {
		return 0
	}
	slices.Sort(offsets)
	gaps := make([]int64, 0, len(offsets)-1)
	for i := 1; i < len(offsets); i++ {
		gaps = append(gaps, offsets[i]-offsets[i-1])
	}
	slices.Sort(gaps)
	return gaps[(len(gaps)-1)/2]
}
