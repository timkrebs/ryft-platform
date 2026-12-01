package ryftage

import (
	"math"
	"testing"
)

func TestPublishedVectors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want float64
	}{
		{"worked resting HR", years(restingHR, AgeRHR(60)), 0},
		{"worked steps", years(steps, AgeSteps(9000)), -.610},
		{"worked sleep", years(sleep, AgeSleep(7)), 0},
		{"worked heart-zone minutes", years(zone, AgeZone(420)), -2.388},
		{"worked total", sumYears([6]float64{AgeRHR(60), AgeSteps(9000), AgeSleep(7), AgeZone(420)}, publishedWeights), -2.998},
		{"best case", sumYears([6]float64{0, AgeSteps(9000), 0, AgeZone(500)}, publishedWeights), -3.291},
		{"unit weights", sumYears([6]float64{0, AgeSteps(9000), 0, AgeZone(500)}, [6]float64{1, 1, 1, 1, 1, 1}), -5.135},
		{"68 bpm", years(restingHR, AgeRHR(68)), .435},
		{"4500 steps", years(steps, AgeSteps(4500)), 2.136},
		{"5.5 hours", years(sleep, AgeSleep(5.5)), .801},
		{"60 heart-zone minutes", years(zone, AgeZone(60)), 0},
		{"older total", sumYears([6]float64{AgeRHR(68), AgeSteps(4500), AgeSleep(5.5), AgeZone(60)}, publishedWeights), 3.372},
		{"8500 steps", years(steps, AgeSteps(8500)), -.305},
		{"200 heart-zone minutes", years(zone, AgeZone(200)), -1.247},
		{"younger total", sumYears([6]float64{AgeRHR(58), AgeSteps(8500), AgeSleep(7.2), AgeZone(200)}, publishedWeights), -1.552},
		{"65 bpm", years(restingHR, AgeRHR(65)), .272},
		{"70 bpm", years(restingHR, AgeRHR(70)), .544},
		{"80 bpm", years(restingHR, AgeRHR(80)), 1.279},
		{"90 bpm", years(restingHR, AgeRHR(90)), 2.015},
		{"6000 steps", years(steps, AgeSteps(6000)), 1.220},
		{"5 hours", years(sleep, AgeSleep(5)), 1.603},
		{"10 hours", years(sleep, AgeSleep(10)), 2.573},
		{"245 heart-zone minutes", years(zone, AgeZone(245)), -1.907},
		{"300 heart-zone minutes", years(zone, AgeZone(300)), -2.058},
		{"418 heart-zone minutes", years(zone, AgeZone(418)), -2.380},
		{"500 heart-zone minutes", years(zone, AgeZone(500)), -2.680},
		{"30 minutes SD", years(regularity, AgeRegularity(30)), 0},
		{"45 minutes SD", years(regularity, AgeRegularity(45)), .742},
		{"60 minutes SD", years(regularity, AgeRegularity(60)), 1.484},
		{"90 minutes SD", years(regularity, AgeRegularity(90)), 4.187},
		{"120 minutes SD", years(regularity, AgeRegularity(120)), 7.467},
		{"150 minutes SD", years(regularity, AgeRegularity(150)), 7.467},
		{"VO2 age 29 expected", expectedVO2(29, false, 75), 47.59},
		{"VO2 age 29 years", years(vo2max, AgeVO2(55, 29, false, 75)), -2.706},
		{"VO2 age 35 expected", expectedVO2(35, true, 60), 35.75},
		{"VO2 age 35 years", years(vo2max, AgeVO2(38, 35, true, 60)), -.822},
		{"VO2 age 45 expected", expectedVO2(45, false, 90), 37.15},
		{"VO2 age 45 years", years(vo2max, AgeVO2(40, 45, false, 90)), -1.041},
		{"age floor", ageFromDelta(19, -3), 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if math.Abs(tc.got-tc.want) > .005 {
				t.Errorf("got %.6f, want %.3f", tc.got, tc.want)
			}
		})
	}
}
