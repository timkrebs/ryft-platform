package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// MergeAnswer is POST /v1/admin/users/{id}/merge-into/{to}: the plan (dry run)
// or what happened.
type MergeAnswer struct {
	From       mergeSide          `json:"from"`
	To         mergeSide          `json:"to"`
	DryRun     bool               `json:"dry_run"`
	Tables     []store.MergeTable `json:"tables"`
	Consent    string             `json:"consent"`     // copied (to never decided), kept (to has one), withdrawn (to withdrew, from's grant not copied), none
	BetaAccess string             `json:"beta_access"` // copied, kept, none
	Rescore    *dayRange          `json:"rescore"`     // to's days rescored after the move
	Deleted    *AccountDeleted    `json:"deleted"`     // from, through the account deletion path
	// Connections is how many connections from still holds: the merge refuses (409 merge_has_connections) while it
	// is above 0, force or not; the dry run reports it (D257).
	Connections int `json:"connections"`
}

type mergeSide struct {
	ID         uuid.UUID `json:"id"`
	ShortID    string    `json:"short_id"`
	DaysScored int       `json:"days_scored"`
}

type dayRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// merge is POST /v1/admin/users/{id}/merge-into/{to}[?dry_run=1][&force=1]
// (D90): everything of {id} moves to {to}, in one transaction; to's rows win
// where both have one; to is rescored over the moved data's days. {id} is erased in the
// same transaction as the move (RFT-88, D302: no write can land on it in between), then,
// as after DELETE /v1/me, its Supabase auth user, Apple grant and provider grants are
// ended. A second call answers 404: from is gone. It refuses to merge the account with
// more scored days into the smaller one unless force=1.
func (a admin) merge(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	dryRun, force := q.Get("dry_run") == "1", q.Get("force") == "1"
	from, ok := a.resolve(w, r, "id")
	if !ok {
		return
	}
	to, ok := a.resolve(w, r, "to")
	if !ok {
		return
	}
	auditTarget(r, from)
	auditDetail(r, "into", to.String())
	auditDetail(r, "dry_run", dryRun)
	auditDetail(r, "force", force)
	if from == to {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, 422, "an account cannot be merged into itself")
		return
	}
	ctx := r.Context()
	ans := MergeAnswer{DryRun: dryRun, From: mergeSide{ID: from, ShortID: from.String()[:8]}, To: mergeSide{ID: to, ShortID: to.String()[:8]}}
	var err error
	if ans.From.DaysScored, err = a.h.st.ScoredDays(ctx, from); err == nil {
		ans.To.DaysScored, err = a.h.st.ScoredDays(ctx, to)
	}
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	if ans.Connections, err = a.h.st.LiveConnectionCount(ctx, from); err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	if ans.Connections > 0 && !dryRun {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeMergeHasConnections, fmt.Sprintf("%s still holds %d connection(s): ask the user to disconnect first",
			ans.From.ShortID, ans.Connections))
		return
	}
	if ans.From.DaysScored > ans.To.DaysScored && !force {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusConflict, fmt.Sprintf("%s has %d scored days and %s %d: that looks like the wrong way round "+
			"(merge the smaller into the larger), or add force=1", ans.From.ShortID, ans.From.DaysScored, ans.To.ShortID, ans.To.DaysScored))
		return
	}
	// Nutrition is still dark. A merge would otherwise delete data that
	// has no transfer policy, including private catalog and goal history.
	allFlags, err := a.h.st.Flags(ctx)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	hasNutrition, err := a.h.st.HasNutritionData(ctx, from)
	if err != nil {
		nutritionAnswer(w, r, 0, nil, err)
		return
	}
	if hasNutrition || flags.Enabled(allFlags, model.FlagNutrition, from) || flags.Enabled(allFlags, model.FlagNutritionDiary, from) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusConflict, "merge is unavailable for the source account while it has Nutrition access or records")
		return
	}
	// The move, the rescore and the deletion run to the end even if the client hangs up
	// (not past the shutdown's hard stop: httpx.Detach).
	work, cancel := httpx.Detach(ctx, deleteTimeout)
	defer cancel()
	res, err := a.h.st.MergeUsers(work, from, to, dryRun)
	if err != nil {
		writeMergeError(w, r, err)
		return
	}
	ans.Tables, ans.Consent, ans.BetaAccess = res.Tables, res.Consent, res.BetaAccess
	// The commit moved to's data and erased from. What follows from has no data step left: Apple, the Supabase
	// auth user and the provider grants (a failure of one is retried in the background). It runs before the
	// rescore so that a failing rescore, which answers 500, does not leave them undone.
	if !dryRun {
		gone := a.h.afterErase(work, from)
		ans.Deleted = &gone
	}
	ans.Rescore, err = a.rescoreRange(work, to, res.FirstRecord)
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		if !dryRun {
			// Logged by Fail, never shown to the client: the operator needs to know the merge happened.
			err = fmt.Errorf("merge: %s is merged into %s and erased, the rescore range failed (POST /v1/recompute for %s catches up): %w",
				ans.From.ShortID, ans.To.ShortID, ans.To.ShortID, err)
		}
		httpx.Fail(w, r, err)
		return
	}
	var moved int64
	for _, t := range res.Tables {
		moved += t.Moved
	}
	auditDetail(r, "moved", moved)
	if dryRun {
		metrics.AdminRequests.WithLabelValues("ok").Inc()
		httpx.WriteJSON(w, 200, ans)
		return
	}
	if err := a.h.recordsFor(work, to, nil, res.ExerciseIDs); err != nil {
		a.h.log.ErrorContext(work, "merge: personal records", "err", err)
	}
	a.h.cache.forget(to)
	if ans.Rescore != nil {
		ev := model.IngestedEvent{UserID: to, Days: []string{ans.Rescore.From, ans.Rescore.To}, Reason: "merge",
			RequestID: requestID(r)}
		if err := a.h.bus.PublishIngested(work, ev, "merge:"+from.String()+":"+to.String()); err != nil {
			// The data is moved; a POST /v1/recompute or rescore_all.sh catches up.
			a.h.log.ErrorContext(work, "merge: publish rescore", "err", err)
		}
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "accounts merged", "from", ans.From.ShortID, "into", ans.To.ShortID, "moved", moved)
	httpx.WriteJSON(w, 200, ans)
}

func writeMergeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrFromNotFound):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "from not found")
	case errors.Is(err, store.ErrToNotFound):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusNotFound, "to not found")
	case errors.Is(err, store.ErrMergeSourceHasHydration):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusConflict, "merge is unavailable for the source account while it has hydration records")
	case errors.Is(err, store.ErrMergeErasurePending):
		// D442: a plain 409 like the hydration one, also with force=1 and in the dry run.
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusConflict, "merge is unavailable while an account has a health-data erasure pending: it runs by itself, or run it by hand first")
	case errors.Is(err, store.ErrMergeTargetErased):
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusConflict, "merge is unavailable while the target account has withdrawn its consent and was erased: it holds no consent for the data a merge moves in; it consents again first")
	default:
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
	}
}

// rescoreRange is to's local days from the first moved record to today, at
// most scoring.MaxRangeDays; nil when nothing was moved.
func (a admin) rescoreRange(ctx context.Context, to uuid.UUID, first *time.Time) (*dayRange, error) {
	if first == nil {
		return nil, nil
	}
	_, loc, err := a.h.st.GetUser(ctx, to)
	if err != nil {
		return nil, err
	}
	rng := rescoreWindow(time.Now(), *first, loc)
	return &rng, nil
}

// rescoreWindow is the pure part of rescoreRange: the local days of first and of
// now in loc (the user's day, never UTC's), From clamped to scoring.MaxRangeDays.
func rescoreWindow(now, first time.Time, loc *time.Location) dayRange {
	today := now.In(loc)
	start := first.In(loc)
	if oldest := today.AddDate(0, 0, -(scoring.MaxRangeDays - 1)); start.Before(oldest) {
		start = oldest
	}
	return dayRange{From: start.Format(dayLayout), To: today.Format(dayLayout)}
}
