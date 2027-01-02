package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestNutritionPilotRequiresNamingPolicy(t *testing.T) {
	const publishedPolicy = "2026-12-08"
	user := uuid.New()
	all := []model.FeatureFlag{{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{user}}}
	if !nutritionPilotEnabled(all, user) {
		t.Fatal("pilot rollout must be enabled for the account")
	}
	grant := &model.Consent{ID: 1, PolicyVersion: publishedPolicy}
	if store.PilotPolicy(nil).Grant(grant, publishedPolicy) != nil {
		t.Error("the current grant admits the pilot even though the policy excludes it")
	}
	draftGrant := &model.Consent{ID: 2, PolicyVersion: "2026-12-17"}
	if store.PilotPolicy(nil).Grant(draftGrant, publishedPolicy) != nil {
		t.Error("the draft grant admits the pilot while another policy is in force")
	}
	if store.PilotPolicy(nil).Grant(draftGrant, "2026-12-17") != nil {
		t.Error("the narrowed beta grant must refuse the pilot")
	}
	t.Run("glucose route", func(t *testing.T) {
		for _, withdraw := range []bool{false, true} {
			rig := newNutritionRig(t, func(h *handler) {
				h.beta.Consent = config.ModeOff
				h.beta.PrivacyPolicyVersion = publishedPolicy
				if withdraw {
					useNutritionPilotPolicy(h)
				}
			})
			u := rig.account()
			if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{u}}); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPut, nutritionPrefix+"/glucose", nil)
			req.Header.Set("Authorization", "Bearer "+u.String())
			payload := strings.NewReader(`{"samples":[{"timestamp":"2026-12-08T10:00:00Z","glucose_mg_dl":100}]}`)
			req.ContentLength = int64(payload.Len())
			read := false
			req.Body = io.NopCloser(hydrationReadFunc(func(p []byte) (int, error) {
				if withdraw && !read {
					if err := rig.st.RevokeConsent(t.Context(), u); err != nil {
						t.Fatal(err)
					}
				}
				read = true
				return payload.Read(p)
			}))
			res := httptest.NewRecorder()
			rig.srv.ServeHTTP(res, req)
			if res.Code != http.StatusForbidden || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired || read != withdraw {
				t.Fatalf("pilot write: withdrawal during read = %t, body read = %t, response = %d %s", withdraw, read, res.Code, res.Body)
			}
			var rows int
			if err := rig.pool.QueryRow(t.Context(), "SELECT count(*) FROM nutrition.glucose_samples WHERE user_id=$1", u).Scan(&rows); err != nil || rows != 0 {
				t.Fatalf("glucose rows = %d, want 0, error = %v", rows, err)
			}
		}
	})
}

