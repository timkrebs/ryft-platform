package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

func (h *handler) dispatchPhoto(w http.ResponseWriter, r *http.Request, a store.RecognitionAdmission, policy store.RecognitionPolicy, jpeg []byte) {
	ctx := r.Context()
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-recognitionFinishBudget))
		defer cancel()
	}
	if h.photoAdmitted != nil {
		h.photoAdmitted()
	}
	market := ""
	if a.Market != nil {
		market = *a.Market
	}
	call, err := h.photoGateway.Prepare(ctx, jpeg, *a.Language, market) // session-state: ok (prepares an HTTPS request and dials the provider)
	if err != nil {
		h.refundPhoto(ctx, a)
		h.photoError(w, r, errPhotoConnect)
		return
	}
	defer func() { _ = call.Close() }()
	claim := store.ClaimInput{UserID: a.UserID, ID: a.ID, Policy: policy,
		SendWindow: recognitionBudget - aigateway.ModelTimeout, CeilingMicroUSD: h.photoConfig.MonthlyCeilingMicroUSD}
	err = h.st.ClaimRecognition(ctx, claim, h.photoConfig.Open)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrSendDeadline):
			h.finishPhoto(w, r, a, policy, failedPhoto(aigateway.FailureTimeout), nil)
		case photoDispatchRefused(err):
			h.photoError(w, r, err)
		default:
			h.refundPhoto(ctx, a)
			h.photoError(w, r, errPhotoConnect)
		}
		return
	}
	if h.photoClaimed != nil {
		h.photoClaimed()
	}
	var started time.Time
	var written bool
	err = h.st.FinalCheckRecognition(ctx, claim, h.photoConfig.Open, func(writeCtx context.Context) error {
		started = time.Now()
		err := call.Write(writeCtx)
		written = err == nil
		return err
	})
	if started.IsZero() && photoDispatchRefused(err) {
		h.photoError(w, r, err)
		return
	}
	if errors.Is(err, store.ErrSendDeadline) && started.IsZero() {
		h.finishPhoto(w, r, a, policy, failedPhoto(aigateway.FailureTimeout), nil)
		return
	}
	var result aigateway.Result
	var exchangeErr error
	if written {
		result, exchangeErr = call.Await(ctx)
	}
	draft, outcome := h.photoAnswer(ctx, a, result, errors.Join(err, exchangeErr))
	var usage *store.RecognitionUsage
	if !started.IsZero() {
		h.observePhotoCall(started, result, outcome)
		usage = &store.RecognitionUsage{At: started, InputTokens: int64(result.InputTokens),
			OutputTokens: int64(result.OutputTokens), CostMicroUSD: result.CostMicroUSD}
	}
	h.finishPhoto(w, r, a, policy, draft, usage)
}

func photoDispatchRefused(err error) bool {
	return errors.Is(err, store.ErrClaimLost) || errors.Is(err, store.ErrConsentChanged) ||
		errors.Is(err, store.ErrGateClosed) || errors.Is(err, store.ErrCeiling) ||
		errors.Is(err, aigateway.ErrCallsOff) || errors.Is(err, aigateway.ErrRouteClosed)
}

func (h *handler) refundPhoto(ctx context.Context, a store.RecognitionAdmission) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recognitionFinishBudget)
	defer cancel()
	if err := h.st.RollbackAdmission(ctx, a.UserID, a.ID); err != nil {
		h.log.Warn("meal photo admission rollback failed")
	}
}

func failedPhoto(reason mealphoto.FailureReason) model.NutritionRecognitionDraft {
	value := string(reason)
	return model.NutritionRecognitionDraft{State: "failed", FailureReason: &value}
}

func (h *handler) photoAnswer(ctx context.Context, a store.RecognitionAdmission, result aigateway.Result, err error) (model.NutritionRecognitionDraft, string) {
	if err != nil && !errors.Is(err, aigateway.ErrInvalidAnswer) {
		reason := aigateway.FailureProviderError
		if errors.Is(err, aigateway.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
			reason = aigateway.FailureTimeout
		}
		return failedPhoto(reason), string(reason)
	}
	received := time.Now().UTC()
	answer, reason := mealphoto.ParseAnswer(result.Answer)
	if errors.Is(err, aigateway.ErrInvalidAnswer) || result.StopReason == "max_tokens" || result.StopReason == "refusal" {
		reason = mealphoto.FailureInvalidAnswer
	}
	d := model.NutritionRecognitionDraft{State: "no_food", Clarifications: answer.Clarifications}
	outcome := d.State
	switch {
	case reason != "":
		d, outcome = failedPhoto(reason), string(reason)
	case answer.Result == "food":
		items, err := h.matchPhotoItems(ctx, a, answer.Items)
		if err != nil {
			return failedPhoto(aigateway.FailureProviderError), "provider_error"
		}
		d.State, d.Items, outcome = "ready", items, "ready"
	}
	generated := "ai"
	d.GeneratedBy, d.Model, d.GeneratedAt = &generated, &h.photoConfig.Model, &received
	return d, outcome
}

