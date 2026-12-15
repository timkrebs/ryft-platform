package store

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// recovery_missing is "no_night" only on a row scoring stored without a night
// and without a recovery; a row with a recovery (an older image wrote it
// again) or without the key names no reason (D434).
func TestRecoveryMissing(t *testing.T) {
	one := 1
	for _, tc := range []struct {
		name     string
		recovery *int
		details  map[string]any
		want     string
	}{
		{"no night, no recovery", nil, map[string]any{"no_night": true}, model.RecoveryMissingNoNight},
		{"no key", nil, map[string]any{}, ""},
		{"nil details", nil, nil, ""},
		{"key false", nil, map[string]any{"no_night": false}, ""},
		{"key not a bool", nil, map[string]any{"no_night": "true"}, ""},
		{"a recovery wins", &one, map[string]any{"no_night": true}, ""},
	} {
		got := recoveryMissing(tc.recovery, tc.details)
		if (got == nil) != (tc.want == "") || got != nil && *got != tc.want {
			t.Errorf("%s: %v, want %q", tc.name, got, tc.want)
		}
	}
}

// BehindHistoryDays counts resting-HR nights as scoring does, without carried
// ones: a day whose stored baseline_rhr_days left a carried day out is not
// behind its history, so the 15-minute pass does not rescore it on every tick
// (D434). Counting the carried day, as before, picks both later days. Needs
// RYFT_TEST_POSTGRES_URL.
func TestBehindHistoryDaysLeavesCarriedRHROut(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	// Day 1 measured, day 2 carries day 1's value, day 3 scored against day 1 only.
	for _, r := range []struct {
		day, details   string
		rhrDays        int
		rhrBaselineSet bool
	}{
		{"2026-12-01", `{}`, 0, false},
		{"2026-12-02", `{"rhr_carried":true}`, 1, true},
		{"2026-12-03", `{}`, 1, true},
	} {
		var base *float64
		if r.rhrBaselineSet {
			v := 50.0
			base = &v
		}
		if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, rhr, rhr_baseline, baseline_days,
			baseline_hrv_days, baseline_rhr_days, details) VALUES ($1, $2::date, 50, $3, 0, 0, $4, $5::jsonb)`,
			id, r.day, base, r.rhrDays, r.details); err != nil {
			t.Fatal(err)
		}
	}
	days, err := st.BehindHistoryDays(ctx, id, "2026-12-01", 30, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 0 {
		t.Errorf("BehindHistoryDays %v: a carried resting HR counted as a night", days)
	}
}
