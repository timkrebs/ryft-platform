package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// The erasure of an account's health data after a withdrawal runs by itself (D442) for a withdrawal that has a job (a
// row with erase_due_at: the store sets it when the serving policy or the withdrawn consent's own version says a
// withdrawal erases, model.ErasesHealthDataOnWithdrawal). Three triggers run the same store method,
// RunDueHealthErasure, which does nothing when no job is pending, so they cannot erase twice:
//   - the withdrawal (deleteConsent), after its own transaction committed, before the answer, when a cheap read finds
//     a job (so it does not depend on the version this instance serves);
//   - a grant that found the job still pending (postConsent), which must not bring erased data back;
//   - the api's tick step "health data erasure", which retries what failed.
// The operator's route (DELETE /v1/admin/users/{id}/health-data) stays the manual path.

const (
	// inlineErasureBudget bounds the erasure a withdrawal or a grant runs before it answers: under Cloud Run's 60 s
	// request timeout for the api, so the answer is still written even with the withdrawal's own transaction before it.
	// The work is detached from the request's own 15 s deadline and from a client that hangs up (httpx.Detach). What
	// does not finish in time is rolled back and left to the tick.
	inlineErasureBudget = 40 * time.Second
	// grantRetryBudget bounds the grant's second attempt, after its erasure: on a context of its own, since the
	// request's 15 s may be spent by then.
	grantRetryBudget = 10 * time.Second
	// consentLockWait is the most a withdrawal or a grant waits for the account's locks while an erasure of the account
	// is pending, so that repeated requests cannot hold the instance's database connections behind a running erasure.
	consentLockWait = 2 * time.Second
	// tickErasureBudget is the tick step's own deadline, like providerStepBudget, inside the tick's 45 s.
	tickErasureBudget = 25 * time.Second
	// tickErasureBatch bounds the accounts one tick tries, so a step that finds many does not take the tick's time.
	tickErasureBatch = 5
	// erasureOverdueAfter is the age at which a pending erasure is an ERROR line for the operator.
	erasureOverdueAfter = 24 * time.Hour
)

// healthErasureRules are the scoring package's pure rules the store cannot import.
func healthErasureRules() store.ErasureRules {
	return store.ErasureRules{Records: scoring.PersonalRecords, MaxHR: scoring.EstimatedMaxHR}
}

// runHealthErasure runs the account's pending erasure once, counts it and logs it, for one trigger ("withdrawal", "grant"
// or "tick"). No pending job is a normal answer (nil). An error is logged and counted here and returned: the
// withdrawal and the tick go on, the grant answers 503. The log names the account by its first eight hex digits and
// the row total, never a value.
func (h *handler) runHealthErasure(ctx context.Context, user uuid.UUID, trigger string) error {
	res, ran, err := h.st.RunDueHealthErasure(ctx, user, healthErasureRules())
	switch {
	case err != nil:
		metrics.HealthErasures.WithLabelValues(trigger, "error").Inc()
		h.log.WarnContext(ctx, "health data erasure failed", "target_user", user.String()[:8], "trigger", trigger, "err", err)
		return err
	case !ran:
		metrics.HealthErasures.WithLabelValues(trigger, "nothing").Inc()
		return nil
	}
	metrics.HealthErasures.WithLabelValues(trigger, "ok").Inc()
	if h.cache != nil {
		h.cache.forget(user)
	}
	h.log.InfoContext(ctx, "health data erased", "target_user", user.String()[:8], "trigger", trigger, "rows", res.Total())
	return nil
}

// errErasureBusy is eraseInline's answer while this instance already runs an erasure for a request.
var errErasureBusy = errors.New("another erasure runs on this instance")

// eraseInline is runHealthErasure for a request: detached from the request's deadline and from a client that hangs up,
// inside inlineErasureBudget. One at a time per instance: an erasure holds a database connection (of the instance's
// four) and the account's locks for as long as it runs, so parallel requests, such as repeated DELETEs of one account,
// must not each start one. When one runs, the job is left to the tick (the withdrawal still answers 204) and a grant
// answers 503.
func (h *handler) eraseInline(r *http.Request, user uuid.UUID, trigger string) error {
	if !h.inlineErasure.TryLock() {
		metrics.HealthErasures.WithLabelValues(trigger, "busy").Inc()
		return errErasureBusy
	}
	defer h.inlineErasure.Unlock()
	work, cancel := httpx.Detach(r.Context(), inlineErasureBudget)
	defer cancel()
	return h.runHealthErasure(work, user, trigger)
}

