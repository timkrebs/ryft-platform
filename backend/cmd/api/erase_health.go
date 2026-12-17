package main

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// HealthErased is the DELETE /v1/admin/users/{id}/health-data answer: the account and the rows erased, emptied or
// cleared per group (store.HealthErasureGroups); every group is present, 0 on a repeat. With dry_run=1 the counts are
// what the call would do and dry_run is true: nothing was written.
type HealthErased struct {
	ID     uuid.UUID           `json:"id"`
	DryRun bool                `json:"dry_run"`
	Erased store.HealthErasure `json:"erased"`
}

// eraseHealthData is DELETE /v1/admin/users/{id}/health-data[?dry_run=1] (key only, audited): the operator's erasure of
// the health data of an account that withdrew its consent and asked for it, without deleting the account (privacy
// policy §8). It is the manual path: from the policy that says so, a withdrawal erases by itself (erase_job.go, D442),
// and this route is for a user who withdrew before, or who writes anyway. A real run also marks the account's pending
// automatic jobs done, so the tick does not erase again. 404 for an unknown account (a short id too: the route is
// destructive, it takes the whole id), 409
// consent_active while the account has a current consent, a plain 409 for an account that never withdrew one, 200 with
// the counts otherwise; repeating it answers 200 with zeros. dry_run=1 (as the merge's) makes the same checks and
// answers the same counts and writes nothing. The work runs to the end even if the client hangs up (not past the
// shutdown's hard stop, httpx.Detach), so a client that gave up may find it done: the audit row says.
func (a admin) eraseHealthData(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "id not found: this route takes the whole account id")
		return
	}
	// Only an absent dry_run or exactly dry_run=1 is understood. Anything else (true, 0, an empty or a repeated one,
	// another parameter) is 422 and erases nothing: a destructive route never guesses what a flag meant.
	q, qerr := url.ParseQuery(r.URL.RawQuery) // not r.URL.Query(): it drops a pair it cannot parse, and would let it pass
	dryRun := false
	if qerr != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, "the only parameter is dry_run=1; nothing was erased")
		return
	}
	for key, values := range q {
		if key != "dry_run" || len(values) != 1 || values[0] != "1" {
			metrics.AdminRequests.WithLabelValues("invalid").Inc()
			httpx.WriteError(w, http.StatusUnprocessableEntity, "the only parameter is dry_run=1; nothing was erased")
			return
		}
		dryRun = true
	}
	auditTarget(r, id)
	auditDetail(r, "dry_run", dryRun)
	work, cancel := httpx.Detach(r.Context(), deleteTimeout)
	defer cancel()
	res, err := a.h.st.EraseHealthData(work, id, store.ErasureRules{Records: scoring.PersonalRecords, MaxHR: scoring.EstimatedMaxHR}, dryRun)
	switch {
	case errors.Is(err, store.ErrNotFound):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "id not found")
		return
	case errors.Is(err, store.ErrConsentActive):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeConsentActive,
			"the account has a current health-data consent: the user withdraws it in the app first")
		return
	case errors.Is(err, store.ErrNoWithdrawal):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusConflict, "the account has not withdrawn a health-data consent: nothing was erased")
		return
	case err != nil:
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	auditDetail(r, "rows", res.Total())
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	if dryRun {
		a.info(r, "health data erasure checked", "target_user", id.String()[:8], "rows", res.Total())
	} else {
		a.h.cache.forget(id)
		a.info(r, "health data erased", "target_user", id.String()[:8], "rows", res.Total())
	}
	httpx.WriteJSON(w, http.StatusOK, HealthErased{ID: id, DryRun: dryRun, Erased: res})
}
