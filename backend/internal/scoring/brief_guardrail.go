package scoring

import (
	"slices"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

// GuardrailPeriod finds the first active day since the last GREEN. Missing and UNKNOWN
// days leave the period unchanged. The caller supplies the 14 days ending on an active day.
func GuardrailPeriod(avail [14]string) (since int, open bool) {
	since = len(avail) - 1
	for i := since; i >= 0; i-- {
		switch avail[i] {
		case periodization.AvailabilityGreen:
			return since, false
		case periodization.AvailabilityYellow, periodization.AvailabilityRed:
			since = i
		}
	}
	return since, true
}

// BriefGuardrail describes the changes attributed to availability in the served brief.
func BriefGuardrail(state, since string, train model.CoachTrain, plan *store.CoachBriefPlan, decision BriefPlanDecision) model.CoachGuardrail {
	out := model.CoachGuardrail{Code: "availability_yellow", Since: since, Changed: []string{},
		ClearsWhen: model.CoachStep{Code: "eat_to_plan"}}
	if state == periodization.AvailabilityRed {
		out.Code = "availability_red"
	}
	if slices.Contains(train.Shift, "availability_red") {
		out.Changed = append(out.Changed, "target_capped")
	}
	if availabilityPaused(plan, decision) {
		out.Changed = append(out.Changed, "deficit_paused")
	}
	if plan != nil && (plan.Availability.State == periodization.AvailabilityRed || plan.Availability.State == periodization.AvailabilityYellow) {
		if plan.EnergyKcal > plan.Fit.Maintenance && plan.Fit.Mass > 0 {
			out.Changed = append(out.Changed, "energy_raised")
		}
		out.Changed = append(out.Changed, "carb_floor")
	}
	return out
}

func availabilityPaused(plan *store.CoachBriefPlan, decision BriefPlanDecision) bool {
	reason := decision.Deficit.Reason
	if plan != nil && plan.DeficitSuspended {
		reason = briefDeficitReason(plan.CoachingPlan)
	}
	return reason != nil && *reason == "availability"
}

// BriefYesterdayEffect reports how yesterday's evidence shaped today's brief.
func BriefYesterdayEffect(train model.CoachTrain, plan, served *store.CoachBriefPlan, decision BriefPlanDecision) []string {
	out := []string{}
	switch {
	case slices.Contains(train.Shift, "load_above_usual") || slices.Contains(train.Shift, "fuel_low") || slices.Contains(train.Shift, "availability_red"):
		out = append(out, "target_lowered")
	case slices.Contains(train.Shift, "load_below_usual"):
		out = append(out, "target_raised")
	}
	switch {
	case decision.Deficit.Moved && decision.Deficit.State == periodization.DeficitLoosened:
		out = append(out, "deficit_loosened")
	case decision.Deficit.Moved && decision.Deficit.State == periodization.DeficitPaused,
		slices.Contains(train.Shift, "availability_red") && availabilityPaused(plan, decision):
		out = append(out, "deficit_paused")
	case plan != nil && served != nil && slices.Contains(train.Shift, "fuel_low") && served.CarbsG > plan.CarbsG:
		out = append(out, "carbs_raised")
	}
	return out
}
