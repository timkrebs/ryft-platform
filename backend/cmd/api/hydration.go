package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/hydration"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const (
	hydrationPrefix     = "/v1/hydration"
	hydrationExportPath = "/v1/me/hydration-export"
)

func (h *handler) hydrationRoutes(mux routeMux) {
	register := func(method, path string, fn http.HandlerFunc) {
		mux.HandleFunc(method+" "+hydrationPrefix+path, h.hydrationAccess(fn))
	}
	register("PUT", "/tags/{id}", h.putHydrationTag)
	register("POST", "/tags/{id}/restore", h.restoreHydrationTag)
	register("GET", "/tags/{id}", hydrationByID(h.st.HydrationTag))
	register("GET", "/tags", h.listHydrationTags)
	register("DELETE", "/tags/{id}", h.deleteHydrationTag)
	register("POST", "/logs", h.createHydrationLog)
	register("PATCH", "/logs/{id}", h.patchHydrationLog)
	register("DELETE", "/logs/{id}", h.deleteHydrationLog)
	register("GET", "/changes", h.hydrationChanges)
	register("GET", "/daily", h.hydrationDays(false))
	register("GET", "/summary", h.hydrationDays(true))
	mux.HandleFunc("GET "+hydrationExportPath, h.exportHydration)
}

func (h *handler) hydrationAccess(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			next(w, r)
			return
		}
		user := userOf(r)
		all, err := h.st.Flags(r.Context())
		if err != nil {
			hydrationAnswer(w, r, 0, nil, err)
			return
		}
		if !flags.HydrationOn(all, user.ID) {
			httpx.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			if !h.admitHydrationWrite(w, r) {
				return
			}
		}
		next(w, r)
	}
}

// admitHydrationWrite admits a hydration write by hydrationWriteState, the rule GET /v1/config's purposes report
// (D396, D478); anything but open is 403 consent_required.
func (h *handler) admitHydrationWrite(w http.ResponseWriter, r *http.Request) bool {
	if h.hydrationWriteState(userOf(r)) != model.PurposeWriteOpen {
		h.healthConsentRequired(w, r)
		return false
	}
	return true
}

func hydrationAnswer(w http.ResponseWriter, r *http.Request, status int, out any, err error) {
	switch {
	case err == nil && status == http.StatusNoContent:
		w.WriteHeader(status)
	case err == nil:
		httpx.WriteJSON(w, status, out)
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrPurposeOff):
		// ErrPurposeOff: the flag closed before the write committed; answered as the route's flag gate does (D478).
		httpx.NotFound(w, r)
	case errors.Is(err, store.ErrHydrationInvalid):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid hydration input")
	case errors.Is(err, store.ErrHydrationRevision):
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeRevisionConflict, "hydration revision conflict")
	case errors.Is(err, store.ErrHydrationConflict):
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeHydrationConflict, "hydration log conflicts with a saved record")
	case errors.Is(err, store.ErrHydrationTagLimit):
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeHydrationTagLimit, "hydration tag limit reached")
	case errors.Is(err, store.ErrHydrationTagDeleted):
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeHydrationTagDeleted, "hydration tag was deleted")
	case errors.Is(err, store.ErrHydrationSyncReset):
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeHydrationSyncReset, "hydration sync reset required")
	case errors.Is(err, context.DeadlineExceeded):
		httpx.Fail(w, r, context.DeadlineExceeded)
	default:
		// Constraint details and driver errors can quote submitted values.
		httpx.Fail(w, r, errors.New("hydration store operation failed"))
	}
}

func (h *handler) hydrationWriteAnswer(w http.ResponseWriter, r *http.Request, status int, out any, err error) {
	if !h.recoveryConsentChanged(w, r, err) {
		hydrationAnswer(w, r, status, out, err)
	}
}

// Preserve number tokens through the first decode so the typed decode can
// reject a fractional value even when float64 would round it to an integer.
type hydrationJSON json.RawMessage

func (b *hydrationJSON) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(b).UnmarshalJSON(data)
}

