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
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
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

func TestMealPhotoRollout(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	const policy = "2026-12-17"
	rig.h.beta.PrivacyPolicyVersion = policy
	rig.h.namesMealPhoto = nil
	if err := rig.st.GrantConsent(t.Context(), rig.user, policy, nil); err != nil {
		t.Fatal(err)
	}
	bucket := flags.Bucket(rig.user, model.FlagNutritionRecognition)
	for _, tc := range []struct {
		name    string
		enabled bool
		rollout int
		allowed bool
	}{
		{"outside", true, bucket, false},
		{"inside", true, bucket + 1, true},
		{"off", false, 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig.flag(model.FlagNutritionRecognition, tc.enabled, tc.rollout, nil)
			rev := rig.ai().Revision
			grant := rig.do(rig.user, http.MethodPost, mealPhotoConsentPath, map[string]string{
				"purpose": model.AIPurposeMealPhoto, "choice": "granted", "policy_version": policy, "revision": rev,
			})
			grantStatus, photoStatus := http.StatusNotFound, http.StatusNotFound
			if tc.allowed {
				grantStatus, photoStatus = http.StatusUnprocessableEntity, http.StatusForbidden
			}
			expectPhotoStatus(t, grant, grantStatus, "")
			if rig.ai().Revision != rev {
				t.Error("refused grant changed the revision")
			}
			rig.req.AIConsentRevision = rig.ai().Revision
			rig.req.ClientRequestID = uuid.New()
			photoCode := ""
			if tc.allowed {
				photoCode = "ai_consent_required"
			}
			expectPhotoStatus(t, rig.photo(), photoStatus, photoCode)

			res := rig.do(rig.user, http.MethodGet, "/v1/config", nil)
			expectPhotoStatus(t, res, http.StatusOK, "")
			var config model.RemoteConfig
			if err := json.Unmarshal(res.Body.Bytes(), &config); err != nil {
				t.Fatal(err)
			}
			if on, present := config.Flags[model.FlagNutritionRecognition]; on != tc.allowed || !present {
				t.Errorf("recognition flag = %t (present: %t), want %t", on, present, tc.allowed)
			}
		})
	}
	if got := rig.recorder.Count(); got != 0 {
		t.Errorf("provider calls = %d, want 0", got)
	}
}

func TestAdminMealPhotoFlagRolloutBounds(t *testing.T) {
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
	for _, pct := range []int{0, 1, 50, 100} {
		res := request(http.MethodPut, mealFlagPath, fmt.Sprintf(`{"enabled":true,"rollout_pct":%d}`, pct))
		expectPhotoStatus(t, res, http.StatusOK, "")
	}
	before := request(http.MethodGet, flagsPath, "")
	expectPhotoStatus(t, before, http.StatusOK, "")
	for _, pct := range []int{-1, 101} {
		res := request(http.MethodPut, mealFlagPath, fmt.Sprintf(`{"enabled":false,"rollout_pct":%d}`, pct))
		expectPhotoStatus(t, res, http.StatusUnprocessableEntity, "")
	}
	after := request(http.MethodGet, flagsPath, "")
	expectPhotoStatus(t, after, http.StatusOK, "")
	if before.Body.String() != after.Body.String() {
		t.Error("rejected update changed the flags")
	}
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
		{"flag disabled before claim", func(rig *mealPhotoRig) {
			rig.h.photoAdmitted = func() { rig.flag(model.FlagNutritionRecognition, false, 100, []uuid.UUID{rig.user}) }
		}, http.StatusNotFound, ""},
		{"flag disabled before final check", func(rig *mealPhotoRig) {
			rig.h.photoClaimed = func() { rig.flag(model.FlagNutritionRecognition, false, 100, []uuid.UUID{rig.user}) }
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

func TestMealPhotoDispatchRechecksSandboxTester(t *testing.T) {
	for _, stage := range []string{"claim", "final check"} {
		t.Run(stage, func(t *testing.T) {
			rig := mealPhotoPolicyRig(t)
			ctx := t.Context()
			rig.h.plusConfig.Sandbox = "allowlist"
			rig.flag(plusFlag, false, 100, []uuid.UUID{rig.user})
			rig.sql("DELETE FROM plus_grants WHERE user_id=$1", rig.user)
			token, err := rig.st.PlusToken(ctx, rig.user)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			purchase := storekit.Transaction{OriginalID: "1", ID: "2", Product: "plus.monthly",
				Ownership: "PURCHASED", Environment: "Sandbox", Token: token.String(),
				PurchaseDate: now.Add(-time.Hour).UnixMilli(), SignedDate: now.UnixMilli(),
				ExpiresDate: now.Add(time.Hour).UnixMilli()}
			if _, err := rig.st.RecordPlus(ctx, purchase, nil, store.PlusEvidence{}, now); err != nil {
				t.Fatal(err)
			}
			if _, err := rig.st.BindPlus(ctx, purchase); err != nil {
				t.Fatal(err)
			}
			if err := rig.st.PutPlusSandboxTester(ctx, rig.user, "review fixture", "test"); err != nil {
				t.Fatal(err)
			}
			remove := func() {
				if err := rig.st.DeletePlusSandboxTester(ctx, rig.user); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "claim" {
				rig.h.photoAdmitted = remove
			} else {
				rig.h.photoClaimed = remove
			}
			expectPhotoStatus(t, rig.photo(), http.StatusForbidden, "plus_required")
			if got := rig.photos(); got != 0 {
				t.Errorf("counted %d photos, want zero", got)
			}
		})
	}
}

func TestDraftStopsAllowListedMealPhotoWithPreviousAIGrant(t *testing.T) {
	rig := mealPhotoPolicyRig(t)
	rig.h.namesMealPhoto = nil
	rig.h.beta.PrivacyPolicyVersion = publishedPrivacyPolicy
	if err := rig.st.GrantConsent(t.Context(), rig.user, publishedPrivacyPolicy, nil); err != nil {
		t.Fatal(err)
	}
	grant := func(policy string) *httptest.ResponseRecorder {
		return rig.do(rig.user, http.MethodPost, mealPhotoConsentPath, map[string]string{
			"purpose": model.AIPurposeMealPhoto, "choice": "granted", "policy_version": policy, "revision": rig.ai().Revision,
		})
	}
	expectPhotoStatus(t, grant(publishedPrivacyPolicy), 204, "")
	const draft = "2026-12-17"
	rig.h.beta.PrivacyPolicyVersion = draft
	if err := rig.st.GrantConsent(t.Context(), rig.user, draft, nil); err != nil {
		t.Fatal(err)
	}
	expectPhotoStatus(t, grant(draft), 422, "")
	rig.req.AIConsentRevision = rig.ai().Revision
	expectPhotoStatus(t, rig.photo(), 403, "ai_consent_required")
	if got := rig.photos(); got != 0 {
		t.Errorf("charged %d photos", got)
	}
}
