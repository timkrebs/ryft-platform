package ryftage

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// TestAuditBlindVectors pins the vectors of the metrics audit, part B (RFT-173,
// docs/work/2026-12-01-metrics-audit/findings-b-body.md): each value was computed
// blind by a second reader from docs/RYFT_AGE.md section 3 alone and agrees with
// these functions to four decimals. They add the edges the published vectors do
// not reach: just below each threshold, between every pair of knots, and past
// every cap.
func TestAuditBlindVectors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want float64
	}{
		{"59.9 bpm", years(restingHR, AgeRHR(59.9)), 0},
		{"75 bpm", years(restingHR, AgeRHR(75)), .9116},
		{"120 bpm, no cap", years(restingHR, AgeRHR(120)), 4.2220},
		{"0 steps, no floor", years(steps, AgeSteps(0)), 4.8812},
		{"7999 steps", years(steps, AgeSteps(7999)), .0006},
		{"8000 steps", years(steps, AgeSteps(8000)), 0},
		{"12000 steps, flat from 9000", years(steps, AgeSteps(12000)), -.6101},
		{"3 hours", years(sleep, AgeSleep(3)), 4.8078},
		{"6 hours", years(sleep, AgeSleep(6)), 0},
		{"9 hours", years(sleep, AgeSleep(9)), 0},
		{"9.25 hours", years(sleep, AgeSleep(9.25)), .6431},
		{"0 heart-zone minutes", years(zone, AgeZone(0)), 0},
		{"114 heart-zone minutes", years(zone, AgeZone(114)), 0},
		{"180 heart-zone minutes", years(zone, AgeZone(180)), -.9537},
		{"331.5 heart-zone minutes", years(zone, AgeZone(331.5)), -2.1438},
		{"459 heart-zone minutes", years(zone, AgeZone(459)), -2.5303},
		{"600 heart-zone minutes, flat from 500", years(zone, AgeZone(600)), -2.6804},
		{"SD 0", years(regularity, AgeRegularity(0)), 0},
		{"SD 29", years(regularity, AgeRegularity(29)), 0},
		{"SD 75", years(regularity, AgeRegularity(75)), 2.8357},
		{"SD 105", years(regularity, AgeRegularity(105)), 5.8270},
		{"SD 200, capped at 120", years(regularity, AgeRegularity(200)), 7.4669},
		{"mixed total", sumYears([6]float64{AgeRHR(72), AgeSteps(10500), AgeSleep(9.5), AgeZone(260)}, publishedWeights), -.5813},
		{"VO2 female 62, 82.5 kg, expected", expectedVO2(62, true, 82.5), 18.9211},
		{"VO2 female 62, 82.5 kg, 21.3 measured", years(vo2max, AgeVO2(21.3, 62, true, 82.5)), -.8689},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if math.Abs(tc.got-tc.want) > 5e-5 {
				t.Errorf("got %.6f, want %.4f", tc.got, tc.want)
			}
		})
	}
}

// TestComponentsAlwaysSumToDelta checks, over seeded random windows, what RYFT_AGE.md promises of every result: the
// raw components sum to the delta, the shown components (tenths) sum exactly to the shown delta, a missing input has
// no value, no source and 0 years and is reported as missing, the age is never below 18, and the range holds the age.
func TestComponentsAlwaysSumToDelta(t *testing.T) {
	r := rand.New(rand.NewPCG(173, 2))
	checked := 0
	for trial := range 300 {
		in := Inputs{Profile: Profile{BirthYear: 1950 + r.IntN(57), BodyConsent: r.IntN(2) == 0}, Days: map[string]Day{}}
		if r.IntN(2) == 0 {
			in.Profile.Sex = []string{"female", "male", "unspecified"}[r.IntN(3)]
		}
		if r.IntN(3) > 0 {
			in.Profile.WeightKG = ptr(45 + 70*r.Float64())
		}
		for i := range WindowDays {
			if r.IntN(4) == 0 {
				continue
			}
			date := sunday.AddDate(0, 0, -i)
			d := Day{Steps: r.IntN(16000)}
			if r.IntN(8) > 0 {
				mid := date.Add(time.Duration(r.IntN(360)-180) * time.Minute)
				length := time.Duration(180+r.IntN(500)) * time.Minute
				d.Night = &Night{Minutes: int(length.Minutes()), Start: mid.Add(-length / 2), End: mid.Add(length / 2), CheckIn: r.IntN(5) == 0}
			}
			if r.IntN(3) > 0 {
				d.RestingHR = ptr(45 + 50*r.Float64())
			}
			if r.IntN(3) > 0 {
				d.ZoneMinutes, d.AllHR, d.AwakeHR = ptr(r.IntN(150)), 200+r.IntN(900), r.IntN(700)
			}
			in.Days[date.Format(time.DateOnly)] = d
		}
		if r.IntN(2) == 0 {
			in.VO2 = []Reading{{Day: "2026-11-01", At: time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC), Value: 20 + 40*r.Float64()}}
		}
		raw := in.Evaluate(account, sunday, "v", true)
		if raw.Age == nil {
			continue
		}
		var sum float64
		for _, c := range raw.Components {
			sum += c.Years
			if c.Quality == "missing" && (c.Value != nil || c.Source != nil || c.Years != 0 || c.State != "missing") {
				t.Fatalf("trial %d: a missing input carries a value: %+v", trial, c)
			}
		}
		if math.Abs(sum-*raw.Delta) > 1e-9 || *raw.Age < 18 {
			t.Fatalf("trial %d: components %.9f, delta %.9f, age %.3f", trial, sum, *raw.Delta, *raw.Age)
		}
		shown := Rounded(raw)
		tenths := 0
		for _, c := range shown.Components {
			tenths += int(math.Round(c.Years * 10))
		}
		if tenths != int(math.Round(*shown.Delta*10)) {
			t.Fatalf("trial %d: shown components %d tenths, shown delta %.1f", trial, tenths, *shown.Delta)
		}
		if shown.Interval.Low > *shown.Age || shown.Interval.High < *shown.Age || shown.Interval.Low < 18 {
			t.Fatalf("trial %d: range %+v does not hold the age %.1f", trial, *shown.Interval, *shown.Age)
		}
		checked++
	}
	if checked < 250 {
		t.Fatalf("only %d of 300 trials gave an age", checked)
	}
}
