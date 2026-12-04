package main

import (
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

// With the brief served, the daily briefing's plan is the brief's variant; when the brief has no plan for the day
// the briefing keeps its own, and never turns a plan into null.
func TestServedPlanKeepsTheBriefingsOwnWhenTheBriefHasNone(t *testing.T) {
	own := &model.CoachingPlan{EnergyKcal: 2400, SessionClass: "REST"}
	variant := &model.CoachingPlan{EnergyKcal: 2650, SessionClass: "REST"}
	for _, tc := range []struct {
		name       string
		own, brief *model.CoachingPlan
		want       *model.CoachingPlan
	}{
		{"the brief's variant", own, variant, variant},
		{"no plan in the brief", own, nil, own},
		{"no plan in either", nil, nil, nil},
	} {
		if got := servedPlan(tc.own, tc.brief); got != tc.want {
			t.Errorf("%s: plan %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