// consentLockWait is how long a consent change of the account may wait for its locks: two seconds while the account has
// a pending erasure (which may be running and holding them), no limit otherwise. A failed read of the job means no limit:
// the read is only an optimisation of the wait.
func (h *handler) consentLockWait(ctx context.Context, user uuid.UUID) time.Duration {
	if pending, err := h.st.HasPendingHealthErasure(ctx, user); err == nil && pending {
		return consentLockWait
	}
	return 0
}

// eraseAfterWithdrawal runs the erasure of a withdrawal on its request when the account has a pending job, found by a
// read with no lock: so repeated DELETEs, and withdrawals without a job, never open the erasure's transaction. It
// never fails the withdrawal: whatever happens, the job stays for the tick.
func (h *handler) eraseAfterWithdrawal(r *http.Request, user uuid.UUID) {
	pending, err := h.st.HasPendingHealthErasure(r.Context(), user)
	if err != nil {
		h.log.WarnContext(r.Context(), "health data erasure check failed", "err", err)
		return
	}
	if pending {
		_ = h.eraseInline(r, user, "withdrawal")
	}
}

// writeErasurePending is the answer of a grant whose account's erasure could not finish: nothing was recorded, and
// the app sends the same request again. Not a coded error, like the paused grants (D432): the app retries a 503 as it is.
func writeErasurePending(w http.ResponseWriter, r *http.Request) {
	metrics.Consents.WithLabelValues("erasure_pending").Inc()
	w.Header().Set("Retry-After", "30")
	httpx.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable, send the request again")
}

// runDueErasures is the tick's step "health data erasure": the accounts with a pending erasure, the ones that waited
// longest since their last try first, at most tickErasureBatch of them, one after the other. One account's failure does
// not stop the others; the step then returns an error without an id or a value, so the tick says it failed
// (docs/OBSERVABILITY.md, the tick's log lines). It also sets the backlog gauges and writes the ERROR line for a job that is
// older than 24 hours.
func (h *handler) runDueErasures(ctx context.Context) error {
	due, err := h.st.DueHealthErasures(ctx, tickErasureBatch)
	if err != nil {
		return errors.New("list pending health data erasures")
	}
	failed := 0
	for _, d := range due {
		if ctx.Err() != nil {
			h.reportErasureBacklog(ctx)
			return fmt.Errorf("the health data erasure ran out of its %s, the next tick goes on", tickErasureBudget)
		}
		if err := h.runHealthErasure(ctx, d.User, "tick"); err != nil {
			failed++
		}
	}
	overdue := h.reportErasureBacklog(ctx)
	switch {
	case failed > 0:
		return fmt.Errorf("health data erasure failed for %d of %d accounts", failed, len(due))
	case overdue > 0:
		// A job past 24 hours keeps the step failing even on a tick that tried nothing (the job may be in its hour of
		// rest after a failed try), so the tick's alert opens and stays open until it is done.
		return fmt.Errorf("health data erasure is overdue for %d accounts", overdue)
	}
	return nil
}

// reportErasureBacklog sets the gauges and writes the ERROR line when a job has waited past erasureOverdueAfter. It
// reads after the run, so a job that this tick finished is not reported, and on its own short deadline, since the
// step's may be spent. It returns the number of accounts that are overdue (0 when the backlog cannot be read).
func (h *handler) reportErasureBacklog(ctx context.Context) int {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	b, err := h.st.HealthErasureBacklog(ctx, erasureOverdueAfter)
	if err != nil {
		h.log.WarnContext(ctx, "health data erasure backlog unreadable", "err", err)
		return 0
	}
	metrics.HealthErasurePending.Set(float64(b.Pending))
	oldest := time.Duration(0)
	if b.OldestDue != nil {
		oldest = max(time.Since(*b.OldestDue), 0)
	}
	metrics.HealthErasureOldestSeconds.Set(oldest.Seconds())
	if b.Overdue > 0 {
		// The operator's cue (docs/OPERATIONS.md, Erasure after a withdrawal): a job that cannot finish by itself is
		// run by hand. Counts only, no account.
		h.log.ErrorContext(ctx, "health data erasure overdue", "accounts", b.Overdue, "oldest_hours", int(oldest.Hours()))
	}
	return b.Overdue
}