func readHydrationBody(w http.ResponseWriter, r *http.Request, in any) bool {
	// Decode the whole JSON value first so malformed JSON and semantic field
	// errors (including UUID and time parsing) can be answered separately.
	var raw hydrationJSON
	if err := httpx.ReadSingleJSON(w, r, &raw, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return false
	}
	if len(raw) == 0 || raw[0] != '{' {
		hydrationAnswer(w, r, 0, nil, store.ErrHydrationInvalid)
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(in); err != nil {
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			httpx.WriteError(w, http.StatusBadRequest, "unknown hydration field")
		} else {
			hydrationAnswer(w, r, 0, nil, store.ErrHydrationInvalid)
		}
		return false
	}
	return true
}

func hydrationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 || id == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid hydration id")
		return uuid.Nil, false
	}
	return id, true
}

func hydrationByID[O any](read func(context.Context, uuid.UUID, uuid.UUID) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id, ok := hydrationID(w, r); ok {
			out, err := read(r.Context(), userOf(r).ID, id)
			hydrationAnswer(w, r, http.StatusOK, out, err)
		}
	}
}

func (h *handler) namesHydration(version string) bool {
	names := h.hydrationPolicyNames
	if names == nil {
		names = model.NamesHydration
	}
	return names(version)
}

func (h *handler) hydrationConsented(user model.User) bool {
	return gate.Consented(h.beta, user) && h.namesHydration(user.Consent.PolicyVersion)
}

func (h *handler) deleteHydrationLog(w http.ResponseWriter, r *http.Request) {
	id, ok := hydrationID(w, r)
	if !ok {
		return
	}
	user, ctx := userOf(r), r.Context()
	// D396: the flag and naming grant only admit unknown-ID markers. A failed
	// flag read cannot block erasure of a saved log or erase recorded eligibility.
	var eligible bool
	if h.hydrationConsented(user) {
		all, err := h.st.Flags(ctx)
		eligible = err == nil && flags.HydrationOn(all, user.ID)
	}
	err := h.st.DeleteHydrationLog(ctx, user.ID, id, eligible)
	hydrationAnswer(w, r, http.StatusNoContent, nil, err)
}

func hydrationWriteStatus(created bool) int {
	if created {
		return http.StatusCreated
	}
	return http.StatusOK
}

func (h *handler) putHydrationTag(w http.ResponseWriter, r *http.Request) {
	id, ok := hydrationID(w, r)
	var in model.HydrationTagInput
	if ok && readHydrationBody(w, r, &in) {
		out, created, err := h.st.PutHydrationTag(r.Context(), userOf(r).ID, h.recoveryGrant(r), id, in)
		h.hydrationWriteAnswer(w, r, hydrationWriteStatus(created), out, err)
	}
}

func (h *handler) restoreHydrationTag(w http.ResponseWriter, r *http.Request) {
	id, ok := hydrationID(w, r)
	var in model.HydrationTagInput
	if ok && readHydrationBody(w, r, &in) {
		out, err := h.st.RestoreHydrationTag(r.Context(), userOf(r).ID, h.recoveryGrant(r), id, in)
		h.hydrationWriteAnswer(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) deleteHydrationTag(w http.ResponseWriter, r *http.Request) {
	id, ok := hydrationID(w, r)
	if !ok {
		return
	}
	q, queryErr := hydrationQuery(r.URL.RawQuery, "revision")
	revision, err := strconv.ParseUint(q.Get("revision"), 10, 31)
	if queryErr != nil || err != nil || revision == 0 {
		hydrationAnswer(w, r, 0, nil, store.ErrHydrationInvalid)
		return
	}
	err = h.st.DeleteHydrationTag(r.Context(), userOf(r).ID, id, int(revision))
	hydrationAnswer(w, r, http.StatusNoContent, nil, err)
}

func (h *handler) listHydrationTags(w http.ResponseWriter, r *http.Request) {
	out, err := h.st.HydrationTags(r.Context(), userOf(r).ID)
	hydrationAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) createHydrationLog(w http.ResponseWriter, r *http.Request) {
	var in model.HydrationLogInput
	if readHydrationBody(w, r, &in) {
		out, created, err := h.st.CreateHydrationLog(r.Context(), userOf(r).ID, h.recoveryGrant(r), in)
		h.hydrationWriteAnswer(w, r, hydrationWriteStatus(created), out, err)
	}
}

func (h *handler) patchHydrationLog(w http.ResponseWriter, r *http.Request) {
	id, ok := hydrationID(w, r)
	var in model.HydrationLogPatch
	if ok && readHydrationBody(w, r, &in) {
		out, err := h.st.PatchHydrationLog(r.Context(), userOf(r).ID, h.recoveryGrant(r), id, in)
		h.hydrationWriteAnswer(w, r, http.StatusOK, out, err)
	}
}

func hydrationQuery(raw string, keys ...string) (url.Values, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, store.ErrHydrationInvalid
	}
	for key, values := range q {
		if !slices.Contains(keys, key) || len(values) != 1 || values[0] == "" {
			return nil, store.ErrHydrationInvalid
		}
	}
	return q, nil
}

func hydrationPageQuery(raw, key string, defaultLimit int) (string, int, error) {
	q, err := hydrationQuery(raw, key, "limit")
	if err != nil {
		return "", 0, err
	}
	limit := defaultLimit
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			return "", 0, store.ErrHydrationInvalid
		}
	}
	return q.Get(key), limit, nil
}

