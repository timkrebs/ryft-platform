package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
)

// RFT-220 (D433): the beta turns the out features off (scripts/beta_flags.py: every out key disabled,
// nutrition.enabled on for no account at all). Whatever the flags say, a tester can still decline the
// meal-photo AI consent and use every withdrawal, erasure and export route, on independently seeded data.
// The invite gate is on in both modes.
func TestBetaFlagsKeepWithdrawalAndErasure(t *testing.T) {
	for _, mode := range []string{"beta", "absent"} {
		t.Run(mode, func(t *testing.T) {
			rig := newMealPhotoRigWithBeta(t, config.ModeOn)
			ctx := t.Context()
			user := rig.user
			switch mode {
			case "beta":
				rig.sql(`UPDATE feature_flags SET enabled=false, rollout_pct=0, allow_user_ids='{}'`)
				rig.sql(`UPDATE feature_flags SET enabled=true WHERE key=$1`, model.FlagNutrition)
			case "absent":
				rig.sql(`DELETE FROM feature_flags`)
			}
			assertCount := func(want int, query string, args ...any) {
				t.Helper()
				if got := memoryTableCount(t, rig, query, append([]any{user}, args...)...); got != want {
					t.Fatalf("%s: got %d rows, want %d", query, got, want)
				}
			}
			request := func(method, path string, body any, want int) []byte {
				t.Helper()
				r := rig.do(user, method, path, body)
				if r.Code != want {
					t.Fatalf("%s request: got %d, want %d", method, r.Code, want)
				}
				return r.Body.Bytes()
			}
			erase := func(path, query string, args ...any) {
				t.Helper()
				assertCount(1, query, args...)
				request(http.MethodDelete, path, nil, 204)
				assertCount(0, query, args...)
			}
			const aiConsent = "SELECT count(*) FROM ai_consents WHERE user_id=$1 AND purpose='meal_photo' AND choice=$2"
			// The rig seeds a granted choice before the beta flags are installed.
			assertCount(1, aiConsent, "granted")
			request(http.MethodPost, mealPhotoConsentPath, `{"purpose":"meal_photo","choice":"declined"}`, 204)
			assertCount(1, aiConsent, "declined")

			// The store re-reads the purpose flag in the write transaction (D478): open it for a seed only, then put
			// the mode's state back, so the erasures and exports below still run with every flag off.
			seedOpen := func(key string, seed func()) {
				t.Helper()
				rig.sql(`INSERT INTO feature_flags (key, enabled, allow_user_ids) VALUES ($1, true, ARRAY[$2::uuid])
					ON CONFLICT (key) DO UPDATE SET enabled = true, allow_user_ids = ARRAY[$2::uuid]`, key, user)
				seed()
				if mode == "absent" {
					rig.sql(`DELETE FROM feature_flags WHERE key=$1`, key)
				} else {
					rig.sql(`UPDATE feature_flags SET enabled=false, rollout_pct=0, allow_user_ids='{}' WHERE key=$1`, key)
				}
			}
			energy := 200.
			var food model.FoodDetail
			seedOpen(model.FlagNutritionDiary, func() {
				var err error
				food, err = rig.st.CreateCustomFood(ctx, user, currentGrant(t, rig.st, user), model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Erasure fixture",
					Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &energy, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}}})
				if err != nil {
					t.Fatal(err)
				}
			})
			// Declining erases memory too. Give the independent erasure request its own row.
			rig.sql(`INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
                VALUES ($1,'apple','en',$2,50,'g')`, user, food.ID)
			erase(recognitionMemoryPath, "SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1")

			draft := uuid.New()
			rig.sql(`INSERT INTO nutrition_recognition_admissions
                (id,attempt_id,user_id,client_request_id,admitted_at,quota_day,ai_revision,ai_decided_at,consent_rev)
                SELECT $2,gen_random_uuid(),$1,gen_random_uuid(),now(),current_date,a.revision,a.decided_at,u.consent_rev
                FROM ai_consents a JOIN users u ON a.user_id=u.id WHERE u.id=$1 AND purpose='meal_photo'`, user, draft)
			rig.sql(`INSERT INTO nutrition_recognition_drafts(id,user_id,state,items,created_at,expires_at)
                VALUES($2,$1,'ready','[{"label":"fixture"}]',now(),now()+interval '1 hour')`, user, draft)
			const draftRows = "SELECT count(*) FROM nutrition_recognition_drafts WHERE user_id=$1 AND id=$2"
			assertCount(1, draftRows+" AND state='ready' AND items<>'[]'", draft)
			request(http.MethodDelete, "/v1/nutrition/recognition/"+draft.String(), nil, 204)
			assertCount(1, draftRows+" AND state='discarded' AND items='[]'", draft)

			seedMeal := func() (id uuid.UUID) {
				t.Helper()
				seedOpen(model.FlagNutritionDiary, func() {
					meal, _, err := rig.st.CreateNutritionMeal(ctx, user, currentGrant(t, rig.st, user), model.NutritionMealInput{ClientRequestID: uuid.New(),
						ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
						Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}})
					if err != nil {
						t.Fatal(err)
					}
					id = meal.ID
				})
				return id
			}
			const mealRows = "SELECT count(*) FROM nutrition.meals WHERE user_id=$1 AND id=$2"
			meal := seedMeal()
			erase(nutritionPrefix+"/meals/"+meal.String(), mealRows, meal)

			seedOpen(model.FlagNutritionDiary, func() {
				if err := rig.st.PutFoodFavorite(ctx, user, food.ID, currentGrant(t, rig.st, user)); err != nil {
					t.Fatal(err)
				}
			})
			erase(nutritionPrefix+"/foods/"+food.ID.String()+"/favorite", "SELECT count(*) FROM nutrition.food_favorites WHERE user_id=$1 AND food_id=$2", food.ID)

			rig.sql("INSERT INTO nutrition.glucose_samples(user_id,measured_at,glucose_mg_dl) VALUES($1,now(),90)", user)
			erase(nutritionPrefix+"/glucose", "SELECT count(*) FROM nutrition.glucose_samples WHERE user_id=$1")

			rig.sql("INSERT INTO nutrition.n2r_profiles(user_id,body_mass_kg,sex) VALUES($1,70,'unspecified')", user)
			erase(nutritionPrefix+"/n2r/profile", "SELECT count(*) FROM nutrition.n2r_profiles WHERE user_id=$1")

			rig.sql("INSERT INTO nutrition.user_goal_profiles(user_id,settings,goal,active_from) VALUES($1,'{}','CYCLING_RACE',current_date)", user)
			erase("/v1/users/goal-profile", "SELECT count(*) FROM nutrition.user_goal_profiles WHERE user_id=$1")

			rig.sql("INSERT INTO athlete_status_periods(user_id,status,from_date) VALUES($1,'travelling',current_date)", user)
			erase("/v1/me/status", "SELECT count(*) FROM athlete_status_periods WHERE user_id=$1")

			seedDrink := func() uuid.UUID {
				t.Helper()
				id := uuid.New()
				seedOpen(model.FlagHydration, func() {
					_, _, err := rig.st.CreateHydrationLog(ctx, user, currentGrant(t, rig.st, user), model.HydrationLogInput{
						ClientLogID: id, VolumeML: 250, DrinkType: "water", LoggedAt: time.Now().UTC(), Timezone: "UTC", Source: "manual"})
					if err != nil {
						t.Fatal(err)
					}
				})
				return id
			}
			const drinkRows = "SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2"
			drink := seedDrink()
			assertCount(1, drinkRows+" AND deleted_at IS NULL AND volume_ml IS NOT NULL", drink)
			request(http.MethodDelete, "/v1/hydration/logs/"+drink.String(), nil, 204)
			assertCount(1, drinkRows+" AND deleted_at IS NOT NULL AND volume_ml IS NULL AND NOT unknown_delete", drink)

			// Both exports are generated on demand. Seed the data each response must include.
			meal = seedMeal()
			assertCount(1, mealRows, meal)
			var meals model.NutritionMealExportPage
			if err := json.Unmarshal(request(http.MethodGet, nutritionDiaryExportPath, nil, 200), &meals); err != nil || len(meals.Meals) != 1 || meals.Meals[0].ID != meal {
				t.Fatal("diary export did not include the seeded meal")
			}
			drink = seedDrink()
			assertCount(1, drinkRows+" AND deleted_at IS NULL", drink)
			var drinks model.HydrationExportPage
			if err := json.Unmarshal(request(http.MethodGet, hydrationExportPath, nil, 200), &drinks); err != nil || len(drinks.Logs) != 1 || drinks.Logs[0].ClientLogID != drink {
				t.Fatal("hydration export did not include the seeded log")
			}

			// Give withdrawal its own granted account, then exercise account erasure without a grant.
			user = rig.account()
			rig.sql("UPDATE users SET beta_access_at=now() WHERE id=$1", user)
			grant := currentGrant(t, rig.st, user)
			const healthConsent = "SELECT count(*) FROM consents WHERE user_id=$1 AND id=$2 AND kind='health_processing'"
			assertCount(1, healthConsent+" AND revoked_at IS NULL", grant.ID)
			request(http.MethodDelete, "/v1/me/consent", nil, 204)
			assertCount(1, healthConsent+" AND revoked_at IS NOT NULL", grant.ID)

			user = rig.account(true)
			rig.sql("UPDATE users SET beta_access_at=now() WHERE id=$1", user)
			const accounts = "SELECT count(*) FROM users WHERE id=$1"
			assertCount(1, accounts)
			request(http.MethodDelete, "/v1/me", nil, 200)
			assertCount(0, accounts)
		})
	}
}
