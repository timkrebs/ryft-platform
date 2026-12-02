package main

import (
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

// D334, D336, D339: the two day keys and their typed twins follow one rule, the current consent and the row's model.
func TestDayHeartZoneFieldsRequireConsentAndModel(t *testing.T) {
	for _, tc := range []struct {
		version, policy string
		want            bool
	}{
		{"2026.12.1", "named", true},
		{"2026.12.10", "named", true},
		{"2026.11.3", "named", false},
		{"2026.11.10", "named", false},
		{"2026.11.2", "named", false},
		{"2026.12.1", "older", false},
		{"2026.12.1", "", false},
	} {
		h := &handler{agePolicyNames: func(version string) bool { return version == "named" }}
		var user model.User
		if tc.policy != "" {
			user.Consent = &model.Consent{PolicyVersion: tc.policy}
		}
		// JSON numbers come back from the store as float64.
		rows := []model.DailyScore{{ModelVersion: &tc.version, Details: map[string]any{
			"heart_zone_minutes": float64(0), "hr_minutes_awake": float64(300), "zone_minutes": 114,
		}}}
		h.applyHeartZone(user, rows)
		_, found := rows[0].Details["heart_zone_minutes"]
		_, foundAwake := rows[0].Details["hr_minutes_awake"]
		zone, awake := rows[0].HeartZoneMinutes, rows[0].HRMinutesAwake
		if found != tc.want || foundAwake != tc.want || (zone != nil) != tc.want || (awake != nil) != tc.want ||
			rows[0].Details["zone_minutes"] != 114 {
			t.Fatalf("unexpected details or typed fields for %+v", tc)
		}
		// A measured day with no qualifying zone minutes is a real 0.
		if tc.want && (*zone != 0 || *awake != 300) {
			t.Fatalf("typed fields must equal the keys: %d %d", *zone, *awake)
		}
	}
}

// A row with neither key (an older write, a day outside the adult rule) is null on both, and a stored value that is
// not a whole number is treated as absent: one rule for the typed field and the key.
func TestDayHeartZoneFieldsNullWithoutKeys(t *testing.T) {
	h := &handler{agePolicyNames: func(string) bool { return true }}
	user, version := model.User{Consent: &model.Consent{PolicyVersion: "named"}}, "2026.12.1"
	rows := []model.DailyScore{
		{ModelVersion: &version, Details: map[string]any{"hr_minutes": float64(500)}},
		{ModelVersion: &version, Details: map[string]any{"heart_zone_minutes": 1.5, "hr_minutes_awake": "x"}},
		{ModelVersion: &version},
	}
	h.applyHeartZone(user, rows)
	for i, row := range rows {
		if row.HeartZoneMinutes != nil || row.HRMinutesAwake != nil || len(row.Details) > 1 {
			t.Fatalf("row %d must have null typed fields and no keys: %+v", i, row)
		}
		if _, ok := row.Details["heart_zone_minutes"]; ok {
			t.Fatalf("row %d kept a key", i)
		}
	}
}
