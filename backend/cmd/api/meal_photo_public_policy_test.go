package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestMealPhotoPublicPolicyGrant(t *testing.T) {
	rig := mealPhotoPolicyRig(t)
	for _, tc := range []struct {
		name, version string
		allow         []uuid.UUID
		status        int
	}{
		{"percentage_only_alpha_policy", "2026-12-08", nil, http.StatusUnprocessableEntity},
		{"allow_listed_alpha_policy", "2026-12-08", []uuid.UUID{rig.user}, http.StatusNoContent},
		{"percentage_only_beta_draft", "2026-12-17", nil, http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig.h.beta.PrivacyPolicyVersion = tc.version
			rig.h.namesMealPhoto = func(version, route string) bool {
				return version == tc.version && route == model.MealPhotoRouteAnthropic
			}
			rig.flag(model.FlagNutritionRecognition, true, 100, tc.allow)
			before := rig.ai()
			res := rig.do(rig.user, http.MethodPost, mealPhotoConsentPath, map[string]string{
				"purpose": model.AIPurposeMealPhoto, "choice": "granted", "policy_version": tc.version, "revision": before.Revision,
			})
			expectPhotoStatus(t, res, tc.status, "")
			after := rig.ai()
			if tc.status == http.StatusNoContent {
				if after.Revision == before.Revision || after.PolicyVersion == nil || *after.PolicyVersion != tc.version {
					t.Fatal("grant did not record the required policy with a new revision")
				}
				return
			}
			var body model.APIError
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body.Error != "invalid AI consent grant" {
				t.Fatalf("expected invalid AI consent grant, got %s", res.Body)
			}
			if after.Revision != before.Revision {
				t.Fatal("refused grant changed the revision")
			}
		})
	}
}
