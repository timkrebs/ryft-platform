package scoring

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Recovery z-scores overnight signals against this person's own baseline.
// Usual readings give about 50 per signal. With usual sleep, red generally
// takes several signals well over one SD worse together (logistic(-1.6) ≈ 13).
// B weights resting HR and sleep equally, so red needs both high resting HR
// and a short night. Allow 10% low days for noise, but never five in seven
// after calibration. The RL D.2 SQL includes days still calibrating too.
func TestLowBandPersonas(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, loc)
	for _, p := range []struct {
		name           string
		seed           uint64
		hrv, rhr, resp float64
		wakeHour       int
	}{
		{"A_low_HRV", 1, 20, 62, 15, 7},
		{"B_no_HRV", 2, 0, 58, 0, 7},
		{"C_shifted_sleep", 3, 45, 55, 14, 10},
	} {
		t.Run(p.name, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(20260105, p.seed))
			jitter := func() time.Duration { return time.Duration(rng.IntN(51)-25) * time.Minute }
			// loadNight rounds the overnight means and the latest resting HR to tenths.
			tenth := func(v float64) *float64 { return new(math.Round(v*10) / 10) }
			night := func(d time.Time) []model.SleepSegment {
				// The default base is 460 min, also where the weekly learned
				// base settles when that is the person's usual qualifying sleep.
				asleep := int(math.Round(clamp(460+45*rng.NormFloat64(), 300, 600)))
				awake := 15 + rng.IntN(16)
				// Jitter both clocks together and split the duration change
				// between bedtime and wake time around the usual midpoint.
				mid := d.Add(time.Duration(p.wakeHour-4)*time.Hour + jitter())
				bed := mid.Add(-time.Duration((asleep+awake)/2) * time.Minute)
				latency := seg("synthetic", model.SleepAwake, bed, awake)
				return []model.SleepSegment{latency, seg("synthetic", model.SleepAsleep, latency.End, asleep)}
			}

			prev := night(start.AddDate(0, 0, -1))
			var hist []store.History
			var days, run, longest, sum int
			minScore := 100
			var lowDates []int
			for i := range 60 {
				d := start.AddDate(0, 0, i)
				day := d.Format(dayLayout)
				curr := night(d)
				n := splitSleep(append(prev, curr...), d)
				prev = curr
				if extra := InBedMinutes(n.sleep) - n.sleep.AsleepMin; extra < 15 || extra > 30 || n.sleep.InBedOnly {
					t.Fatalf("%s: want measured sleep with 15–30 extra minutes in bed", day)
				}
				n.rhr = tenth(p.rhr + 2.5*rng.NormFloat64())
				if p.hrv != 0 {
					n.hrv = tenth(p.hrv * math.Exp(0.15*rng.NormFloat64()))
					n.resp = tenth(p.resp + 0.5*rng.NormFloat64())
				}
				b := baselines(hist, n.sleep, d)
				s := sleepNeed(460, hist, b, n, d)
				rec := recoveryOf(n, b, s.performance)
				if s.performance == nil || rec.Score < 1 {
					t.Fatalf("%s: missing sleep or recovery", day)
				}

				// One row every day, newest first, so the last 30 rows are
				// exactly ScoreHistory's 30 preceding calendar dates.
				sleep := sleepNight(day, n.sleep, s.performance)
				h := store.History{
					Day: day, HRV: n.hrv, RHR: n.rhr, RespRate: n.resp, HasData: true,
					Strain: tenth(6 + 4*rng.Float64()), Recovery: &rec.Score,
					SleepNeedMin: new(s.need.Total()), SleepActualMin: sleep.TotalMin, NapMin: &n.napMin,
					SleepStart: sleep.Start, SleepEnd: sleep.End,
					Efficiency: new(SleepEfficiency(*sleep.TotalMin, *sleep.InBedMin)),
				}
				hist = append([]store.History{h}, hist[:min(len(hist), baselineDays-1)]...)

				logLowBandDay(t, day, rec)

				ready := !rec.Calibrating
				if p.hrv == 0 {
					_, _, reason := calibration(n, b)
					want := model.CalibratingShortHistory
					if i >= MinBaselineDays {
						want = model.CalibratingNoHRV
					}
					if !rec.Calibrating || deref(reason) != want {
						t.Errorf("%s: calibrating=%t reason=%q, want true and %q", day, rec.Calibrating, deref(reason), want)
					}
					ready = b.rhrBase.N >= MinBaselineDays
				}
				if !ready {
					continue
				}
				days++
				sum += rec.Score
				minScore = min(minScore, rec.Score)
				if rec.Score < 34 {
					run++
					longest = max(longest, run)
					lowDates = append(lowDates, i)
					// The last five lows fit in one week if their dates span at most six days.
					if n := len(lowDates); n >= 5 && i-lowDates[n-5] < 7 {
						t.Errorf("%s: at least five low days in seven", day)
					}
				} else {
					run = 0
				}
			}
			if days != 60-MinBaselineDays {
				t.Fatalf("got %d days after calibration, want %d", days, 60-MinBaselineDays)
			}
			lows := len(lowDates)
			t.Logf("days after calibration=%d low days=%d share=%.2f%% longest low run=%d mean=%.2f min=%d",
				days, lows, 100*float64(lows)/float64(days), longest, float64(sum)/float64(days), minScore)
			if lows*10 > days {
				t.Errorf("%d of %d days low, exceeds 10%%", lows, days)
			}
		})
	}
}

func logLowBandDay(t *testing.T, day string, rec RecoveryResult) {
	t.Helper()
	band, driver := "yellow", ""
	switch {
	case rec.Score < 34:
		band = "red"
		// Compare only component scores, in fixed order to break ties. Exclude raw z-scores.
		for _, key := range []string{"hrv_score", "rhr_score", "resp_score", "sleep_score"} {
			if v, ok := rec.Components[key]; ok && (driver == "" || v < rec.Components[driver]) {
				driver = key
			}
		}
		driver = " driver=" + driver
	case rec.Score >= 67:
		band = "green"
	}
	t.Logf("%s score=%d band=%s calibrating=%t%s", day, rec.Score, band, rec.Calibrating, driver)
}
