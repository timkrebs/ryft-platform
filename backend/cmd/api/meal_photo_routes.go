package main

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

func (h *handler) mealPhotoPolicyNames() func(version, route string) bool {
	if h.namesMealPhoto != nil {
		return h.namesMealPhoto
	}
	return model.NamesMealPhotoAI
}

func (h *handler) postAIConsent(w http.ResponseWriter, r *http.Request) {
	var body model.AIConsentPost
	if err := readPhotoJSON(w, r, httpx.MaxBodyDefault, &body); err != nil {
		writePhotoDecodeError(w, r, err)
		return
	}
	purpose, ok := body.PurposeOrDefault()
	switch {
	case !ok:
		httpx.WriteError(w, 422, "invalid AI consent purpose")
		return
	case purpose != model.AIPurposeMealPhoto:
		httpx.NotFound(w, r)
		return
	}
	u := userOf(r)
	ctx := r.Context()
	switch body.Choice {
	case "declined":
		policy := clipAIConsentText(body.PolicyVersion, 32)
		app := clipAIConsentText(body.AppVersion, 64)
		if err := h.st.DeclineAIConsent(ctx, u.ID, purpose, policy, app); err != nil {
			h.photoError(w, r, err)
			return
		}
	case "granted":
		// Only a declined choice is on the narrow path (D469): a blocked account or a build below the hard minimum
		// is refused a grant in the contract's order, before the invite gate.
		switch {
		case u.Blocked():
			h.launch.RefuseBlocked(w, r)
			return
		case h.launch.BelowHard(r):
			h.launch.RefuseUpdate(w, r)
			return
		}
		if !gate.Invite(w, r, h.beta.Gate, u, "api") {
			return
		}
		all, err := h.st.Flags(ctx)
		if err != nil {
			h.photoError(w, r, err)
			return
		}
		if !flags.Enabled(all, model.FlagNutritionRecognition, u.ID) {
			httpx.NotFound(w, r)
			return
		}
		revision, ok := body.GrantRevision()
		if !ok || !store.RecognitionAdult(u, time.Now()) || body.PolicyVersion == "" || body.PolicyVersion != h.beta.PrivacyPolicyVersion ||
			body.PolicyVersion != clipAIConsentText(body.PolicyVersion, 32) ||
			body.AppVersion != clipAIConsentText(body.AppVersion, 64) || !h.mealPhotoPolicyNames()(body.PolicyVersion, h.photoConfig.Provider) {
			httpx.WriteError(w, 422, "invalid AI consent grant")
			return
		}
		if err := h.st.GrantMealPhotoAIConsent(ctx, u.ID, body.PolicyVersion, body.AppVersion, revision); errors.Is(err, store.ErrConsentGrantsPaused) {
			writeConsentGrantsPaused(w, r)
			return
		} else if errors.Is(err, store.ErrAIConsentRequired) {
			httpx.WriteError(w, 422, "invalid AI consent grant")
			return
		} else if err != nil {
			h.photoError(w, r, err)
			return
		}
	default:
		httpx.WriteError(w, 422, "choice must be granted or declined")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func clipAIConsentText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}

func recognitionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.NotFound(w, r)
		return id, false
	}
	return id, true
}

func (h *handler) getRecognition(w http.ResponseWriter, r *http.Request) {
	id, ok := recognitionID(w, r)
	if !ok {
		return
	}
	draft, err := h.st.RecognitionDraft(r.Context(), userOf(r).ID, id, time.Now(), h.beta.PrivacyPolicyVersion)
	if err != nil {
		h.photoError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, draft)
}

func (h *handler) deleteRecognition(w http.ResponseWriter, r *http.Request) {
	id, ok := recognitionID(w, r)
	if !ok {
		return
	}
	if err := h.st.DiscardRecognitionDraft(r.Context(), userOf(r).ID, id); err != nil {
		h.photoError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) confirmRecognition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userOf(r)
	all, err := h.st.Flags(ctx)
	if err != nil {
		h.photoError(w, r, err)
		return
	}
	// The diary routes' flag gate, which the store re-reads in the confirm transaction (D478).
	if !flags.FoodDiaryOn(all, u.ID) {
		httpx.NotFound(w, r)
		return
	}
	// Saving a meal is a diary write: the policy in force must name the diary (D433).
	if !model.NamesFoodDiary(h.beta.PrivacyPolicyVersion) || !gate.Consented(h.beta, u) {
		h.healthConsentRequired(w, r)
		return
	}
	id, ok := recognitionID(w, r)
	if !ok {
		return
	}
	var body model.NutritionRecognitionConfirm
	if err := httpx.ReadSingleJSON(w, r, &body, httpx.MaxBodyDefault); err != nil {
		writePhotoDecodeError(w, r, err)
		return
	}
	if !validRecognitionConfirm(body) {
		h.photoError(w, r, nutrition.ErrInvalid)
		return
	}
	health := func(tx pgx.Tx) error {
		return store.RequireDiaryGrant(ctx, tx, u.ID, u.Consent)
	}
	policy := h.photoPolicy()
	meal, created, err := h.st.ConfirmRecognitionItems(ctx, u.ID, id, body, time.Now(), health, &policy)
	if err != nil {
		h.photoError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, meal)
}

func validRecognitionConfirm(body model.NutritionRecognitionConfirm) bool {
	if len(body.Items) < 1 || len(body.Items) > 50 || body.ConsumedAt != nil && body.ConsumedAt.IsZero() ||
		body.Timezone != nil && *body.Timezone == "" || body.MealType != nil && *body.MealType == "" {
		return false
	}
	for _, item := range body.Items {
		if item.FoodID == uuid.Nil || !nutrition.Quantity(item.Quantity) {
			return false
		}
		switch item.Unit {
		case "g", "ml":
			if item.PortionID != nil {
				return false
			}
		case "portion", "serving":
			if item.PortionID == nil || *item.PortionID == uuid.Nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (a admin) recognitionExport(w http.ResponseWriter, r *http.Request) {
	id, ok := a.resolve(w, r, "id")
	if !ok {
		return
	}
	auditTarget(r, id)
	export, err := a.h.st.RecognitionExport(r.Context(), id, time.Now())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpx.NotFound(w, r)
		} else {
			httpx.WriteError(w, 500, "internal error")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, export)
}

const recognitionMemoryPath = "/v1/nutrition/recognition/memory"

func (h *handler) deleteRecognitionMemory(w http.ResponseWriter, r *http.Request) {
	if err := h.st.EraseRecognitionMemory(r.Context(), userOf(r).ID); err != nil {
		h.photoError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a admin) recognitionCorrections(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "correction rates take no query parameters")
		return
	}
	out, err := a.h.st.RecognitionCorrections(r.Context(), time.Now())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, out)
}
