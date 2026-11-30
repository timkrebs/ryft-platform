package ryftage

import (
	"cmp"
	"math"
	"slices"

	"github.com/timkrebs/ryft/internal/model"
)

type option struct {
	part                 int
	target, gain, effort float64
}

func spread(values []float64, floor float64) float64 {
	if len(values) < 2 {
		return floor
	}
	var mean, m2 float64
	for i, x := range values {
		diff := x - mean
		mean += diff / float64(i+1)
		m2 += diff * (x - mean)
	}
	return max(floor, math.Sqrt(m2/float64(len(values)-1)))
}

func optionFor(input int, current, unit float64) (option, bool) {
	var plateau, resolution float64
	var mapping func(float64) float64
	switch input {
	case steps:
		plateau, resolution, mapping = 9000, 100, AgeSteps
	case zone:
		plateau, resolution, mapping = 500, 5, AgeZone
	case sleep:
		mapping = func(minutes float64) float64 { return AgeSleep(minutes / 60) }
		resolution = 5
		switch {
		case current < 360:
			plateau = 360
		case current > 540:
			plateau = 540
		default:
			return option{}, false
		}
	}
	direction := 1.0
	if input == sleep && current > plateau {
		direction = -1
	}
	if direction*(plateau-current) <= 0 {
		return option{}, false
	}
	for n := 1; ; n++ {
		target := current + direction*float64(n)*unit
		target = math.Round(target/resolution) * resolution
		if direction*(target-plateau) > 0 {
			target = plateau
		}
		gain := years(input, mapping(current)-mapping(target))
		if gain >= .1 {
			return option{input, target, gain, math.Abs(target-current) / unit}, true
		}
		if target == plateau {
			return option{}, false
		}
	}
}

func options(blocks [][]Day, parts []model.RyftAgeComponent, age float64) []model.RyftAgeOption {
	var perWeek [inputCount][]float64
	for _, days := range blocks {
		w := summarize(days)
		perWeek[steps] = append(perWeek[steps], w.steps)
		perWeek[sleep] = append(perWeek[sleep], w.sleep)
		if w.zoneDays > 0 {
			perWeek[zone] = append(perWeek[zone], w.zone)
		}
	}
	// Start in the final tie order; the stable sort keeps exact ties (D335).
	var ranked []option
	for _, input := range []struct {
		part  int
		floor float64
	}{{steps, 500}, {zone, 30}, {sleep, 15}} {
		c := parts[input.part]
		if c.Value == nil {
			continue
		}
		if o, ok := optionFor(input.part, *c.Value, spread(perWeek[input.part], input.floor)); ok {
			ranked = append(ranked, o)
		}
	}
	slices.SortStableFunc(ranked, func(a, b option) int {
		if order := cmp.Compare(b.gain/b.effort, a.gain/a.effort); order != 0 {
			return order
		}
		return cmp.Compare(b.gain, a.gain)
	})
	out := make([]model.RyftAgeOption, 0, len(ranked))
	for _, o := range ranked {
		c := parts[o.part]
		gain := round(o.gain, 10)
		out = append(out, model.RyftAgeOption{
			Input: c.Input, Current: round(*c.Value, 1), Target: o.target, Unit: c.Unit,
			YearsGained: gain, Age: round(max(18, round(age, 10)-gain), 10),
		})
	}
	return out
}
