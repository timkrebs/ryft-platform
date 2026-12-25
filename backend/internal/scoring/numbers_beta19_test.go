package scoring

import (
	"math"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// Beta 19 proof, the numbers matrix (docs/work/2026-12-25-beta19-proof/numbers.md §1–§2): the sleep windows around
// the 2027 European clock changes, strain bounds at extreme load, and active energy from two devices.

// TestBeta19BerlinSleepWindowsTile2027: in Europe/Berlin around 28 March 2027 (02:00 skipped) and 31 October 2027
// (02:00 repeated), each day's sleep window ends exactly where the next one begins, the night and nap windows meet at
// 13:00 and 10:00 inside the day, and every cutoff is at its documented clock time.
func TestBeta19BerlinSleepWindowsTile2027(t *testing.T) {
	for _, first := range []string{"2027-03-26", "2027-10-29"} {
		start, _ := time.Parse(dayLayout, first)
		for k := 0; k < 4; k++ {
			day := start.AddDate(0, 0, k).Format(dayLayout)
			next := start.AddDate(0, 0, k+1).Format(dayLayout)
			d, _, err := DayBoundsIn(day, berlin)
			if err != nil {
				t.Fatal(err)
			}
			dn, _, err := DayBoundsIn(next, berlin)
			if err != nil {
				t.Fatal(err)
			}
			_, to := DaySleepWindow(d)
			from, _ := DaySleepWindow(dn)
			if !to.Equal(from) {
				t.Errorf("%s: the sleep window ends at %s, %s's begins at %s", day, to.In(berlin), next, from.In(berlin))
			}
			nightFrom, nightTo := NightWindow(d)
			napFrom, napTo := NapWindow(d)
			if !nightFrom.Before(nightTo) || !napFrom.Before(nightTo) || !nightTo.Before(napTo) {
				t.Errorf("%s: night %s–%s, naps %s–%s out of order", day, nightFrom.In(berlin), nightTo.In(berlin), napFrom.In(berlin), napTo.In(berlin))
			}
			for _, cut := range []struct {
				at         time.Time
				date, hour int
			}{{nightFrom, -1, 20}, {nightTo, 0, 13}, {napFrom, 0, 10}, {napTo, 0, 20}} {
				want := time.Date(d.Year(), d.Month(), d.Day()+cut.date, cut.hour, 0, 0, 0, berlin)
				if !cut.at.Equal(want) {
					t.Errorf("%s: cutoff %s, want %02d:00 on day %+d", day, cut.at.In(berlin), cut.hour, cut.date)
				}
			}
		}
	}
}

// TestBeta19BerlinNightAcrossClockChange2027: a night 23:00 → 07:00 local Berlin across a clock change is the night of
// the day it ends on and of no other day, with the hours actually slept: 7 h on 28 March 2027 (an hour skipped),
// 9 h on 31 October 2027 (an hour repeated), never the 8 h the wall clock suggests.
func TestBeta19BerlinNightAcrossClockChange2027(t *testing.T) {
	for _, c := range []struct {
		name       string
		bed, wake  time.Time
		days       []string // the day before, the wake day, the day after
		wantAsleep int
	}{
		{
			"spring_2027-03-28",
			time.Date(2027, 3, 27, 23, 0, 0, 0, berlin), time.Date(2027, 3, 28, 7, 0, 0, 0, berlin),
			[]string{"2027-03-27", "2027-03-28", "2027-03-29"}, 420,
		},
		{
			"autumn_2027-10-31",
			time.Date(2027, 10, 30, 23, 0, 0, 0, berlin), time.Date(2027, 10, 31, 7, 0, 0, 0, berlin),
			[]string{"2027-10-30", "2027-10-31", "2027-11-01"}, 540,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := int(c.wake.Sub(c.bed).Minutes()); got != c.wantAsleep {
				t.Fatalf("fixture: %s → %s is %d min, want %d", c.bed, c.wake, got, c.wantAsleep)
			}
			segs := []model.SleepSegment{nseg(c.bed, c.wake, model.SleepCore)}
			nights := 0
			for k, day := range c.days {
				d, _, err := DayBoundsIn(day, berlin)
				if err != nil {
					t.Fatal(err)
				}
				n := splitSleep(segs, d)
				if n.napMin != 0 || n.napYesterday != 0 {
					t.Errorf("%s: nap %d, credit %d; the night is no nap", day, n.napMin, n.napYesterday)
				}
				if n.sleep.AsleepMin > 0 {
					nights++
				}
				if k == 1 {
					if n.sleep.AsleepMin != c.wantAsleep {
						t.Errorf("%s: night %d min asleep, want %d", day, n.sleep.AsleepMin, c.wantAsleep)
					}
					if !n.sleep.Start.Equal(c.bed) || !n.sleep.End.Equal(c.wake) {
						t.Errorf("%s: night %s–%s, want %s–%s", day, n.sleep.Start, n.sleep.End, c.bed, c.wake)
					}
				} else if n.sleep.AsleepMin != 0 {
					t.Errorf("%s: night %d min asleep; the night belongs to %s only", day, n.sleep.AsleepMin, c.days[1])
				}
			}
			if nights != 1 {
				t.Errorf("the night appears on %d days, want exactly 1", nights)
			}
		})
	}
}

