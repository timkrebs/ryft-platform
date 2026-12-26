package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The operator's launch controls (D469; docs/API.md → Admin → Account block and maintenance): block and unblock an
// account, list, pause and resume the maintenance scopes. Each change commits with its admin_audit row (actor,
// route, status, request id, the reason and the scope in details). No log line holds a reason.

// The bounds of a reason and of a pause's Retry-After.
const (
	maxAdminReason        = 200
	defaultPauseRetrySec  = 300
	minPauseRetrySec      = 30
	maxPauseRetrySec      = 3600
	msgAdminReason        = "reason is required: 1-200 characters"
	msgPauseRetryAfter    = "retry_after_sec must be 30-3600"
	msgMaintenanceUnknown = "scope must be one of sync, training, imports, connections, scoring, push, all"
)

// readAdminBody decodes the body into v (unknown fields are a 400); an empty body is the zero value, so a missing
// reason is the 422 below rather than a 400. False when it answered.
func readAdminBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := httpx.ReadJSON(w, r, v, httpx.MaxBodyDefault); err != nil && !errors.Is(err, io.EOF) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteDecodeError(w, err)
		return false
	}
	return true
}

// adminReason trims a reason and says whether it has 1–200 characters.
func adminReason(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(s)
	return s, n >= 1 && n <= maxAdminReason
}

// blockAccount is POST /v1/admin/users/{id}/block; unblockAccount is DELETE.
func (a admin) blockAccount(w http.ResponseWriter, r *http.Request)   { a.setBlock(w, r, true) }
func (a admin) unblockAccount(w http.ResponseWriter, r *http.Request) { a.setBlock(w, r, false) }

func (a admin) setBlock(w http.ResponseWriter, r *http.Request, block bool) {
	var in model.AdminReason
	if !readAdminBody(w, r, &in) {
		return
	}
	reason, ok := adminReason(in.Reason)
	if !ok {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, msgAdminReason)
		return
	}
	id, ok := a.resolve(w, r, "id")
	if !ok {
		return
	}
	auditTarget(r, id)
	auditDetail(r, "reason", reason)
	entry := auditInTx(r, http.StatusNoContent)
	var err error
	if block {
		err = a.h.st.BlockAccount(r.Context(), id, entry)
	} else {
		err = a.h.st.UnblockAccount(r.Context(), id, entry)
	}
	switch {
	case errors.Is(err, store.ErrNotFound): // deleted between the lookup and the write
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "id not found")
		return
	case err != nil:
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	auditWritten(r)
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "account block set by the operator", "block", block, "target_user", id.String()[:8])
	w.WriteHeader(http.StatusNoContent)
}

// maintenance is GET /v1/admin/maintenance: every paused scope with who paused it and why. A failed read is a 500
// here; the app's routes fail closed on it instead.
func (a admin) maintenance(w http.ResponseWriter, r *http.Request) {
	list, err := a.h.st.MaintenancePauses(r.Context())
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	httpx.WriteJSON(w, http.StatusOK, model.AdminMaintenance{Paused: list})
}

// maintenanceScope is the request's {scope} when this build knows it; else it answers 422.
func maintenanceScope(w http.ResponseWriter, r *http.Request) (string, bool) {
	scope := r.PathValue("scope")
	if !model.KnownMaintenanceScope(scope) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, msgMaintenanceUnknown)
		return "", false
	}
	return scope, true
}

// pauseScope is POST /v1/admin/maintenance/{scope}: pauses it (a repeat keeps since and replaces the reason and
// retry_after_sec).
func (a admin) pauseScope(w http.ResponseWriter, r *http.Request) {
	scope, ok := maintenanceScope(w, r)
	if !ok {
		return
	}
	var in model.MaintenancePauseInput
	if !readAdminBody(w, r, &in) {
		return
	}
	reason, ok := adminReason(in.Reason)
	if !ok {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, msgAdminReason)
		return
	}
	retry := defaultPauseRetrySec
	if in.RetryAfterSec != nil {
		retry = *in.RetryAfterSec
	}
	if retry < minPauseRetrySec || retry > maxPauseRetrySec {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, msgPauseRetryAfter)
		return
	}
	auditDetail(r, "scope", scope)
	auditDetail(r, "retry_after_sec", retry)
	auditDetail(r, "reason", reason)
	if err := a.h.st.PauseScope(r.Context(), scope, retry, reason, auditInTx(r, http.StatusNoContent)); err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	auditWritten(r)
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "maintenance scope paused", "scope", scope, "retry_after_sec", retry)
	w.WriteHeader(http.StatusNoContent)
}

// resumeScope is DELETE /v1/admin/maintenance/{scope}: 204 also when it was not paused.
func (a admin) resumeScope(w http.ResponseWriter, r *http.Request) {
	scope, ok := maintenanceScope(w, r)
	if !ok {
		return
	}
	var in model.AdminReason
	if !readAdminBody(w, r, &in) {
		return
	}
	reason, ok := adminReason(in.Reason)
	if !ok {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, msgAdminReason)
		return
	}
	auditDetail(r, "scope", scope)
	auditDetail(r, "reason", reason)
	if err := a.h.st.ResumeScope(r.Context(), scope, auditInTx(r, http.StatusNoContent)); err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	auditWritten(r)
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "maintenance scope resumed", "scope", scope)
	w.WriteHeader(http.StatusNoContent)
}
