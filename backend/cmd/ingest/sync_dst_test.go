package main

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The test's dates are fixed, not found relative to time.Now: a search over the last year by UTC instants read in
// Berlin skipped 2026-03-29 between 22:00 and 24:00 UTC (each step's Berlin date was a day ahead after the change) and
// failed with "no 23-hour day in the last year" (CI, 2026-11-30 22:04 UTC). The server's upload window is measured from
// a pinned clock, so the dates stay inside it whatever day the test runs.
var (
	// dstNow is the server's clock: ten days after the spring-forward, well inside the 400-day window.
	dstNow = time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC)
	// dstShortY, dstShortM, dstShortD are the Europe/Berlin spring-forward date of 2026 (02:00 CET → 03:00 CEST): a 23-hour local day.
	dstShortY, dstShortM, dstShortD = 2026, time.March, 29
)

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
	e.srv, _ = syncServerAt(t, e.st, e.pool, u, func() time.Time { return dstNow })

	y, m, d := dstShortY, dstShortM, dstShortD
	if got := time.Date(y, m, d+1, 0, 0, 0, 0, loc).Sub(time.Date(y, m, d, 0, 0, 0, 0, loc)); got != 23*time.Hour {
		t.Fatalf("%d-%02d-%02d in Europe/Berlin lasts %v, want 23h (tzdata?)", y, m, d, got)
	}
	oldStart := time.Date(y, m, d-1, 23, 30, 0, 0, loc)
	oldEnd := time.Date(y, m, d+1, 1, 0, 0, 0, loc)
	oldDates := []string{"2026-03-28", "2026-03-29", "2026-03-30"}

	w := uuid.New()
	e.ok(part{workouts: []map[string]any{recWorkoutUntil(w, oldStart, oldEnd, "W")}})
	e.exec(`DELETE FROM score_queue WHERE user_id = $1`, e.user.ID)

	newStart := dstNow.AddDate(0, 0, -2) // as base(): two days before the clock, at noon UTC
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
