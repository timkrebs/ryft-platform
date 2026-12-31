package scoring

import (
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// The read of a day's overnight signals for the garmin-replay inventory (store.DayRule): loadNight's sleep span,
// its window and night source, and overnightMean's choice of one source. inventory_test.go pins each against the
// engine's own functions, so a drift fails there.

// InventoryHRV is chooseHRV's pick for a night (model 2026.12.5) as far as the night's own samples decide it: the
// source and method of the reading the day takes, an empty method without one (the source may be blank). A night with readings of both methods is
// not decided (decided false): chooseHRV then takes the method used on more of the 30 scored days before, which
// lives in daily_scores and is not the inventory's to read. Only HRVReading samples count, as in chooseHRV.
// inventory_test.go pins it against chooseHRV for Garmin-only, SDNN-only and mixed nights.
func InventoryHRV(sdnn, rmssd []model.Sample, sleepSource *string) (source, metric string, decided bool) {
	s, hasSD := OvernightSource(sdnn, sleepSource)
	r, hasRM := OvernightSource(hrvReadings(rmssd), sleepSource)
	switch {
	case hasSD && hasRM:
		return "", "", false
	case hasRM:
		return r, model.HRVRMSSD, true
	case hasSD:
		return s, model.HRVSDNN, true
	}
	return "", "", true
}

// DayStart is the start of a day the engine scores from (scoreSteps: DayBoundsIn's start).
func DayStart(day string, loc *time.Location) (time.Time, error) {
	start, _, err := DayBoundsIn(day, loc)
	return start, err
}

// OvernightSpan is the sleep loadNight reads for the day that starts at d: the segments ending from the start of
// yesterday's sleep window to the end of today's.
func OvernightSpan(d time.Time) (from, to time.Time) {
	from, _ = DaySleepWindow(scoringDayOffset(d, -1))
	_, to = DaySleepWindow(d)
	return from, to
}

// OvernightOf is loadNight's window for the overnight signals of the day that starts at d and the night's source
// (nil without a night), from the segments OvernightSpan(d) holds, in start order.
func OvernightOf(segs []model.SleepSegment, d time.Time) (from, to time.Time, sleepSource *string) {
	n := splitSleep(segs, d)
	from, to = overnightWindow(n.sleep, d)
	return from, to, n.sleepSource
}

// OvernightSource is the source overnightMean averages for one signal's samples: the night's source when it has a
// reading, else the one with most readings, a tie to the name that sorts first. The found flag distinguishes an
// empty source name from no reading (a value of zero or less is no reading). It repeats overnightMean's pick (TestOvernightSourceIsOvernightMeans).
func OvernightSource(xs []model.Sample, sleepSource *string) (source string, found bool) {
	count := map[string]int{}
	for _, x := range xs {
		if x.Value > 0 {
			count[x.Source]++
		}
	}
	if sleepSource != nil && count[*sleepSource] > 0 {
		return *sleepSource, true
	}
	best, most := "", 0
	for source, n := range count {
		if n > most || n == most && source < best {
			best, most = source, n
		}
	}
	return best, most > 0
}
