package main

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// shortDay is the midnight that starts a 23-hour local day in loc, in the last year but not in the last days (an
// upload's window is 400 days back).
func shortDay(t *testing.T, loc *time.Location) time.Time {
	t.Helper()
	now := time.Now()
	for d := now.AddDate(0, 0, -380); d.Before(now.AddDate(0, 0, -5)); d = d.AddDate(0, 0, 1) {
		y, m, dd := d.In(loc).Date()
		start, next := time.Date(y, m, dd, 0, 0, 0, 0, loc), time.Date(y, m, dd+1, 0, 0, 0, 0, loc)
		if next.Sub(start) == 23*time.Hour {
			return start
		}
	}
	t.Fatal("no 23-hour day in the last year")
	return time.Time{}
}

// A workout moved under its id queues every date its old interval overlapped (Codex round 2 on #271, finding 3): one
// from 23:30 on the day before a spring-forward day to 01:00 on the day after it covered the whole 23-hour day, which
// its start, start + 24 h and end all miss.
func TestWorkoutMoveQueuesTheOldIntervalAcrossAClockChange(t *testing.T) {
	e := newDelEnv(t)
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	u := e.user
	u.TZ = "Europe/Berlin"
	e.srv, _ = syncServer(t, e.st, e.pool, u)

	short := shortDay(t, loc)
	y, m, d := short.Date()
	oldStart := time.Date(y, m, d-1, 23, 30, 0, 0, loc)
	oldEnd := time.Date(y, m, d+1, 1, 0, 0, 0, loc)
	fmtDay := func(day int) string { return time.Date(y, m, day, 12, 0, 0, 0, loc).Format("2006-01-02") }
	oldDates := []string{fmtDay(d - 1), fmtDay(d), fmtDay(d + 1)}

	w := uuid.New()
	e.ok(part{workouts: []map[string]any{recWorkoutUntil(w, oldStart, oldEnd, "W")}})
	e.exec(`DELETE FROM score_queue WHERE user_id = $1`, e.user.ID)

	newStart := base()
	out := e.ok(part{workouts: []map[string]any{recWorkoutUntil(w, newStart, newStart.Add(time.Hour), "W")}})
	for _, want := range oldDates {
		if !slices.Contains(out.Days, want) {
			t.Errorf("days_touched %v lacks %s of the old interval %v", out.Days, want, oldDates)
		}
		if !slices.Contains(e.pendingDays(), want) {
			t.Errorf("score_queue %v lacks %s of the old interval", e.pendingDays(), want)
		}
	}
}
