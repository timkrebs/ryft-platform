package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestReadCoachBriefNutritionServesTheSamePlan(t *testing.T) {
	r := newSickModeRig(t)
	r.flag(t, true)
	ctx := t.Context()
	st, user := r.st, r.athlete
	if _, err := st.PutCoachingFeedback(ctx, user, nil, r.day, model.CoachingFeedback{IntakeComplete: true, Fasting: true}, r.now); err != nil {
		t.Fatal(err)
	}
	frozen := r.capture(t)
	account, err := st.EnsureUser(ctx, Identity{ID: user, MustExist: true})
	if err != nil || account.Consent == nil {
		t.Fatalf("account lookup: %v", err)
	}
	grant := account.Consent
	read := func(day string, now time.Time) CoachBriefNutrition {
		t.Helper()
		value, err := st.ReadCoachBriefNutrition(ctx, user, day, now, time.UTC, grant, true, true, false, namingStatusPolicy)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	live, err := st.CoachingBriefing(ctx, user, r.now, namingStatusPolicy)
	got := read(r.day, r.now)
	if err != nil || live.Date != r.day || live.Plan == nil || got.Plan == nil || !reflect.DeepEqual(got.Plan.CoachingPlan, *live.Plan) {
		t.Fatalf("brief plan differs from live coaching: %v", err)
	}
	next := r.now.AddDate(0, 0, 1)
	got = read(next.Format(time.DateOnly), next)
	if got.Yesterday == nil || got.Yesterday.CarbsG < sickCarbFloor {
		t.Fatal("yesterday should serve the frozen protective variant")
	}
	// The gate's reference is ref(d) (SCORING → Inputs): the frozen plan with D332's protective variant where it
	// counts, never the brief's own variants. The day is sick under the flag, so ref is the protective energy, which
	// on this rig is not the plan's (the 4.5 g/kg carbohydrate floor lifts it above the maintenance the plan keeps);
	// with the flag off, below, it is the plan's.
	protective, _ := frozen["protective"].(map[string]any)
	if protective == nil {
		t.Fatalf("the rig must freeze a protective variant (D332): %v", frozen)
	}
	if got.TodayEvidence.History[13].FrozenEnergy != protective["energy_target_kcal"] || !got.TodayEvidence.History[13].IntakeConfirmed || !got.TodayEvidence.History[13].Fasting ||
		got.TodayEvidence.History[13].Intake == nil || *got.TodayEvidence.History[13].Intake != 0 {
		t.Fatal("gate history must carry the protective plan the status gate picks for the sick day and the fasting feedback")
	}
	// The fasting feedback is not a meal entry in yesterday's projection.
	if got.YesterdayKcal != nil {
		t.Fatal("the food log should still be absent")
	}
	r.flag(t, false)
	got = read(next.Format(time.DateOnly), next)
	if got.Yesterday == nil || got.Yesterday.CarbsG != frozen["carb_target_g"] {
		t.Fatal("status off should serve the original frozen plan")
	}
	if got.TodayEvidence.History[13].FrozenEnergy != frozen["energy_target_kcal"] {
		t.Fatal("status off: the gate history should carry the original frozen plan")
	}

	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	got = read(next.Format(time.DateOnly), next)
	if got.Consented || got.HasGoal || got.HasProfile || got.Plan != nil || got.Yesterday != nil || got.TodayEvidence.History[13].FrozenEnergy != 0 {
		t.Fatal("a revoked grant must withhold even profile existence")
	}
}

func TestReadCoachBriefNutritionDiaryOnly(t *testing.T) {
	st, _, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	const policy = "2026-11-26"
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	account, err := st.EnsureUser(ctx, Identity{ID: user, MustExist: true})
	if err != nil || account.Consent == nil {
		t.Fatalf("account lookup: %v", err)
	}
	now := utc("2026-11-20T10:00:00Z")
	_, _, err = st.CreateNutritionMeal(ctx, user, diaryGrant(t, st, user), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: now.Add(-24 * time.Hour), Timezone: "UTC", MealType: "lunch", InputMethod: "manual_search",
		Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 200, Unit: "g"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.ReadCoachBriefNutrition(ctx, user, now.Format(time.DateOnly), now, time.UTC, account.Consent, false, true, false, namingStatusPolicy)
	if err != nil || got.Plan != nil || got.Yesterday != nil || got.YesterdayKcal == nil || *got.YesterdayKcal <= 0 {
		t.Fatalf("diary-only projection: %+v, %v", got, err)
	}
}
