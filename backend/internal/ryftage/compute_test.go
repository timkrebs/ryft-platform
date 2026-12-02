package ryftage

import (
	"math"
	"testing"
	"time"
)

func TestBootstrapPercentilesAreDeterministic(t *testing.T) {
	in := windowInputs(13, 7)
	for i := range WindowDays {
		day := sunday.AddDate(0, 0, i-90)
		d := sampleDay(day)
		d.Steps, d.Night.Minutes = 6000+23*i, 310+i%96
		mid := day.Add(time.Duration(19*i%181-90) * time.Minute)
		d.Night.Start, d.Night.End = mid.Add(-3*time.Hour), mid.Add(3*time.Hour)
		d.RestingHR, d.ZoneMinutes = nil, nil
		if i%5 == 0 {
			d.RestingHR = ptr(float64(62 + i%12))
		}
		if i%3 != 0 {
			d.ZoneMinutes = ptr(20 + i%60)
		}
		in.Days[day.Format(time.DateOnly)] = d
	}
	out := in.Evaluate(account, sunday, FirstZoneModel, true)
	// Fixed reference from the date-ordered draws, including the sample SD.
	for _, pair := range [][2]float64{
		{*out.Age, 36.144416977776}, {out.Interval.Low, 35.837320177433}, {out.Interval.High, 36.445527741161},
	} {
		if math.Abs(pair[0]-pair[1]) > 1e-9 {
			t.Errorf("got %.12f, want %.12f", pair[0], pair[1])
		}
	}
	repeat := in.Evaluate(account, sunday, FirstZoneModel, false)
	if *out.Interval != *repeat.Interval || out.Interval.Level != 90 {
		t.Fatal("the interval must stay identical between headline and history")
	}
}
