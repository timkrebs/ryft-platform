package scoring

import (
	"time"

	"github.com/timkrebs/ryft/internal/localday"
)

// DayStartIn is the first instant of the civil date year-month-day in loc.
func DayStartIn(year int, month time.Month, day int, loc *time.Location) time.Time {
	return localday.DayStartIn(year, month, day, loc)
}

// DayBoundsIn is the local date day ("2006-01-02") in loc as the half-open [start, end): DayStartIn of the date
// and of the next. A skipped midnight starts the day at the transition, not an hour early on the date before.
func DayBoundsIn(day string, loc *time.Location) (start, end time.Time, err error) {
	d, err := time.Parse(dayLayout, day)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return DayStartIn(d.Year(), d.Month(), d.Day(), loc), DayStartIn(d.Year(), d.Month(), d.Day()+1, loc), nil
}
