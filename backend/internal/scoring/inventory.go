package scoring

import (
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// The read of a day's overnight signals for the garmin-replay inventory (store.DayRule): loadNight's sleep span,
// its window and night source, and overnightMean's choice of one source. inventory_test.go pins each against the
// engine's own functions, so a drift fails there.

// InventoryHRVType is the HRV type the inventory treats as the day's: SDNN until D468 step 4 (#497) brings RMSSD
// in. inventory_test.go asserts it equals nightHRVType, so whichever of this and #497 merges second fails to
// compile or pass its tests and must adapt this constant.
const InventoryHRVType = model.SampleHRVSDNN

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