func (h *handler) matchPhotoItems(ctx context.Context, a store.RecognitionAdmission, answer []mealphoto.Item) ([]model.NutritionRecognitionItem, error) {
	out := make([]model.NutritionRecognitionItem, 0, len(answer))
	market := ""
	if a.Market != nil {
		market = *a.Market
	}
	for _, item := range answer {
		line := model.NutritionRecognitionItem{ID: uuid.New(), Label: item.Label, Kind: item.Kind, Quantity: item.Quantity,
			Unit: item.Unit, Assumptions: item.Assumptions, Alternatives: item.Alternatives,
			RecognitionConfidence: item.RecognitionConfidence, PortionConfidence: item.PortionConfidence,
			Candidates: []model.NutritionRecognitionCandidate{}}
		if nutrition.Normalize(item.Label) != "" {
			matches, err := h.st.SearchRecognitionFoods(ctx, a.UserID, model.FoodSearch{Query: item.Label, Language: *a.Language, Market: market, Limit: 5})
			if err != nil {
				return nil, err
			}
			for _, match := range matches {
				candidate := model.NutritionRecognitionCandidate{FoodID: match.Food.ID, Name: match.Food.Name, Brand: match.Food.Brand,
					MatchConfidence: photoMatchConfidence(nutrition.Normalize(item.Label), match.Normalized, match.Alternate), MatchBasis: match.Basis}
				if item.Quantity != nil && item.Unit != nil {
					q, unit := photoMeasure(*item.Quantity, *item.Unit)
					candidate.ProposedPortion = nutrition.RecognitionPortion(match.Food, q, unit, *a.Language)
				}
				line.Candidates = append(line.Candidates, candidate)
			}
		}
		out = append(out, line)
	}
	return out, nil
}

func (h *handler) finishPhoto(w http.ResponseWriter, r *http.Request, a store.RecognitionAdmission, policy store.RecognitionPolicy,
	draft model.NutritionRecognitionDraft, usage *store.RecognitionUsage) {
	// A disconnected client must not lose the charged attempt or its usage.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), recognitionFinishBudget)
	defer cancel()
	if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
		draft = failedPhoto(aigateway.FailureTimeout)
	}
	saved, err := h.st.StoreRecognitionDraft(ctx, store.RecognitionDraftInput{Admission: a, Policy: policy, Draft: draft, Usage: usage})
	if err != nil {
		if usage != nil {
			usageCtx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), recognitionFinishBudget)
			defer stop()
			if usageErr := h.st.RecordRecognitionAttemptUsage(usageCtx, a, *usage); usageErr != nil {
				h.log.Warn("meal photo usage write failed")
			}
		}
		h.photoError(w, r, err)
		return
	}
	metrics.MealPhotoDrafts.WithLabelValues(saved.State).Inc()
	httpx.WriteJSON(w, http.StatusCreated, saved)
}

func (h *handler) observePhotoCall(started time.Time, result aigateway.Result, outcome string) {
	latency := result.Latency
	if latency <= 0 {
		latency = time.Since(started)
	}
	provider := h.photoConfig.Provider
	metrics.MealPhotoCalls.WithLabelValues(provider, outcome).Inc()
	metrics.MealPhotoTokens.WithLabelValues(provider, "input").Add(float64(result.InputTokens))
	metrics.MealPhotoTokens.WithLabelValues(provider, "output").Add(float64(result.OutputTokens))
	metrics.MealPhotoCost.WithLabelValues(provider).Add(float64(result.CostMicroUSD))
	metrics.MealPhotoLatency.WithLabelValues(provider).Observe(latency.Seconds())
	var loggedOutcome any = outcome
	if result.HTTPStatus != 0 && result.HTTPStatus != http.StatusOK {
		loggedOutcome = result.HTTPStatus
	}
	h.log.Info("meal photo call", "provider", provider, "model", h.photoConfig.Model, "outcome", loggedOutcome,
		"latency_ms", latency.Milliseconds(), "input_tokens", result.InputTokens,
		"output_tokens", result.OutputTokens, "cost_micro_usd", result.CostMicroUSD)
}

func photoMatchConfidence(query, matched, alternate string) string {
	switch {
	case query == matched:
		return "high"
	case strings.HasPrefix(matched, query), alternate != "" && matched == alternate:
		return "medium"
	default:
		return "low"
	}
}

func photoMeasure(quantity float64, unit string) (float64, string) {
	switch unit {
	case "glass":
		return quantity * 200, "ml"
	case "cup":
		return quantity * 250, "ml"
	case "l":
		return quantity * 1000, "ml"
	default:
		return quantity, unit
	}
}
