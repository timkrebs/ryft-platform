package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/aigateway/aigatewaytest"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
)

// TestNutritionPhotoIsPlusOnlyByDefault: without PLUS_FEATURES the photo feature is offered and needs Plus
// ("nutrition.photo": true), in the config, in what the API serves and in the policy the photo gate applies.
func TestNutritionPhotoIsPlusOnlyByDefault(t *testing.T) {
	t.Setenv("PLUS_FEATURES", "")
	t.Setenv("PLUS_SANDBOX", "")
	cfg, err := config.LoadPlus()
	if err != nil {
		t.Fatal(err)
	}
	for name, features := range map[string]map[string]bool{
		"DefaultPlusConfig": config.DefaultPlusConfig().Features,
		"LoadPlus":          cfg.Public.Features,
		"plusPublic":        new(handler).plusPublic().Features,
		"photoPlusPolicy":   new(handler).photoPlusPolicy().Features,
	} {
		if required, offered := features["nutrition.photo"]; !offered || !required {
			t.Errorf(`%s: "nutrition.photo" = %t (offered %t), want true`, name, required, offered)
		}
	}
}

// TestNutritionUnlockMatrix pins what the base tier and Plus unlock on the server. Search, barcode, private
// foods, favourites, meals and the daily total need the diary flag and the health-data consent only: no Plus,
// no AI consent and (today) no age. Photo recognition needs Plus, an adult age, the health-data consent and
// the AI consent. A photo never saves a meal.
func TestNutritionUnlockMatrix(t *testing.T) {
	for _, tc := range []struct {
		name      string
		edit      func(*mealPhotoRig)
		photo     int
		photoCode string
		writes    bool // diary writes allowed
	}{
		{"Plus", func(*mealPhotoRig) {}, 201, "", true},
		{"no Plus", func(r *mealPhotoRig) { r.sql("DELETE FROM plus_grants WHERE user_id=$1", r.user) }, 403, "plus_required", true},
		{"no Plus, no AI consent", func(r *mealPhotoRig) {
			r.sql("DELETE FROM plus_grants WHERE user_id=$1", r.user)
			r.sql("DELETE FROM ai_consents WHERE user_id=$1", r.user)
		}, 403, "plus_required", true},
		{"Plus, no AI consent", func(r *mealPhotoRig) { r.sql("DELETE FROM ai_consents WHERE user_id=$1", r.user) }, 403, "ai_consent_required", true},
		// The diary has no age gate today (open question, ticket C1): pinned as it is.
		{"no age", func(r *mealPhotoRig) { r.sql("UPDATE users SET birth_year=NULL WHERE id=$1", r.user) }, 404, "", true},
		{"consent withdrawn", func(r *mealPhotoRig) { r.withdrawHealth() }, 403, "consent_required", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
			code := fixtureEAN13("400000000707")
			food, _ := seedPublicFood(t, rig.pool, publicFood{name: "Skyr Natur", brand: "Marke A", kcal: 63, unit: "g",
				barcodes: []fixtureBarcode{{code, "DE"}}})
			tc.edit(rig)
			meals := func() int {
				t.Helper()
				return rig.count("SELECT count(*) FROM nutrition.meals WHERE user_id=$1", rig.user)
			}

			expectPhotoStatus(t, rig.photo(), tc.photo, tc.photoCode)
			if n := meals(); n != 0 {
				t.Fatalf("the photo route saved %d meals", n)
			}

			// Reads: open in every row.
			expectPhotoStatus(t, rig.do(rig.user, http.MethodPost, nutritionPrefix+"/foods/search",
				model.FoodSearch{Query: "Skyr", Language: "de-DE", Market: "DE"}), 200, "")
			expectPhotoStatus(t, rig.do(rig.user, http.MethodPost, nutritionPrefix+"/foods/barcode",
				model.FoodBarcodeQuery{Barcode: code, Market: "DE"}), 200, "")
			expectPhotoStatus(t, rig.do(rig.user, http.MethodGet, nutritionPrefix+"/foods/"+food.String(), nil), 200, "")
			day := time.Now().UTC().Format(time.DateOnly)
			expectPhotoStatus(t, rig.do(rig.user, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil), 200, "")

			// Writes: the consent decides, nothing else in this matrix.
			status, refusal := 200, ""
			if !tc.writes {
				status, refusal = 403, "consent_required"
			}
			expectPhotoStatus(t, rig.do(rig.user, http.MethodPost, nutritionPrefix+"/foods/custom",
				model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Matrix fixture"}), status, refusal)
			favorite := 204
			if !tc.writes {
				favorite = 403
			}
			expectPhotoStatus(t, rig.do(rig.user, http.MethodPut, nutritionPrefix+"/foods/"+food.String()+"/favorite", nil), favorite, refusal)
			created := 201
			if !tc.writes {
				created = 403
			}
			expectPhotoStatus(t, rig.do(rig.user, http.MethodPost, nutritionPrefix+"/meals", model.NutritionMealInput{
				ClientRequestID: uuid.New(), ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC", MealType: "snack",
				InputMethod: "barcode", Items: []model.NutritionMealItemInput{{FoodID: food, Quantity: 100, Unit: "g"}}}), created, refusal)
			want := 0
			if tc.writes {
				want = 1
			}
			if n := meals(); n != want {
				t.Fatalf("meals = %d, want %d", n, want)
			}
		})
	}
}

// TestNutritionDiaryWriteChecksConsentAtTheWrite: a withdrawal that lands after the request was admitted
// (while its body is read) refuses the write with 403 consent_required and stores nothing.
func TestNutritionDiaryWriteChecksConsentAtTheWrite(t *testing.T) {
	for _, tc := range []struct {
		path string
		body func(food uuid.UUID) any
	}{
		{"/meals", func(food uuid.UUID) any {
			return model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: time.Now().UTC().Truncate(time.Second),
				Timezone: "UTC", MealType: "snack", InputMethod: "manual_search",
				Items: []model.NutritionMealItemInput{{FoodID: food, Quantity: 100, Unit: "g"}}}
		}},
		{"/foods/custom", func(uuid.UUID) any {
			return model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Withdrawal fixture"}
		}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rig := newNutritionRig(t)
			user := rig.account()
			enableDiary(t, rig, user)
			food, _ := seedPublicFood(t, rig.pool, publicFood{name: "Skyr Natur", brand: "Marke A", kcal: 63, unit: "g"})
			raw, err := json.Marshal(tc.body(food))
			if err != nil {
				t.Fatal(err)
			}
			payload := strings.NewReader(string(raw))
			req := httptest.NewRequest(http.MethodPost, nutritionPrefix+tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+user.String())
			req.ContentLength = int64(payload.Len())
			withdrawn := false
			req.Body = io.NopCloser(hydrationReadFunc(func(p []byte) (int, error) {
				if !withdrawn {
					if err := rig.st.RevokeConsent(t.Context(), user); err != nil {
						t.Fatal(err)
					}
					withdrawn = true
				}
				return payload.Read(p)
			}))
			res := httptest.NewRecorder()
			rig.srv.ServeHTTP(res, req)
			if !withdrawn || res.Code != http.StatusForbidden || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired {
				t.Fatalf("withdrawn during the request = %t, response = %d %s", withdrawn, res.Code, res.Body)
			}
			if n := rig.count(`SELECT (SELECT count(*) FROM nutrition.meals WHERE user_id=$1)
				+ (SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1)
				+ (SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1)`, user); n != 0 {
				t.Fatalf("%d rows written after the withdrawal", n)
			}
		})
	}
}