// TestBeta19StrainStaysOnTheScaleAtExtremeLoad: strain is 0..21 (API.md, DailyScore.strain) however large the load:
// the TRIMP compression, a full day at maximum heart rate, a workout with an attached session's muscular load, and a
// day's heart-rate plus muscular load (strainScore) all stay on the scale, and more load never lowers it.
func TestBeta19StrainStaysOnTheScaleAtExtremeLoad(t *testing.T) {
	onScale := func(name string, s float64) {
		t.Helper()
		if math.IsNaN(s) || s < 0 || s > 21 {
			t.Errorf("%s: strain %v, want 0..21", name, s)
		}
	}
	if got := StrainFromTRIMP(0); got != 0 {
		t.Errorf("StrainFromTRIMP(0) = %v, want 0", got)
	}
	prev := 0.0
	for _, trimp := range []float64{0, 1, 80, 1e3, 1e4, 1e6, 1e9, math.MaxFloat64} {
		s := StrainFromTRIMP(trimp)
		onScale("TRIMP", s)
		if s < prev {
			t.Errorf("StrainFromTRIMP(%g) = %v, below %v at a smaller load", trimp, s, prev)
		}
		prev = s
	}
	if got := StrainFromTRIMP(1e6); got != 21 {
		t.Errorf("StrainFromTRIMP(1e6) = %v, want the top of the scale, 21", got)
	}

	// 24 h of one-minute samples at maximum heart rate.
	start := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	var pts []HRPoint
	for k := 0; k <= 24*60; k++ {
		pts = append(pts, HRPoint{T: start.Add(time.Duration(k) * time.Minute), BPM: 200})
	}
	hr := Strain(pts, 50, 200, nil)
	if hr.TRIMP < 1e3 {
		t.Fatalf("fixture: a day at maximum HR has TRIMP %v, want an extreme load", hr.TRIMP)
	}
	onScale("Strain, 24 h at max HR", hr.Score)
	onScale("LoadFromAverage, 24 h at max HR", LoadFromAverage(200, 50, 200, 24*time.Hour, nil).Score)

	muscular := 1e6
	onScale("strainOf, workout + muscular 1e6", strainOf(hr, model.Workout{MuscularLoad: &muscular}))
	for _, c := range []struct {
		name     string
		hr       StrainResult
		muscular float64
	}{
		{"muscular only 1e6", StrainResult{}, 1e6},
		{"HR 24 h + muscular 1e6", hr, 1e6},
		{"HR 24 h only", hr, 0},
	} {
		score, _ := strainScore(c.hr, strengthDay{TRIMP: c.muscular})
		if score == nil {
			t.Errorf("%s: no strain", c.name)
			continue
		}
		onScale("strainScore, "+c.name, *score)
	}
}

// TestBeta19DayTotalCountsActiveEnergyOnce: a watch and a phone that both report the same hour's active energy count
// once (one source per hour, the one with more samples), not summed; an hour only the phone saw still counts. This is
// the function behind DailyScore.active_kcal (Engine.activity → dayTotal → DayTotal).
func TestBeta19DayTotalCountsActiveEnergyOnce(t *testing.T) {
	at := time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)
	var day []model.Sample
	// 09:00–10:00: the watch 12 × 5 kcal = 60, the phone 4 × 16 kcal = 64 for the same walk.
	day = append(day, series(model.SampleActiveEnergy, "Watch", at, 12, 5*time.Minute, 5)...)
	day = append(day, series(model.SampleActiveEnergy, "iPhone", at, 4, 15*time.Minute, 16)...)
	if got := DayTotal(day); got != 60 {
		t.Errorf("one shared hour: DayTotal = %d kcal, want the watch's 60, not the sum 124", got)
	}
	// 10:00–11:00: only the phone (the watch charging), 3 × 10.2 kcal.
	day = append(day, series(model.SampleActiveEnergy, "iPhone", at.Add(time.Hour), 3, 20*time.Minute, 10.2)...)
	if got := DayTotal(day); got != 60+31 {
		t.Errorf("DayTotal = %d kcal, want the watch's 60 + the phone's 31", got)
	}
	// Steps in the same hours are their own type and do not change who wins the active energy.
	day = append(day, series(model.SampleSteps, "iPhone", at, 30, 2*time.Minute, 100)...)
	var energy []model.Sample
	for _, x := range DedupSources(day) {
		if x.Type == model.SampleActiveEnergy {
			energy = append(energy, x)
		}
	}
	if got := DayTotal(energy); got != 91 {
		t.Errorf("with steps in the hour: active energy %d kcal, want 91", got)
	}
}
