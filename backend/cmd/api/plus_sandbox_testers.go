package main

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/store"
)

func (a admin) plusSandboxTesters(w http.ResponseWriter, r *http.Request) {
	testers, err := a.h.st.PlusSandboxTesters(r.Context())
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	httpx.WriteJSON(w, http.StatusOK, testers)
}

func sandboxTesterID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	user, err := uuid.Parse(r.PathValue("user_id"))
	if err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "user_id not found")
		return uuid.Nil, false
	}
	auditTarget(r, user)
	return user, true
}

func (a admin) putPlusSandboxTester(w http.ResponseWriter, r *http.Request) {
	user, ok := sandboxTesterID(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpx.ReadJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteDecodeError(w, err)
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 200 || strings.ContainsRune(reason, 0) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, "reason must be 1-200 characters without NUL")
		return
	}
	actor, _ := adminActorFrom(r.Context())
	err := a.h.st.PutPlusSandboxTester(r.Context(), user, reason, actor.label())
	if errors.Is(err, store.ErrNotFound) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "user_id not found")
		return
	}
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "Plus sandbox tester set", "target_user", user)
	w.WriteHeader(http.StatusNoContent)
}

func (a admin) deletePlusSandboxTester(w http.ResponseWriter, r *http.Request) {
	user, ok := sandboxTesterID(w, r)
	if !ok {
		return
	}
	if err := a.h.st.DeletePlusSandboxTester(r.Context(), user); err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "Plus sandbox tester removed", "target_user", user)
	w.WriteHeader(http.StatusNoContent)
}
