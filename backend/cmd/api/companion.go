package main

import (
	"errors"
	"net/http"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func (h *handler) getCompanion(w http.ResponseWriter, r *http.Request) {
	out, err := h.st.Companion(r.Context(), userOf(r).ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *handler) putCompanion(w http.ResponseWriter, r *http.Request) {
	var in model.CompanionPut
	if err := httpx.ReadSingleJSON(w, r, &in, 4096); err != nil {
		httpx.WriteError(w, 400, "invalid companion preference")
		return
	}
	if !in.Valid() {
		httpx.WriteError(w, 422, "invalid companion preference")
		return
	}
	u := userOf(r)
	out, err := h.st.PutCompanion(r.Context(), u.ID, u.Consent, in)
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpx.WriteError(w, 404, "not found")
	case errors.Is(err, store.ErrHealthKitConsentChanged):
		httpx.WriteCodedError(w, r, 403, model.CodeConsentRequired, "current consent required")
	case errors.Is(err, store.ErrCompanionConflict):
		httpx.WriteCodedError(w, r, 409, model.CodeRevisionConflict, "read the companion preference again")
	case err != nil:
		httpx.Fail(w, r, err)
	default:
		httpx.WriteJSON(w, 200, out)
	}
}
