package goals

import (
	"slices"
	"testing"
)

func TestDetailRows(t *testing.T) {
	for _, tt := range []struct {
		detail, goal string
		focus        []string
	}{
		{"get_fitter", "endurance", []string{"rhr", "hrv"}},
		{"strength", "strength", []string{"hrv", "sleep"}},
		{"event", "performance", []string{"hrv", "rhr", "sleep"}},
		{"sleep_recovery", "health", []string{"sleep", "hrv"}},
		{"health", "health", []string{"rhr", "hrv", "spo2"}},
	} {
		t.Run(tt.detail, func(t *testing.T) {
			if !ValidDetail(tt.detail) {
				t.Fatal("detail must be valid")
			}
			if got := Goal(&tt.detail); got == nil || *got != tt.goal {
				t.Fatalf("mapped goal = %v, want %q", got, tt.goal)
			}
			if got := Served(&tt.goal, &tt.detail); got == nil || *got != tt.detail {
				t.Fatalf("served detail = %v, want %q", got, tt.detail)
			}
			got := Focus(&tt.detail)
			if !slices.Equal(got, tt.focus) {
				t.Fatalf("focus = %v, want %v", got, tt.focus)
			}
			got[0] = "changed"
			if !slices.Equal(Focus(&tt.detail), tt.focus) {
				t.Fatal("focus list was modified for future callers")
			}
		})
	}
}

func TestServedDefaults(t *testing.T) {
	for _, tt := range []struct {
		goal, fallback string
		compatible     []string
	}{
		{"endurance", "get_fitter", []string{"get_fitter"}},
		{"strength", "strength", []string{"strength"}},
		{"performance", "event", []string{"event"}},
		{"health", "health", []string{"sleep_recovery", "health"}},
		{"body_composition", "", nil},
		{"", "", nil},
		{"unknown", "", nil},
	} {
		t.Run(tt.goal, func(t *testing.T) {
			var goal *string
			if tt.goal != "" {
				goal = &tt.goal
			}
			if got := CompatibleDetails(goal); !slices.Equal(got, tt.compatible) {
				t.Errorf("compatible details = %v, want %v", got, tt.compatible)
			}
			for _, stored := range []*string{nil, new("unknown")} {
				got := Served(goal, stored)
				if tt.fallback == "" {
					if got != nil {
						t.Errorf("served detail = %q, want nil", *got)
					}
				} else if got == nil || *got != tt.fallback {
					t.Errorf("served detail = %v, want %q", got, tt.fallback)
				}
			}
		})
	}
}

func TestInvalidDetail(t *testing.T) {
	for _, detail := range []string{"", "Event", "marathon", "5"} {
		if ValidDetail(detail) || Goal(&detail) != nil {
			t.Errorf("%q was accepted as a detail", detail)
		}
	}
	for _, detail := range []*string{nil, new("unknown")} {
		if got := Focus(detail); got == nil || len(got) != 0 {
			t.Errorf("focus = %#v, want an empty array", got)
		}
	}
}

func TestGoalForDetail(t *testing.T) {
	for _, tt := range []struct {
		name               string
		detail, goal, want *string
		goalSet            bool
		message            string
	}{
		{"derive", new("event"), nil, new("performance"), false, ""},
		{"matching", new("event"), new("performance"), new("performance"), true, ""},
		{"clear", nil, nil, nil, false, ""},
		{"both clear", nil, nil, nil, true, ""},
		{"different", new("event"), new("health"), nil, true, "goal does not match goal_detail"},
		{"clear only goal", new("event"), nil, nil, true, "goal does not match goal_detail"},
		{"clear only detail", nil, new("health"), nil, true, "goal does not match goal_detail"},
		{"unknown detail", new("Event"), nil, nil, false, "invalid goal_detail"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GoalForDetail(tt.detail, tt.goal, tt.goalSet)
			if tt.message != "" {
				if err == nil || err.Error() != tt.message {
					t.Fatalf("error = %v, want %q", err, tt.message)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Fatalf("mapped goal = %v, want %v", got, tt.want)
			}
		})
	}
}
