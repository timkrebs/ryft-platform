package store

import (
	"strings"
	"testing"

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

// The baseline queries leave a carried resting HR out: ScoreHistory's HasData
// and BehindHistoryDays' resting-HR count, so the 15-minute pass does not take
// a carried day for a missing night and rescore forever (D434).
func TestCarriedRestingHRLeftOutOfCounts(t *testing.T) {
	if !strings.Contains(hasData, "CASE WHEN NOT "+rhrCarriedSQL+" THEN rhr END") {
		t.Errorf("hasData counts a carried resting HR: %s", hasData)
	}
	if strings.Contains(hasData, ", rhr,") || strings.HasPrefix(hasData, "num_nonnulls(rhr") {
		t.Errorf("hasData still counts rhr bare: %s", hasData)
	}
}
