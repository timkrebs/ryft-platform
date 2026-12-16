package goals

import (
	"errors"
	"slices"
)

var details = []struct {
	detail, goal string
	focus        []string
	isDefault    bool
}{
	{"get_fitter", "endurance", []string{"rhr", "hrv"}, true},
	{"strength", "strength", []string{"hrv", "sleep"}, true},
	{"event", "performance", []string{"hrv", "rhr", "sleep"}, true},
	{"sleep_recovery", "health", []string{"sleep", "hrv"}, false},
	{"health", "health", []string{"rhr", "hrv", "spo2"}, true},
}

// ValidDetail reports whether detail is a profile choice accepted in PATCH.
func ValidDetail(detail string) bool { return Goal(&detail) != nil }

// Goal returns the goal for a known detail, or nil for an absent or unknown detail.
func Goal(detail *string) *string {
	if detail != nil {
		for _, row := range details {
			if row.detail == *detail {
				return new(row.goal)
			}
		}
	}
	return nil
}

// GoalForDetail validates a patch that includes goal_detail and returns the goal to write.
// goalSet distinguishes an omitted goal from an explicit null.
func GoalForDetail(detail, goal *string, goalSet bool) (*string, error) {
	mapped := Goal(detail)
	if detail != nil && mapped == nil {
		return nil, errors.New("invalid goal_detail")
	}
	if goalSet && ((mapped == nil) != (goal == nil) || mapped != nil && goal != nil && *mapped != *goal) {
		return nil, errors.New("goal does not match goal_detail")
	}
	return mapped, nil
}

// CompatibleDetails lists the details an old client's goal-only write can keep.
func CompatibleDetails(goal *string) []string {
	var compatible []string
	if goal != nil {
		for _, row := range details {
			if row.goal == *goal {
				compatible = append(compatible, row.detail)
			}
		}
	}
	return compatible
}

// Served returns the compatible stored detail or the goal's default detail.
func Served(goal, stored *string) *string {
	if goal == nil {
		return nil
	}
	var fallback *string
	for _, row := range details {
		if row.goal != *goal {
			continue
		}
		if stored != nil && row.detail == *stored {
			return stored
		}
		if row.isDefault {
			fallback = new(row.detail)
		}
	}
	return fallback
}

// Focus returns the detail's ordered metrics. A missing or unknown detail has an empty list.
func Focus(detail *string) []string {
	if detail != nil {
		for _, row := range details {
			if row.detail == *detail {
				return slices.Clone(row.focus)
			}
		}
	}
	return []string{}
}
