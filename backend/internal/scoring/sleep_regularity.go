package scoring

import (
	"math"
	"time"
)

const clockMinutes = 1440

// Night is a main sleep window in wall-clock minutes from its wake day's midnight.
type Night struct {
	Start, End int
}

// ParseNight places each endpoint on the clock represented by its stored offset.
func ParseNight(day, start, end string) (Night, bool) {
	midnight, dayErr := time.Parse(time.DateOnly, day)
	bed, startErr := time.Parse(time.RFC3339, start)
	wake, endErr := time.Parse(time.RFC3339, end)
	if dayErr != nil || startErr != nil || endErr != nil {
		return Night{}, false
	}
	minute := func(t time.Time) int {
		// Treat the local calendar and clock as UTC coordinates for subtraction.
		local := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
		return int(local.Sub(midnight) / time.Minute)
	}
	n := Night{Start: minute(bed), End: minute(wake)}
	return n, n.End > n.Start
}

// SleepRegularity approximates SRI from up to seven consecutive pairs of nights (D331).
func SleepRegularity(day string, nights map[string]Night) *int {
	end, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil
	}
	pairs, mismatch := 0, 0
	a := nights[end.AddDate(0, 0, -7).Format(time.DateOnly)]
	for offset := -6; offset <= 0; offset++ {
		b := nights[end.AddDate(0, 0, offset).Format(time.DateOnly)]
		if a.End > a.Start && b.End > b.Start {
			overlap := max(0, min(a.End, b.End)-max(a.Start, b.Start))
			mismatch += min(clockMinutes, (a.End-a.Start)+(b.End-b.Start)-2*overlap)
			pairs++
		}
		a = b
	}
	if pairs < 4 {
		return nil
	}
	// Algebraically 200 * mean(agreement) - 100. Form the numerator in
	// integers so a half-minute tie cannot move across the rounding boundary.
	denominator := clockMinutes * pairs
	value := int(math.Round(float64(100*denominator-200*mismatch) / float64(denominator)))
	value = min(100, max(0, value))
	return &value
}

type midpointMean struct {
	sin, cos float64
	count    int
}

func (m *midpointMean) add(n Night) {
	mid := math.Mod(float64(n.Start)+float64(n.End-n.Start)/2, clockMinutes)
	if mid < 0 {
		mid += clockMinutes
	}
	sin, cos := math.Sincos(mid * 2 * math.Pi / clockMinutes)
	m.sin += sin
	m.cos += cos
	m.count++
}

func (m midpointMean) angle(minCount int) (float64, bool) {
	if m.count < minCount || math.Hypot(m.sin, m.cos)/float64(m.count) < 1e-6 {
		return 0, false
	}
	return math.Atan2(m.sin, m.cos), true
}

// SocialJetlag measures the distance between the weekend and weekday circular
// mean sleep midpoints over the 28 nights ending on day (D331).
func SocialJetlag(day string, nights map[string]Night) *int {
	end, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil
	}
	var weekday, weekend midpointMean
	for offset := -27; offset <= 0; offset++ {
		d := end.AddDate(0, 0, offset)
		n := nights[d.Format(time.DateOnly)]
		if n.End <= n.Start {
			continue
		}
		switch d.Weekday() {
		case time.Saturday, time.Sunday:
			weekend.add(n)
		default:
			weekday.add(n)
		}
	}
	a, aOK := weekday.angle(5)
	b, bOK := weekend.angle(2)
	if !aOK || !bOK {
		return nil
	}
	d := math.Abs(a-b) * clockMinutes / (2 * math.Pi)
	// Keep half-minute ties from rounding down due to trigonometric noise.
	value := int(math.Round(min(d, clockMinutes-d) + 1e-10))
	return &value
}
