package ryftage

import (
	"hash/fnv"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/behavior"
	"github.com/timkrebs/ryft/internal/model"
)

// Evaluate uses the 13 blocks ending at end. Headline-only options and trend
// are included when live is true. The values stay unrounded for storage.
func (in Inputs) Evaluate(user uuid.UUID, end time.Time, version string, live bool) model.RyftAge {
	if in.Profile.BirthYear == 0 {
		return Locked("birth_year_missing", nil)
	}
	// D333, D336: only from the calendar year one turns 19 (certainly 18 on E); the calendar age stays year(E) − birth.
	if !model.RyftAgeAdult(end.Year(), in.Profile.BirthYear) {
		return model.RyftAge{Status: "unavailable"}
	}
	chronological := end.Year() - in.Profile.BirthYear
	w := collect(in.Days, end, windowWeeks)
	if w.description.ValidWeeks < preliminaryMin {
		return Locked("not_enough_data", &w.description)
	}
	status := "ok"
	if w.description.ValidWeeks < fullMin {
		status = "preliminary"
	}
	point := summarize(w.counted)
	parts := components(point, in.Profile, chronological, in.latestVO2(w.description))
	var delta float64
	for _, c := range parts {
		delta += c.Years
	}
	age := ageFromDelta(chronological, delta)
	out := model.RyftAge{
		Status: status, Age: &age, ChronologicalAge: &chronological, Delta: &delta,
		Interval:   interval(user, end, w.counted, parts, point, chronological, delta),
		Confidence: confidence(status, parts), Window: &w.description, Components: parts,
		FloorApplied: float64(chronological)+delta < 18,
		Options:      []model.RyftAgeOption{}, History: []model.RyftAgeWeek{}, ModelVersion: &version,
	}
	if live {
		if status == "ok" {
			out.Trend = in.trend(end, chronological, parts)
		}
		if round(age, 10) > 18 {
			out.Options = options(w.blocks, parts, age)
		}
	}
	return out
}

func (in Inputs) trend(end time.Time, chronological int, full []model.RyftAgeComponent) *float64 {
	short := collect(in.Days, end, 4)
	if short.description.ValidWeeks < 3 {
		return nil
	}
	recent := components(summarize(short.counted), in.Profile, chronological, in.latestVO2(short.description))
	var delta float64
	for i, c := range recent {
		if c.Value != nil && full[i].Value != nil {
			delta += c.Years - full[i].Years
		}
	}
	return &delta
}

func interval(user uuid.UUID, end time.Time, days []Day, parts []model.RyftAgeComponent, point summary, age int, delta float64) *model.RyftAgeInterval {
	hash := fnv.New64a()
	_, _ = hash.Write(user[:])
	_, _ = hash.Write([]byte("ryft-age"))
	_, _ = hash.Write(end.AppendFormat(nil, time.DateOnly))
	rng := hash.Sum64() | 1
	n := uint64(len(days))
	draw := make([]Day, n)
	var sample [behavior.Resamples]float64
	for i := range sample {
		for j := range draw {
			// xorshift64* and multiply-shift bounded draw, as in behavior.Effect.
			rng ^= rng >> 12
			rng ^= rng << 25
			rng ^= rng >> 27
			random := rng * 2685821657736338717
			draw[j] = days[(random>>32)*n>>32]
		}
		s := summarize(draw)
		if s.rhrDays == 0 {
			s.rhr = point.rhr
		}
		if s.zoneDays == 0 {
			s.zone = point.zone
		}
		terms := [inputCount]float64{AgeRHR(s.rhr), AgeSteps(s.steps), AgeSleep(s.sleep / 60), AgeZone(s.zone), 0, AgeRegularity(s.sd)}
		for j, c := range parts {
			if c.Value == nil {
				terms[j] = 0
			}
		}
		sample[i] = sumYears(terms, publishedWeights) + parts[vo2max].Years
	}
	slices.Sort(sample[:])
	lo, hi := sample[len(sample)*5/100], sample[len(sample)*95/100-1]
	return &model.RyftAgeInterval{Low: ageFromDelta(age, min(lo, delta)), High: ageFromDelta(age, max(hi, delta)), Level: 90}
}

func round(value, scale float64) float64 {
	return (math.Round(value*scale) + 0) / scale // canonical positive zero
}

func roundInterval(in *model.RyftAgeInterval) *model.RyftAgeInterval {
	if in == nil {
		return nil
	}
	return &model.RyftAgeInterval{Low: round(in.Low, 10), High: round(in.High, 10), Level: in.Level}
}

// roundComponents distributes whole tenths by largest remainder (D335).
func roundComponents(parts []model.RyftAgeComponent, delta float64) []model.RyftAgeComponent {
	out := slices.Clone(parts)
	var tenths [inputCount]int
	var remainders [inputCount]float64
	var order []int
	left := int(math.Round(delta * 10))
	for i, c := range out {
		if c.Value == nil {
			continue
		}
		raw := c.Years * 10
		tenths[i] = int(math.Floor(raw))
		remainders[i] = raw - float64(tenths[i])
		left -= tenths[i]
		order = append(order, i)
		scale := 10.0
		if i == steps || i == sleep || i == zone {
			scale = 1
		}
		value := round(*c.Value, scale)
		out[i].Value = &value
		if c.Expected != nil {
			expected := round(*c.Expected, 10)
			out[i].Expected = &expected
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case remainders[a] > remainders[b]:
			return -1
		case remainders[a] < remainders[b]:
			return 1
		default:
			return 0
		}
	})
	for i := range min(left, len(order)) {
		tenths[order[i]]++
	}
	for i := range out {
		out[i].Years = float64(tenths[i]) / 10
	}
	return out
}

// Rounded serves the headline in the API's units and precision.
func Rounded(in model.RyftAge) model.RyftAge {
	if in.Age == nil {
		return in
	}
	age, delta := round(*in.Age, 10), round(*in.Delta, 10)
	in.Age, in.Delta = &age, &delta
	in.Interval = roundInterval(in.Interval)
	in.Components = roundComponents(in.Components, *in.Delta)
	if in.Trend != nil {
		trend := round(*in.Trend, 10)
		in.Trend = &trend
	}
	return in
}

// Week converts a computed Sunday into the unrounded row stored for it.
func Week(in model.RyftAge, computedAt time.Time) model.RyftAgeWeek {
	return model.RyftAgeWeek{
		WeekEnd: in.Window.To, WindowFrom: in.Window.From, Status: in.Status,
		Age: *in.Age, ChronologicalAge: *in.ChronologicalAge, Delta: *in.Delta, Interval: in.Interval,
		Confidence: *in.Confidence, ValidWeeks: in.Window.ValidWeeks, FloorApplied: in.FloorApplied,
		Components: in.Components, ModelVersion: *in.ModelVersion, ComputedAt: computedAt.UTC().Truncate(time.Microsecond),
	}
}

// RoundedWeek serves a stored week with the same precision as the headline.
func RoundedWeek(in model.RyftAgeWeek) model.RyftAgeWeek {
	in.Components = roundComponents(in.Components, in.Delta)
	in.Age, in.Delta, in.Interval = round(in.Age, 10), round(in.Delta, 10), roundInterval(in.Interval)
	return in
}
