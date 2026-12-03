package coach

import (
	"context"
	"testing"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

// X2 (safety, D360, the owner's rule of 2026-12-03): a complete-day availability RED pauses the fat-loss deficit on its
// own. A plan frozen by coaching 1.2.0 carries no fit, so it reaches the brief with a zero periodization.Fit, and the
// decision must not depend on the fit being there: no path may leave a deficit active under RED. These tests feed the
// brief's assembly such a plan, E18's body (80 kg, fat-free mass 60 kg, base 2,300, FAT_LOSS_RECOMP, the frozen plan
// GREEN 1,955 / 156 / 224.75 / 48), with the fuel gate open and the complete-day availability RED (E18 (d), row 2).
//
// They pin the decision layer (defense in depth): they stay red if a fix only reconstructs the fit in the store.

// x2LegacyPlan is the plan a 1.2.0 row restores to: the plan, a goal, and no Fit.
func x2LegacyPlan() *store.CoachBriefPlan {
	plan, _ := periodization.PlanWithFit(periodization.Input{Profile: model.GoalProfile{Goal: periodization.FatLoss},
		Mass: 80, FFM: 60, Base: 2300, Availability: model.Availability{State: periodization.AvailabilityGreen}})
	return &store.CoachBriefPlan{CoachingPlan: plan, Version: "1.2.0", Goal: periodization.FatLoss}
}

// x2Evidence is a fuel gate that is open (D-3 to D-1 complete, credible and frozen, intake on the reference, so the
// balance is within the margin) with the given complete-day availability.
func x2Evidence(day string, state string) store.CoachFuelEvidence {
	var out store.CoachFuelEvidence
	end := civilDate(day)
	for i := range out.History {
		intake := 1955.
		out.History[i] = energy.BriefFuelDay{
			Day:          energy.Day{Date: end.AddDate(0, 0, i-14), Intake: &intake, IntakeConfirmed: true},
			FrozenEnergy: 1955,
		}
	}
	out.Availability = model.Availability{State: state}
	return out
}

// x2Day assembles testToday for a user whose plans are `plan` (today) and a copy (yesterday).
func x2Day(t *testing.T, plan *store.CoachBriefPlan, state string) Result {
	t.Helper()
	c, st := dayFixture()
	yesterday := *plan
	st.nutrition.Plan, st.nutrition.Yesterday = plan, &yesterday
	st.nutrition.TodayEvidence = x2Evidence(testToday, state)
	st.nutrition.YesterdayEvidence = x2Evidence(testYesterday, state)
	for i := range st.nutrition.Availability {
		st.nutrition.Availability[i] = model.Availability{State: state}
	}
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// X2: a plan with a zero Fit and the complete-day availability RED is served paused for availability, never active.
func TestX2ZeroFitPlanUnderAvailabilityREDPausesTheDeficit(t *testing.T) {
	t.Parallel()
	plan := x2LegacyPlan()
	if plan.Fit.Mass != 0 || plan.EnergyKcal != 1955 {
		t.Fatalf("fixture drifted: fit %+v, energy %v", plan.Fit, plan.EnergyKcal)
	}
	out := x2Day(t, plan, periodization.AvailabilityRed)
	fuel := out.Brief.Fuel
	if fuel == nil {
		t.Fatal("no fuel block")
	}
	if fuel.Deficit != periodization.DeficitPaused || fuel.DeficitReason == nil || *fuel.DeficitReason != periodization.DeficitReasonAvailability {
		reason := "<nil>"
		if fuel.DeficitReason != nil {
			reason = *fuel.DeficitReason
		}
		t.Fatalf("deficit %q reason %s under complete-day availability RED, want paused for availability (E18 d)", fuel.Deficit, reason)
	}
	if len(fuel.DeficitSignals) != 0 {
		t.Fatalf("deficit_signals %v, want [] (the pause is availability's, not the signals')", fuel.DeficitSignals)
	}
}

// X2: the plan the producers read (Result.Plan, behind the pushes and the decision log) is the paused one, not the
// frozen deficit plan.
func TestX2ZeroFitPlanUnderAvailabilityREDSuspendsTheProducerPlan(t *testing.T) {
	t.Parallel()
	out := x2Day(t, x2LegacyPlan(), periodization.AvailabilityRed)
	if out.Plan == nil {
		t.Fatal("no served plan")
	}
	if !out.Plan.DeficitSuspended || out.Plan.DeficitSuspendedReason == nil || *out.Plan.DeficitSuspendedReason != periodization.DeficitReasonAvailability {
		t.Fatalf("served plan suspended %v reason %v under RED, want suspended for availability",
			out.Plan.DeficitSuspended, out.Plan.DeficitSuspendedReason)
	}
}

// X2, Y4: pausing without a validated maintenance serves more than the frozen deficit plan and never more than the
// maintenance (2,300): 1,955 + min(500, 1,955 / 9) = 2,172 kcal, the smallest deficit a 10 % adjustment runs (before
// Y4 the fail-safe added the largest one, 2,444 kcal, 144 above E18's maintenance). Protein and carbohydrate the plan's.
func TestX2ZeroFitPlanUnderAvailabilityREDNeverServesLessEnergyThanTheFrozenPlan(t *testing.T) {
	t.Parallel()
	out := x2Day(t, x2LegacyPlan(), periodization.AvailabilityRed)
	if out.Brief.Fuel == nil {
		t.Fatal("no fuel block")
	}
	if got := out.Brief.Fuel.EnergyKcal; got <= 1955 || got > 2300 {
		t.Fatalf("served %d kcal under RED, want more than the frozen deficit plan's 1,955 and at most E18's maintenance 2,300", got)
	}
	if got := out.Brief.Fuel; got.EnergyKcal != 2172 || got.ProteinG != 156 || got.CarbG != 225 || got.FatG != 72 {
		t.Fatalf("served %d / %d / %d / %d, want 2172 / 156 / 225 / 72 (1,955 + 1,955 / 9, carbohydrate held at 224.75)",
			got.EnergyKcal, got.ProteinG, got.CarbG, got.FatG)
	}
}

// Y4 (Codex r2): a row whose mass the walk can't confirm (a weight backfilled after the capture, 75 kg against E18's
// 80) still has a validated maintenance (projected_kcal 2,300, the running deficit 345 = 15 %). Under RED the brief
// pauses at exactly that maintenance: 2,300 / 156 / 224.75 (held, the class ceiling needs the mass) / 86.33, the
// plan's own class (no class from target), never the fail-safe's guess.
func TestX2HeldFitPlanUnderAvailabilityREDPausesAtTheRowsMaintenance(t *testing.T) {
	t.Parallel()
	plan := x2LegacyPlan()
	plan.Fit, _ = periodization.RebuildFit(plan.CoachingPlan, plan.Goal, 2300, 75, false)
	out := x2Day(t, plan, periodization.AvailabilityRed)
	fuel := out.Brief.Fuel
	if fuel == nil {
		t.Fatal("no fuel block")
	}
	if fuel.Deficit != periodization.DeficitPaused || fuel.DeficitReason == nil || *fuel.DeficitReason != periodization.DeficitReasonAvailability {
		t.Fatalf("deficit %q under RED, want paused for availability", fuel.Deficit)
	}
	if got := [4]int{fuel.EnergyKcal, fuel.ProteinG, fuel.CarbG, fuel.FatG}; got != [4]int{2300, 156, 225, 86} {
		t.Fatalf("served %v, want [2300 156 225 86] (the row's maintenance, carbohydrate held at 224.75, fat 86.33)", got)
	}
	if fuel.SessionClass != periodization.Rest || fuel.SessionClassSource == "target" {
		t.Fatalf("class %s from %s, want the plan's own REST (the class from target needs the mass)", fuel.SessionClass, fuel.SessionClassSource)
	}
	if out.Plan == nil || out.Plan.EnergyKcal != 2300 || !out.Plan.DeficitSuspended {
		t.Fatalf("producer plan %+v, want suspended at 2,300", out.Plan)
	}
}

// X2: the guardrail attributes the pause to availability: changed names deficit_paused (E18 d).
func TestX2ZeroFitPlanUnderAvailabilityREDGuardrailNamesThePausedDeficit(t *testing.T) {
	t.Parallel()
	out := x2Day(t, x2LegacyPlan(), periodization.AvailabilityRed)
	if len(out.Brief.Guardrails) != 1 || out.Brief.Guardrails[0].Code != "availability_red" {
		t.Fatalf("guardrails %+v, want one availability_red", out.Brief.Guardrails)
	}
	for _, changed := range out.Brief.Guardrails[0].Changed {
		if changed == "deficit_paused" {
			return
		}
	}
	t.Fatalf("guardrail changed %v, want deficit_paused", out.Brief.Guardrails[0].Changed)
}

// X2 control (green now, must stay green): the same body with the fit the 1.3.0 capture saves is paused at E18's
// 2,300 kcal, so the red tests above fail on the missing fit alone.
func TestX2ControlFitPlanUnderAvailabilityREDPausesAtMaintenance(t *testing.T) {
	t.Parallel()
	plan, fit := periodization.PlanWithFit(periodization.Input{Profile: model.GoalProfile{Goal: periodization.FatLoss},
		Mass: 80, FFM: 60, Base: 2300, Availability: model.Availability{State: periodization.AvailabilityGreen}})
	out := x2Day(t, &store.CoachBriefPlan{CoachingPlan: plan, Fit: fit, Version: "1.3.0", Goal: periodization.FatLoss}, periodization.AvailabilityRed)
	fuel := out.Brief.Fuel
	if fuel == nil || fuel.Deficit != periodization.DeficitPaused || fuel.EnergyKcal != 2300 || fuel.ProteinG != 156 {
		t.Fatalf("control fuel %+v, want paused at 2,300 / 156", fuel)
	}
}

// X2 control (green now): with the availability GREEN a zero-Fit plan is the frozen plan, active, as before.
func TestX2ControlZeroFitPlanWithoutAvailabilityREDStaysActive(t *testing.T) {
	t.Parallel()
	out := x2Day(t, x2LegacyPlan(), periodization.AvailabilityGreen)
	fuel := out.Brief.Fuel
	if fuel == nil || fuel.Deficit != periodization.DeficitActive || fuel.EnergyKcal != 1955 {
		t.Fatalf("control fuel %+v, want the frozen plan active at 1,955", fuel)
	}
}
