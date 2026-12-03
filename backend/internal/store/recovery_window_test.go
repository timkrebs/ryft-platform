package store_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// RFT-186 (review): wearableNightSQL's window is scoring.NightWindow, the civil date plus a local clock time (D−1
// 20:00 to D 13:00). The SQL once added elapsed hours to local midnight, which ends the night an hour late on the day
// the clocks go forward (14:00 CEST) and an hour early on the day they go back (12:00 CET). A segment ending at each
// edge of scoring's window, and a second either side, decides whether the day has a wearable night; the two
// clock-change days of Europe/Berlin in 2026 and an ordinary day beside them.
func TestWearableNightWindowIsScoringsOnClockChangeDays(t *testing.T) {
	st, pool := store.OpenTestStore(t)
	ctx := t.Context()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, day string }{
		{"the clocks go forward", "2026-03-29"},
		{"the clocks go back", "2026-10-25"},
		{"an ordinary day", "2026-03-31"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := uuid.New()
			if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE users SET tz=$2 WHERE id=$1`, user, berlin.String()); err != nil {
				t.Fatal(err)
			}
			// A recovery, and neither flagged stages nor an HRV: only the segments decide.
			if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, sleep_has_stages, hrv_ms)
				VALUES ($1, $2::date, 60, false, NULL)`, user, tc.day); err != nil {
				t.Fatal(err)
			}
			start, _, err := scoring.DayBoundsIn(tc.day, berlin)
			if err != nil {
				t.Fatal(err)
			}
			from, to := scoring.NightWindow(start)
			wearable := func(end time.Time) bool {
				t.Helper()
				if _, err := pool.Exec(ctx, `DELETE FROM sleep_segments WHERE user_id=$1`, user); err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(ctx, `INSERT INTO sleep_segments (user_id, start_at, end_at, stage, source)
					VALUES ($1, $2::timestamptz - interval '1 hour', $2, 'asleep', 'Watch')`, user, end); err != nil {
					t.Fatal(err)
				}
				var ok bool
				if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM daily_scores d WHERE d.user_id=$1 AND d.day=$2::date AND `+
					store.WearableNightSQL+`)`, user, tc.day).Scan(&ok); err != nil {
					t.Fatal(err)
				}
				return ok
			}
			for _, c := range []struct {
				what string
				end  time.Time
				want bool
			}{
				{"a second before the window starts", from.Add(-time.Second), false},
				{"the window's start", from, true},
				{"a second before the window ends", to.Add(-time.Second), true},
				{"the window's end", to, false},
			} {
				if got := wearable(c.end); got != c.want {
					t.Errorf("a segment ending at %s (%s; scoring's window is %s to %s): wearable night = %t, want %t",
						c.end.In(berlin).Format("2006-01-02 15:04:05 MST"), c.what, from.In(berlin).Format("15:04 MST"), to.In(berlin).Format("15:04 MST"), got, c.want)
				}
			}
		})
	}
}

// Codex #311 r1: an overnight HRV of zero is no reading. A day with a recovery, no flagged stages, no asleep segment
// and hrv_ms 0 (a row an older model stored from a zero SDNN) has no wearable night; 42 ms makes one.
func TestWearableNightNeedsAPositiveHRV(t *testing.T) {
	st, pool := store.OpenTestStore(t)
	ctx := t.Context()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		day  string
		hrv  *float64
		want bool
	}{
		{"2026-11-02", new(0.0), false},
		{"2026-11-03", new(-1.0), false},
		{"2026-11-04", nil, false},
		{"2026-11-05", new(42.0), true},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, sleep_has_stages, hrv_ms)
			VALUES ($1, $2::date, 60, false, $3)`, user, tc.day, tc.hrv); err != nil {
			t.Fatal(err)
		}
		// As a column (DailyScores reads it into a bool), the rule is true or false, never NULL.
		var ok *bool
		if err := pool.QueryRow(ctx, `SELECT `+store.WearableNightSQL+` FROM daily_scores d WHERE d.user_id=$1 AND d.day=$2::date`,
			user, tc.day).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok == nil || *ok != tc.want {
			t.Errorf("%s: wearable night = %v, want %t", tc.day, ok, tc.want)
		}
	}
	rows, err := st.DailyScores(ctx, user, "2026-11-02", "2026-11-05")
	if err != nil || len(rows) != 4 {
		t.Fatalf("DailyScores: %d rows, %v", len(rows), err)
	}
}