func TestNutritionDiaryCohortAndIndependentErasure(t *testing.T) {
	rg := newNutritionRig(t, useNutritionPilotPolicy)
	ctx := context.Background()
	pilot, diary, outsider := rg.account(), rg.account(), rg.account()
	put := func(f model.FeatureFlag) {
		t.Helper()
		if _, _, err := rg.st.PutFlag(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	put(model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{pilot}})
	put(model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true, AllowUserIDs: []uuid.UUID{diary}})
	check := func(user uuid.UUID, method, path string, payload any, want int, out any) {
		t.Helper()
		r := rg.do(user, method, path, payload)
		if r.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, r.Code, want)
		}
		if out != nil {
			if err := json.Unmarshal(r.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var cfg model.RemoteConfig
	check(diary, http.MethodGet, "/v1/config", nil, 200, &cfg)
	if !cfg.Flags[model.FlagNutritionDiary] || cfg.Flags[model.FlagNutrition] {
		t.Fatalf("wrong diary flags: %v", cfg.Flags)
	}
	var food model.FoodDetail
	check(diary, http.MethodPost, nutritionPrefix+"/foods/custom", map[string]any{
		"client_request_id": uuid.New(), "name": "Diary fixture",
		"nutrients": []map[string]any{{"code": "energy_kcal", "amount": 200, "unit": "kcal", "reference_amount": 100, "reference_unit": "g"}},
	}, 200, &food)
	at := time.Now().UTC().Truncate(time.Second)
	day := at.Format(time.DateOnly)
	var meal model.NutritionMeal
	check(diary, http.MethodPost, nutritionPrefix+"/meals", model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: at,
		Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
		Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}}, 201, &meal)
	var total model.NutritionDaily
	check(diary, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil, 200, &total)
	if total.Meals != 1 || total.Nutrients["energy_kcal"].KnownSubtotal != 200 || total.N2R != nil || total.GlucoseScore != nil || total.NutritionScore != nil {
		t.Fatalf("diary returned wrong totals or advanced scores: %+v", total)
	}
	check(outsider, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil, 404, nil)
	check(diary, http.MethodGet, nutritionPrefix+"/n2r/profile", nil, 404, nil)
	check(diary, http.MethodPut, nutritionPrefix+"/glucose", `{}`, 404, nil)
	check(diary, http.MethodGet, nutritionPrefix+"/guidance/current", nil, 404, nil)
	check(diary, http.MethodGet, "/v1/coaching/daily-briefing", nil, 404, nil)
	check(pilot, http.MethodGet, nutritionPrefix+"/n2r/profile", nil, 200, nil)
	check(pilot, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil, 200, nil)
	put(model.FeatureFlag{Key: model.FlagNutritionDiary})
	path := nutritionPrefix + "/meals/" + meal.ID.String()
	check(uuid.Nil, http.MethodDelete, path, nil, 401, nil)
	check(outsider, http.MethodDelete, path, nil, 204, nil) // idempotent and conceals ownership
	if _, err := rg.st.NutritionMeal(ctx, diary, meal.ID); err != nil {
		t.Fatalf("another account removed the diary meal: %v", err)
	}
	check(diary, http.MethodDelete, path, nil, 204, nil)
	check(diary, http.MethodDelete, nutritionPrefix+"/glucose", nil, 204, nil)
	check(diary, http.MethodDelete, nutritionPrefix+"/n2r/profile", nil, 204, nil)
	check(diary, http.MethodDelete, "/v1/users/goal-profile", nil, 204, nil)
	check(diary, http.MethodDelete, "/v1/me/consent", nil, 204, nil)
}

func TestNutritionRoutesUseBearerFlagsConsentAndPrivateResponses(t *testing.T) {
	rg := newNutritionRig(t)
	a, b, noConsent := rg.account(), rg.account(), rg.account(true)
	body := map[string]any{"client_request_id": uuid.New(), "name": "private marker 12942"}
	path := nutritionPrefix + "/foods/custom"
	expect := func(user uuid.UUID, method, path string, body any, status int) string {
		t.Helper()
		r := rg.do(user, method, path, body)
		if r.Code != status {
			t.Fatalf("%s %s: got %d expected %d: %s", method, path, r.Code, status, r.Body)
		}
		return r.Body.String()
	}
	expect(uuid.Nil, http.MethodPost, path, body, http.StatusUnauthorized)
	expect(a, http.MethodPost, path, body, http.StatusNotFound)
	if _, _, err := rg.st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{a, b, noConsent}}); err != nil {
		t.Fatal(err)
	}
	expect(noConsent, http.MethodPost, path, body, http.StatusForbidden)
	encoded, _ := json.Marshal(body)
	injected := strings.TrimSuffix(string(encoded), "}") + `,"user_id":"` + b.String() + `"}`
	expect(a, http.MethodPost, path, injected, http.StatusBadRequest)
	expect(a, http.MethodPost, path, string(encoded)+` {}`, http.StatusBadRequest)
	expect(a, http.MethodPost, path, string(encoded)+strings.Repeat(" ", 64<<10), http.StatusRequestEntityTooLarge)
	var food model.FoodDetail
	raw := expect(a, http.MethodPost, path, body, http.StatusOK)
	if err := json.Unmarshal([]byte(raw), &food); err != nil {
		t.Fatal(err)
	}
	expect(b, http.MethodGet, nutritionPrefix+"/foods/"+food.ID.String(), nil, http.StatusNotFound)
	search := model.FoodSearch{Query: "private marker 12942"}
	var page model.FoodSearchPage
	raw = expect(b, http.MethodPost, nutritionPrefix+"/foods/search", search, http.StatusOK)
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Foods) != 0 {
		t.Fatalf("search leak: %s %v", raw, err)
	}
	raw = expect(a, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: "012345678905"}, http.StatusOK)
	var barcode model.FoodBarcodeResult
	if err := json.Unmarshal([]byte(raw), &barcode); err != nil || barcode.GTIN != "00012345678905" || len(barcode.Matches) != 0 {
		t.Fatalf("structured miss: %s %v", raw, err)
	}
	if logs := rg.logs.String(); strings.Contains(logs, "private marker 12942") || strings.Contains(logs, food.ID.String()) {
		t.Fatal("private nutrition input or identifier in API logs")
	}
}

