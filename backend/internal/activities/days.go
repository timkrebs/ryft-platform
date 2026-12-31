package activities

import (
	"errors"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// loadZone loads an IANA zone; the empty name and "Local" (the host's zone) are not one.
func loadZone(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, errors.New("activities: timezone must be an IANA zone")
	}
	return time.LoadLocation(name)
}

// Days is §5. pauses == nil means unknown, a non-nil empty slice means none. The days are the local calendar days
// of timezone that [start, end) touches, each midnight from the zone rules of that date (DST-aware, never
// start + 24 h). One day carries activeSec. Several days: each day's share is its part of the window minus the
// pauses on it; with pauses unknown and activeSec below the elapsed time every share is null (unknown).
func Days(start, end time.Time, timezone string, pauses []model.ActivityPause, activeSec int) ([]model.ActivityDay, error) {
	loc, err := loadZone(timezone)
	if err != nil {
		return nil, err
	}
	if !start.Before(end) {
		return nil, errors.New("activities: end must be after start")
	}
	type span struct {
		day        string
		from, till time.Time
	}
	var spans []span
	local := start.In(loc)
	for dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc); dayStart.Before(end); {
		next := time.Date(dayStart.Year(), dayStart.Month(), dayStart.Day()+1, 0, 0, 0, 0, loc)
		spans = append(spans, span{day: dayStart.Format(time.DateOnly), from: later(dayStart, start), till: earlier(next, end)})
		dayStart = next
	}
	if len(spans) == 1 {
		return []model.ActivityDay{{Day: spans[0].day, ActiveSec: ptr(activeSec)}}, nil
	}
	out := make([]model.ActivityDay, len(spans))
	if pauses == nil && activeSec < elapsedSec(start, end) {
		for i, s := range spans {
			out[i] = model.ActivityDay{Day: s.day}
		}
		return out, nil
	}
	sum := 0
	for i, s := range spans {
		d := s.till.Sub(s.from)
		for _, x := range pauses {
			d -= overlap(s.from, s.till, x.Start, x.End)
		}
		sec := int(d.Round(time.Second) / time.Second)
		out[i] = model.ActivityDay{Day: s.day, ActiveSec: ptr(sec)}
		sum += sec
	}
	// The ±1 s that ValidatePut allows between active_sec and the window lands on the last day, so the shares add
	// up to active_sec.
	if diff := activeSec - sum; diff >= -1 && diff <= 1 && *out[len(out)-1].ActiveSec+diff >= 0 {
		*out[len(out)-1].ActiveSec += diff
	}
	return out, nil
}

func overlap(aFrom, aTill, bFrom, bTill time.Time) time.Duration {
	if d := earlier(aTill, bTill).Sub(later(aFrom, bFrom)); d > 0 {
		return d
	}
	return 0
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
