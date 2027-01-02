package store

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestOlderReplicaRefusesDraftInboxGrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := newAccount(t, st)
	connectAs(t, st, user, "cutover")
	for _, version := range []string{"2026-12-08", "2026-12-17"} {
		if err := st.GrantConsent(ctx, user, version, nil); err != nil {
			t.Fatal(err)
		}
	}
	out, err := st.StoreInbox(ctx, testProvider, "2026-12-08", model.ConnectGate{Policy: policy}, []HookItem{item("sleep", "night", "cutover", 1, `{}`)}, nil)
	if err != nil || len(out) != 1 || out[0] != HookNoConsent {
		t.Fatalf("older replica: %v, %v", out, err)
	}
	if countRows(t, pool, "SELECT count(*) FROM provider_inbox WHERE user_id=$1", user) != 0 {
		t.Fatal("payload stored")
	}
}

func TestDiaryMutationsRequireTheAdmittingAccountsGrant(t *testing.T) {
	st, _, user, other := nutritionTestStore(t)
	ctx := t.Context()
	// Each fixture grant sets the sole pilot account. Keep the writer eligible
	// while testing rejection of a foreign grant and a replaced grant.
	otherGrant := diaryGrant(t, st, other)
	grant := diaryGrant(t, st, user)
	food, err := st.CreateCustomFood(ctx, user, grant, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Fixture"})
	if err != nil {
		t.Fatal(err)
	}
	in := model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: time.Now(), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry", Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}}
	meal, _, err := st.CreateNutritionMeal(ctx, user, grant, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		grant *model.Consent
	}{{"other account", otherGrant}, {"replaced", grant}} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "replaced" {
				if err := st.GrantConsent(ctx, user, "2026-12-17", nil); err != nil {
					t.Fatal(err)
				}
			}
			g := tc.grant
			check := func(name string, err error) {
				t.Helper()
				if !errors.Is(err, ErrConsentRequired) {
					t.Errorf("%s: expected consent refusal, got %v", name, err)
				}
			}
			in.ClientRequestID = uuid.New()
			_, _, err := st.CreateNutritionMeal(ctx, user, g, in)
			check("meal", err)
			_, err = st.PatchNutritionMeal(ctx, user, meal.ID, g, model.NutritionMealPatch{Revision: meal.Revision})
			check("meal patch", err)
			check("favorite", st.PutFoodFavorite(ctx, user, food.ID, g))
			_, err = st.CreateCustomFood(ctx, user, g, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Fixture"})
			check("custom food", err)
			_, err = st.SubmitFood(ctx, user, g, model.FoodSubmissionInput{FoodID: food.ID, Status: "submitted"})
			check("submission", err)
			_, err = st.PutNutritionGoals(ctx, user, g, model.NutritionGoalInput{Targets: map[string]float64{"energy_kcal": 2000}})
			check("goals", err)
		})
	}
}