func TestNutritionFavoriteOwnershipAndErasure(t *testing.T) {
	rig := newNutritionRig(t)
	ctx := context.Background()
	a, b, noConsent := rig.account(), rig.account(), rig.account(true)
	// The diary is a single-account pilot (D483): putFlag lists the account that acts next.
	putFlag := func(enabled bool, who uuid.UUID) {
		t.Helper()
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary,
			Enabled: enabled, AllowUserIDs: []uuid.UUID{who}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(user uuid.UUID, method, path string, body any, want int) []byte {
		t.Helper()
		r := rig.do(user, method, nutritionPrefix+path, body)
		if r.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, r.Code, want)
		}
		return r.Body.Bytes()
	}
	putFlag(true, a)
	body := check(a, http.MethodPost, "/foods/custom", model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Private fixture"}, 200)
	var f model.FoodDetail
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	detail := "/foods/" + f.ID.String()
	favorite := detail + "/favorite"
	check(uuid.Nil, http.MethodPut, favorite, nil, 401)
	putFlag(true, noConsent)
	check(noConsent, http.MethodPut, favorite, nil, 403)
	putFlag(true, b)
	check(b, http.MethodPut, favorite, nil, 404)
	putFlag(true, a)
	check(a, http.MethodPut, favorite, nil, 204)
	check(a, http.MethodPut, favorite, nil, 204)
	putFlag(true, b)
	check(b, http.MethodDelete, favorite, nil, 204)
	putFlag(true, a)
	body = check(a, http.MethodGet, detail+"?language=de-DE", nil, 200)
	if err := json.Unmarshal(body, &f); err != nil || f.Favorited == nil || !*f.Favorited {
		t.Fatal("owner's favorite missing after another user's DELETE")
	}
	putFlag(false, a)
	check(a, http.MethodPut, favorite, nil, 404)
	check(a, http.MethodDelete, favorite, nil, 204)
	putFlag(true, a)
	body = check(a, http.MethodGet, detail, nil, 200)
	if err := json.Unmarshal(body, &f); err != nil || f.Favorited == nil || *f.Favorited {
		t.Fatal("detail must advertise explicit false after erasure")
	}
}

func TestNutritionWriteSerializationFailure(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	for _, tc := range []struct {
		state  string
		status int
		retry  string
	}{{"40001", 503, "5"}, {"23503", 500, ""}} {
		r := httptest.NewRequest(http.MethodPost, "/v1/nutrition/meals", nil)
		w := httptest.NewRecorder()
		err := fmt.Errorf("meal write: %w", &pgconn.PgError{Code: tc.state, Message: "private database detail"})
		new(handler).nutritionWriteAnswer(w, r, http.StatusCreated, nil, err)
		if w.Code != tc.status || w.Header().Get("Retry-After") != tc.retry || strings.Contains(w.Body.String(), "private database detail") {
			t.Errorf("SQLSTATE %s: got %d %v %s", tc.state, w.Code, w.Header(), w.Body)
		}
	}
	if strings.Contains(logs.String(), "private database detail") {
		t.Fatal("nutrition write logged the database error text")
	}
}
