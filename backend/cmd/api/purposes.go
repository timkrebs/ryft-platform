package main

import (
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/model"
)

// The write rules of the manual-entry purposes (D478). Each is the one predicate its write routes admit by
// (diaryWrite, hydrationAccess) and GET /v1/config's purposes report, so the two cannot drift. They return
// model.PurposeWriteOpen, PurposeWriteConsentRequired or PurposeWriteNotSupported; the flag gate (off) is
// flags.FoodDiaryOn and flags.HydrationOn, checked by the route first.

// diaryWriteState is the food diary's write rule: the policy in force and the account's current grant both name the
// diary, and the grant passes the consent gate as enforced for writes (warn counts as on).
func (h *handler) diaryWriteState(u model.User) string {
	if !model.NamesFoodDiary(h.beta.PrivacyPolicyVersion) {
		return model.PurposeWriteNotSupported
	}
	if u.Consent == nil || !model.NamesFoodDiary(u.Consent.PolicyVersion) || !gate.ConsentAllows(h.writeConsentBeta(), u) {
		return model.PurposeWriteConsentRequired
	}
	return model.PurposeWriteOpen
}

// hydrationWriteState is hydration's write rule (D396): the policy in force names hydration, and under
// CONSENT_ENFORCE on or warn the account's grant is the policy in force and names hydration. Under off the
// consent gate admits every account, as gate.Consent does.
func (h *handler) hydrationWriteState(u model.User) string {
	if !h.namesHydration(h.beta.PrivacyPolicyVersion) {
		return model.PurposeWriteNotSupported
	}
	if !h.hydrationConsented(u) {
		u.Consent = nil
	}
	if !gate.ConsentAllows(h.writeConsentBeta(), u) {
		return model.PurposeWriteConsentRequired
	}
	return model.PurposeWriteOpen
}

// purposeStates is GET /v1/config's purposes for the caller: each route's flag gate, then its write rule.
func (h *handler) purposeStates(all []model.FeatureFlag, u model.User) *model.PurposeStates {
	return &model.PurposeStates{
		FoodDiary: model.PurposeStateOf(flags.FoodDiaryOn(all, u.ID), h.diaryWriteState(u)),
		Hydration: model.PurposeStateOf(flags.HydrationOn(all, u.ID), h.hydrationWriteState(u)),
	}
}
