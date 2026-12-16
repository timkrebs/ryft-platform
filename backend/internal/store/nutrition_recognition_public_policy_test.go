package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestRecognitionPolicyPublicGrant(t *testing.T) {
	policy := RecognitionPolicy{ProviderRoute: model.MealPhotoRouteAnthropic}
	choice, decidedAt := "granted", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		health, version   string
		allowListed, want bool
	}{
		{"2026-12-08", "2026-12-08", false, false},
		{"2026-12-08", "2026-12-08", true, true},
		{"2026-12-17", "2026-12-17", false, false},
		{"2026-12-17", "2026-12-17", true, false},
		{"2026-12-17", "2026-12-08", true, false},
	} {
		policy.HealthVersion = tc.health
		state := model.AIConsentPurposeState{Choice: &choice, PolicyVersion: &tc.version, DecidedAt: &decidedAt}
		if got := policy.AIGranted(state, tc.allowListed); got != tc.want {
			t.Errorf("policy %s, allow-listed %t: got %t, want %t", tc.version, tc.allowListed, got, tc.want)
		}
	}
	policy.ProviderRoute = model.MealPhotoRouteVertex
	version := "2026-12-08"
	policy.HealthVersion = version
	if policy.AIGranted(model.AIConsentPurposeState{Choice: &choice, PolicyVersion: &version, DecidedAt: &decidedAt}, true) {
		t.Fatal("public policy accepted a grant for a different provider route")
	}
}

func TestRecognitionPublicPolicyAdmissionAndDispatch(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		allow, revoke bool
		refusal       string
	}{
		{name: "percentage_only_alpha_policy", version: "2026-12-08", refusal: "admission"},
		{name: "removed_from_allow_list_before_claim", version: "2026-12-08", allow: true, revoke: true, refusal: "claim"},
		{name: "removed_from_allow_list_before_send", version: "2026-12-08", allow: true, revoke: true, refusal: "final check"},
		{name: "allow_listed_alpha_policy", version: "2026-12-08", allow: true},
		{name: "percentage_only_beta_draft", version: "2026-12-17", refusal: "admission"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := recognitionTest(t, true, false)
			ctx := t.Context()
			r.policy.HealthVersion = tc.version
			recognitionOK(t, r.st.GrantConsent(ctx, r.user, tc.version, nil))
			r.policy.NamesMealPhotoAI = nil
			recognitionOK(t, r.st.GrantAIConsent(ctx, r.user, model.AIPurposeMealPhoto, tc.version, "test-app", r.state(t, r.user).Revision))
			setFlag := func(allow bool) {
				t.Helper()
				var users []uuid.UUID
				if allow {
					users = append(users, r.user)
				}
				_, _, err := New(r.db).PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionRecognition,
					Enabled: true, RolloutPct: 100, AllowUserIDs: users})
				recognitionOK(t, err)
			}
			setFlag(tc.allow)
			a, err := r.st.AdmitRecognition(ctx, r.input(t))
			if tc.refusal == "admission" {
				recognitionError(t, err, ErrAIConsentRequired)
				r.counts(t, 0, 0)
				return
			}
			recognitionOK(t, err)
			if tc.revoke && tc.refusal == "claim" {
				setFlag(false)
			}
			in := r.dispatch(a)
			open := func() error { return nil }
			err = r.st.ClaimRecognition(ctx, in, open)
			if tc.refusal == "claim" {
				recognitionError(t, err, ErrConsentChanged)
				r.counts(t, 0, 0)
				return
			}
			recognitionOK(t, err)
			if tc.revoke {
				setFlag(false)
			}
			sent := false
			err = r.st.FinalCheckRecognition(ctx, in, open, func(context.Context) error {
				sent = true
				return nil
			})
			if tc.refusal == "final check" {
				recognitionError(t, err, ErrConsentChanged)
				r.counts(t, 0, 0)
			} else {
				recognitionOK(t, err)
				r.counts(t, 1, 1)
			}
			if want := tc.refusal == ""; sent != want {
				t.Errorf("provider write called = %t, want %t", sent, want)
			}
		})
	}
}