func (h *handler) hydrationChanges(w http.ResponseWriter, r *http.Request) {
	since, limit, err := hydrationPageQuery(r.URL.RawQuery, "since", 200)
	if err != nil {
		hydrationAnswer(w, r, 0, nil, err)
		return
	}
	out, err := h.st.HydrationChanges(r.Context(), userOf(r).ID, since, limit)
	hydrationAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) exportHydration(w http.ResponseWriter, r *http.Request) {
	after, limit, err := hydrationPageQuery(r.URL.RawQuery, "after", 20)
	if err != nil {
		hydrationAnswer(w, r, 0, nil, err)
		return
	}
	out, err := h.st.ExportHydration(r.Context(), userOf(r).ID, after, limit)
	hydrationAnswer(w, r, http.StatusOK, out, err)
}

func hydrationDateRange(from, to string) (time.Time, time.Time, error) {
	first, firstErr := time.Parse(time.DateOnly, from)
	last, lastErr := time.Parse(time.DateOnly, to)
	if firstErr != nil || lastErr != nil || first.Year() == 0 || last.Before(first) || last.After(first.AddDate(0, 0, 30)) {
		return first, last, store.ErrHydrationInvalid
	}
	return first, last, nil
}

func (h *handler) hydrationDays(summary bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		keys := []string{"date"}
		if summary {
			keys = []string{"from", "to"}
		}
		q, err := hydrationQuery(r.URL.RawQuery, keys...)
		if err != nil {
			hydrationAnswer(w, r, 0, nil, err)
			return
		}
		from, to := q.Get("date"), q.Get("date")
		if summary {
			from, to = q.Get("from"), q.Get("to")
		}
		if _, _, err := hydrationDateRange(from, to); err != nil {
			hydrationAnswer(w, r, 0, nil, err)
			return
		}
		days, err := h.hydrationTotals(r.Context(), userOf(r), from, to)
		switch {
		case err != nil:
			hydrationAnswer(w, r, 0, nil, err)
		case summary:
			hydrationAnswer(w, r, http.StatusOK, days, nil)
		default:
			hydrationAnswer(w, r, http.StatusOK, days[0], nil)
		}
	}
}

func (h *handler) hydrationTotals(ctx context.Context, user model.User, from, to string) ([]model.HydrationDay, error) {
	days, err := h.st.HydrationDays(ctx, user.ID, from, to)
	if err != nil {
		return nil, err
	}
	var mass *float64
	personalized := h.namesHydration(h.beta.PrivacyPolicyVersion) && h.hydrationConsented(user)
	if personalized {
		current, err := h.currentWeighIn(ctx, user)
		if err != nil {
			return nil, err
		}
		if current != nil {
			mass = &current.KG
		}
	}
	var sweat []int
	if personalized && h.st.PilotPolicy.Grant(user.Consent, h.beta.PrivacyPolicyVersion) != nil {
		all, err := h.st.Flags(ctx)
		if err != nil {
			return nil, err
		}
		if nutritionPilotEnabled(all, user.ID) {
			sweat, err = h.st.HydrationSweat(ctx, user.ID, days, h.beta.PrivacyPolicyVersion, time.Now())
			if err != nil {
				return nil, err
			}
		}
	}
	for i := range days {
		var loss *int
		if sweat != nil {
			loss = &sweat[i]
		}
		days[i].Goal = hydration.Goal(mass, loss)
	}
	return days, nil
}
