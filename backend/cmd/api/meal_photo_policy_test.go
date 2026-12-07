package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/aigateway/aigatewaytest"
	"github.com/timkrebs/ryft/internal/model"
)

func mealPhotoPolicyRig(t *testing.T) *mealPhotoRig {
	t.Helper()
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	t.Cleanup(func() {
		if got := rig.recorder.Count(); got != 0 {
			t.Errorf("recorded %d outbound requests, want zero", got)
		}
	})
	return rig
}

func TestMealPhotoAlphaScope(t *testing.T) {
	rig := mealPhotoPolicyRig(t)
	rig.flag(model.FlagNutritionRecognition, true, 100, nil)

	t.Run("photo", func(t *testing.T) {
		expectPhotoStatus(t, rig.photo(), http.StatusNotFound, "")
	})
	t.Run("grant", func(t *testing.T) {
		rev := rig.ai().Revision
		res := rig.do(rig.user, http.MethodPost, mealPhotoConsentPath, map[string]string{
			"purpose": model.AIPurposeMealPhoto, "choice": "granted", "policy_version": nutritionPolicy, "revision": rev,
		})
		if rig.ai().Revision != rev {
			t.Error("unlisted account's grant was recorded")
		}
		expectPhotoStatus(t, res, http.StatusNotFound, "")
	})
	t.Run("remote config", func(t *testing.T) {
		res := rig.do(rig.user, http.MethodGet, "/v1/config", nil)
		expectPhotoStatus(t, res, http.StatusOK, "")
		var config model.RemoteConfig
		if err := json.Unmarshal(res.Body.Bytes(), &config); err != nil {
			t.Fatal(err)
		}
		if on, present := config.Flags[model.FlagNutritionRecognition]; on || !present {
			t.Fatalf("nutrition.recognition = %t (present: %t), want false and present", on, present)
		}
	})
}

func TestAdminMealPhotoFlagRejectsRollout(t *testing.T) {
	rig := mealPhotoPolicyRig(t)
	key := uuid.NewString()
	admin := adminRoutes(rig.h, adminOptions{Key: key, Timeout: 5 * time.Second})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		res := httptest.NewRecorder()
		admin.ServeHTTP(res, req)
		return res
	}
	const flagsPath = "/v1/admin/flags"
	mealFlagPath := flagsPath + "/" + model.FlagNutritionRecognition
	before := request(http.MethodGet, flagsPath, "")
	expectPhotoStatus(t, before, http.StatusOK, "")
	bad := request(http.MethodPut, mealFlagPath, `{"enabled":false,"rollout_pct":1}`)
	if bad.Code != http.StatusUnprocessableEntity || !strings.Contains(bad.Body.String(), "alpha allow-list") {
		t.Errorf("positive rollout returned %d %s, want 422 naming the alpha allow-list", bad.Code, bad.Body)
	}
	after := request(http.MethodGet, flagsPath, "")
	expectPhotoStatus(t, after, http.StatusOK, "")
	if before.Body.String() != after.Body.String() {
		t.Error("rejected update changed the flags")
	}
	expectPhotoStatus(t, request(http.MethodPut, mealFlagPath,
		fmt.Sprintf(`{"enabled":true,"rollout_pct":0,"allow_user_ids":[%q]}`, rig.user.String())), http.StatusOK, "")
	expectPhotoStatus(t, request(http.MethodPut, flagsPath+"/today.redesign",
		`{"enabled":true,"rollout_pct":50}`), http.StatusOK, "")
}

func switchMealPhotoToVertex(rig *mealPhotoRig) {
	rig.gateway(map[string]string{"MEAL_PHOTO_PROVIDER": model.MealPhotoRouteVertex, "MEAL_PHOTO_VERTEX_PROJECT": "test-project"},
		aigateway.WithTokenSource(func(context.Context) (string, error) { return uuid.NewString(), nil }))
}

func TestMealPhotoGrantStopsAtProviderSwitch(t *testing.T) {
	rig := mealPhotoPolicyRig(t)
	switchMealPhotoToVertex(rig)
	expectPhotoStatus(t, rig.photo(), http.StatusForbidden, "ai_consent_required")
}

func TestMealPhotoDispatchTakesBackAfterPolicyChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*mealPhotoRig)
		status int
		code   string
	}{
		{"allow-list removed before final check", func(rig *mealPhotoRig) {
			rig.h.photoClaimed = func() { rig.flag(model.FlagNutritionRecognition, true, 100, nil) }
		}, http.StatusNotFound, ""},
		{"provider switched before claim", func(rig *mealPhotoRig) {
			rig.h.photoAdmitted = func() { switchMealPhotoToVertex(rig) }
		}, http.StatusConflict, "consent_changed"},
		{"provider switched before final check", func(rig *mealPhotoRig) {
			rig.h.photoClaimed = func() { switchMealPhotoToVertex(rig) }
		}, http.StatusConflict, "consent_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := mealPhotoPolicyRig(t)
			tc.change(rig)
			res := rig.photo()
			if got := rig.photos(); got != 0 {
				t.Errorf("counted %d photos, want zero", got)
			}
			var reserved int64
			var state string
			err := rig.pool.QueryRow(t.Context(), `SELECT m.reserved_micro_usd, a.state
				FROM model_spend_attempts a JOIN model_spend_monthly m USING (purpose, month)
				WHERE a.purpose=$1`, model.AIPurposeMealPhoto).Scan(&reserved, &state)
			if err != nil || reserved != 0 || state != "released" {
				t.Errorf("reservation = %d, attempt state = %q, want 0 and released: %v", reserved, state, err)
			}
			expectPhotoStatus(t, res, tc.status, tc.code)
		})
	}
}

func TestMealPhotoGrantRequiresConfiguredProvider(t *testing.T) {
	for _, tc := range []struct {
		provider, policyRoute string
	}{
		{model.MealPhotoRouteAnthropic, model.MealPhotoRouteVertex},
		{model.MealPhotoRouteVertex, model.MealPhotoRouteAnthropic},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			rig := mealPhotoPolicyRig(t)
			if tc.provider == model.MealPhotoRouteVertex {
				switchMealPhotoToVertex(rig)
			}
			named := map[string]string{nutritionPolicy: tc.policyRoute}
			rig.h.namesMealPhoto = func(version, route string) bool {
				mapped, ok := named[version]
				return ok && mapped == route
			}
			rev := rig.ai().Revision
			res := rig.do(rig.user, http.MethodPost, mealPhotoConsentPath, map[string]string{
				"purpose": model.AIPurposeMealPhoto, "choice": "granted", "policy_version": nutritionPolicy, "revision": rev,
			})
			if rig.ai().Revision != rev {
				t.Error("grant for the other provider was recorded")
			}
			expectPhotoStatus(t, res, http.StatusUnprocessableEntity, "")
			if !strings.Contains(res.Body.String(), "invalid AI consent grant") {
				t.Fatalf("unexpected grant refusal: %s", res.Body)
			}
		})
	}
}
