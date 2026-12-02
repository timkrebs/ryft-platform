package ryftage

import "math"

const (
	restingHR = iota
	steps
	sleep
	zone
	vo2max
	regularity
	inputCount
)

var publishedWeights = [inputCount]float64{0.7066, 0.4773, 0.8790, 0.6950, 1, 1}

// AgeRHR returns the resting heart-rate term as ln R (D333).
func AgeRHR(bpm float64) float64 {
	switch {
	case bpm <= 60:
		return 0
	case bpm <= 70:
		return (bpm - 60) / 10 * math.Log(1.08)
	default:
		return math.Log(1.08) + (bpm-70)/20*(math.Log(1.33)-math.Log(1.08))
	}
}

// AgeSteps returns the daily steps term as ln R (D333).
func AgeSteps(count float64) float64 {
	return (min(count, 9000) - 8000) / 1000 * math.Log(0.88)
}

// AgeSleep returns the main-night sleep term as ln R (D333).
func AgeSleep(hours float64) float64 {
	switch {
	case hours < 6:
		return (6 - hours) * math.Log(1.20)
	case hours > 9:
		return (hours - 9) * math.Log(1.34)
	default:
		return 0
	}
}

type knot struct{ x, lnR float64 }

func interpolate(x float64, knots [4]knot) float64 {
	if x <= knots[0].x {
		return knots[0].lnR
	}
	for i, hi := range knots[1:] {
		if x <= hi.x {
			lo := knots[i]
			return lo.lnR + (x-lo.x)/(hi.x-lo.x)*(hi.lnR-lo.lnR)
		}
	}
	return knots[len(knots)-1].lnR
}

var zoneKnots = [4]knot{{115, 0}, {245, math.Log(.76)}, {418, math.Log(.71)}, {500, math.Log(.68)}}
var regularityKnots = [4]knot{{30, 0}, {60, math.Log(1.16)}, {90, math.Log(1.52)}, {120, math.Log(2.11)}}

// AgeZone returns the weekly heart-zone minutes term as ln R (D333).
func AgeZone(minutes float64) float64 { return interpolate(minutes, zoneKnots) }

// AgeRegularity returns the sleep midpoint sample SD term as ln R (D333).
func AgeRegularity(minutes float64) float64 { return interpolate(minutes, regularityKnots) }

func expectedVO2(age int, female bool, kg float64) float64 {
	expected := 79.9 - .39*float64(age) - .127*kg*2.2046226
	if female {
		expected -= 13.7
	}
	return expected
}

// AgeVO2 returns the VO₂max term as ln R (D333).
func AgeVO2(measured float64, age int, female bool, kg float64) float64 {
	return (measured - expectedVO2(age, female, kg)) / 3.5 * math.Log(.88)
}

func years(input int, lnR float64) float64 { return 10 * publishedWeights[input] * lnR }

func sumYears(terms, weights [inputCount]float64) float64 {
	var sum float64
	for i, term := range terms {
		sum += 10 * weights[i] * term
	}
	return sum
}

func ageFromDelta(chronological int, delta float64) float64 {
	return max(18, float64(chronological)+delta)
}
