package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
)

// RFT-220 (D433): the beta turns the out features off (scripts/beta_flags.py: every out key disabled,
// nutrition.enabled on for no account at all). Whatever the flags say, a tester can still decline the
// meal-photo AI consent and use every withdrawal, erasure and export route, each on data stored while the
// flags were on. "absent" is the other extreme: no flag row at all. The invite gate is on, too.
func TestBetaFlagsKeepWithdrawalAndErasure(t *testing.T) {
	for _, mode := range []string{"beta", "absent"} {
		t.Run(mode, func(t *testing.T) {
			rig := newMealPhotoRigWithBeta(t, config.ModeOn)
			ctx := t.Context()
			user := rig.user
			energy := 200.
			food, err := rig.st.CreateCustomFood(ctx, user, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Erasure fixture",
				Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &energy, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}}})
			if err != nil {
				t.Fatal(err)
			}
			meal, _, err := rig.st.CreateNutritionMeal(ctx, user, model.NutritionMealInput{ClientRequestID: uuid.New(),
				ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
				Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := rig.st.PutFoodFavorite(ctx, user, food.ID); err != nil {
				t.Fatal(err)
			}
			rig.sql(`INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
				VALUES ($1,'apple','en',$2,50,'g')`, user, food.ID)

			switch mode {
			case "beta":
				rig.sql(`UPDATE feature_flags SET enabled=false, rollout_pct=0, allow_user_ids='{}'`)
				rig.sql(`UPDATE feature_flags SET enabled=true WHERE key=$1`, model.FlagNutrition)
			case "absent":
				rig.sql(`DELETE FROM feature_flags`)
			}
			count := func(query string) int {
				t.Helper()
				var n int
				if err := rig.pool.QueryRow(ctx, query, user).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}

			routes := []struct {
				method, path string
				body         any
				want         int
				check        func() bool
			}{
				{http.MethodPost, mealPhotoConsentPath, `{"purpose":"meal_photo","choice":"declined"}`, 204, func() bool {
					return count(`SELECT count(*) FROM ai_consents WHERE user_id=$1 AND purpose='meal_photo' AND choice='declined'`) == 1
				}},
				{http.MethodDelete, recognitionMemoryPath, nil, 204, func() bool {
					return count(`SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1`) == 0
				}},
				{http.MethodDelete, "/v1/nutrition/recognition/" + uuid.NewString(), nil, 204, nil},
				{http.MethodDelete, nutritionPrefix + "/meals/" + meal.ID.String(), nil, 204, func() bool {
					_, err := rig.st.NutritionMeal(ctx, user, meal.ID)
					return err != nil
				}},
				{http.MethodDelete, nutritionPrefix + "/foods/" + food.ID.String() + "/favorite", nil, 204, nil},
				{http.MethodDelete, nutritionPrefix + "/glucose", nil, 204, nil},
				{http.MethodDelete, nutritionPrefix + "/n2r/profile", nil, 204, nil},
				{http.MethodDelete, "/v1/users/goal-profile", nil, 204, nil},
				{http.MethodDelete, "/v1/me/status", nil, 204, nil},
				{http.MethodDelete, "/v1/hydration/logs/" + uuid.NewString(), nil, 204, nil},
				{http.MethodGet, nutritionDiaryExportPath, nil, 200, nil},
				{http.MethodGet, hydrationExportPath, nil, 200, nil},
				{http.MethodDelete, "/v1/me/consent", nil, 204, nil},
				{http.MethodDelete, "/v1/me", nil, 200, func() bool { return count(`SELECT count(*) FROM users WHERE id=$1`) == 0 }},
			}
			for _, route := range routes {
				r := rig.do(user, route.method, route.path, route.body)
				if r.Code != route.want {
					t.Fatalf("%s %s with the flags %s: got %d, want %d: %s", route.method, route.path, mode, r.Code, route.want, r.Body)
				}
				if route.check != nil && !route.check() {
					t.Fatalf("%s %s with the flags %s answered %d but did not take effect", route.method, route.path, mode, r.Code)
				}
			}
		})
	}
}
