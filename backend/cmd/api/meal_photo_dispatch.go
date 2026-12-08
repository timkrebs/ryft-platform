package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

func (h *handler) dispatchPhoto(w http.ResponseWriter, r *http.Request, a store.RecognitionAdmission, jpeg []byte) {
	ctx := r.Context()
	finalDeadline := time.Now().Add(recognitionBudget - recognitionFinishBudget)
	var sendBy time.Time
	if deadline, ok := ctx.Deadline(); ok {
		sendBy = deadline.Add(-aigateway.ModelTimeout - recognitionFinishBudget)
		finalDeadline = deadline.Add(-recognitionFinishBudget)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, finalDeadline)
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
	claim := store.ClaimInput{UserID: a.UserID, ID: a.ID, Policy: h.photoPolicy(), Plus: h.photoPlusPolicy(a.UserID),
		RequireBetaAccess: h.beta.Gate == config.ModeOn, SendWindow: recognitionBudget - aigateway.ModelTimeout, SendBy: sendBy,
		CeilingMicroUSD: h.photoConfig.MonthlyCeilingMicroUSD}
	err = h.st.ClaimRecognition(ctx, claim, h.photoConfig.Open)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrSendDeadline):
			h.finishPhoto(w, r, a, failedPhoto(aigateway.FailureTimeout), nil)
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
	claim.Policy = h.photoPolicy()
	// Honor the request context until the one write starts. The final
	// transaction must still be able to commit if the client drops out then.
	detached := context.WithoutCancel(r.Context())
	finalCtx, stopFinal := context.WithDeadline(detached, finalDeadline)
	defer stopFinal()
	stopAtDisconnect := context.AfterFunc(ctx, stopFinal)
	defer stopAtDisconnect()
	var started time.Time
	var written bool
	err = h.st.FinalCheckRecognition(finalCtx, claim, h.photoConfig.Open, func(writeCtx context.Context) error {
		stopAtDisconnect()
		if err := ctx.Err(); err != nil {
			return err
		}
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
		h.finishPhoto(w, r, a, failedPhoto(aigateway.FailureTimeout), nil)
		return
	}

	// Once the write starts, the caller's connection no longer owns the
	// provider read or accounting. Await enforces the deadline set by Write.
	var result aigateway.Result
	if written {
		var exchangeErr error
		result, exchangeErr = call.Await(detached)
		if err == nil {
			err = exchangeErr
		}
	}
	if !started.IsZero() {
		if usageErr := h.recordPhotoUsage(detached, a, started, &result); usageErr != nil {
			h.observePhotoCall(started, result, "usage_error")
			h.log.Warn("meal photo usage write failed")
			photoUnavailable(w, "usage", "5", "meal photo recognition unavailable")
			return
		}
	}
	answerCtx, cancel := context.WithTimeout(detached, recognitionFinishBudget)
	draft, ordinary, outcome := h.photoAnswer(answerCtx, a, result, err)
	cancel()
	if !started.IsZero() {
		h.observePhotoCall(started, result, outcome)
	}
	h.finishPhoto(w, r, a, draft, ordinary)
}

func (h *handler) recordPhotoUsage(ctx context.Context, a store.RecognitionAdmission, started time.Time, result *aigateway.Result) error {
	if !result.HasUsage {
		// A failed write can be ambiguous. Charge the bound reserved by
		// this admission when the provider did not return usage.
		reserve := a.ReservedUsage
		result.InputTokens, result.OutputTokens, result.CostMicroUSD = int(reserve.InputTokens), int(reserve.OutputTokens), reserve.CostMicroUSD
	} else if result.InputTokens > aigateway.MaxInputTokens || result.OutputTokens > aigateway.MaxTokens {
		// Usage beyond the verified bound is the only way settlement
		// can exceed the reservation. It means the bound is wrong. No
		// context: its fields would add the account ID (D384's log rule).
		h.log.Error("meal_photo_usage_above_bound", "model", h.photoConfig.Model,
			"input_tokens", result.InputTokens, "output_tokens", result.OutputTokens)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return h.st.RecordRecognitionAttemptUsage(ctx, a, store.RecognitionUsage{At: started, InputTokens: int64(result.InputTokens),
		OutputTokens: int64(result.OutputTokens), CostMicroUSD: result.CostMicroUSD})
}

func photoDispatchRefused(err error) bool {
	return errors.Is(err, store.ErrClaimLost) || errors.Is(err, store.ErrConsentChanged) ||
		errors.Is(err, store.ErrGateClosed) || errors.Is(err, store.ErrCeiling) ||
		errors.Is(err, store.ErrRecognitionBeta) || errors.Is(err, store.ErrRecognitionAge) || errors.Is(err, store.ErrRecognitionPlus) ||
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

func (h *handler) photoAnswer(ctx context.Context, a store.RecognitionAdmission, result aigateway.Result, err error) (
	model.NutritionRecognitionDraft, []model.NutritionRecognitionItem, string,
) {
	if err != nil && !errors.Is(err, aigateway.ErrInvalidAnswer) {
		reason := aigateway.FailureProviderError
		if errors.Is(err, aigateway.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
			reason = aigateway.FailureTimeout
		}
		return failedPhoto(reason), nil, string(reason)
	}
	received := time.Now().UTC()
	answer, reason := mealphoto.ParseAnswer(result.Answer)
	if errors.Is(err, aigateway.ErrInvalidAnswer) || result.StopReason == "max_tokens" || result.StopReason == "refusal" {
		reason = mealphoto.FailureInvalidAnswer
	}
	d := model.NutritionRecognitionDraft{State: "no_food", Clarifications: answer.Clarifications}
	outcome := d.State
	var ordinary []model.NutritionRecognitionItem
	switch {
	case reason != "":
		d, outcome = failedPhoto(reason), string(reason)
	case answer.Result == "food":
		items, catalog, err := h.matchPhotoItems(ctx, a, answer.Items)
		if err != nil {
			return failedPhoto(aigateway.FailureProviderError), nil, "provider_error"
		}
		d.State, d.Items, outcome = "ready", items, "ready"
		ordinary = catalog
	}
	generated := "ai"
	d.GeneratedBy, d.Model, d.GeneratedAt = &generated, &h.photoConfig.Model, &received
	return d, ordinary, outcome
}

func (h *handler) matchPhotoItems(ctx context.Context, a store.RecognitionAdmission, answer []mealphoto.Item) (
	[]model.NutritionRecognitionItem, []model.NutritionRecognitionItem, error,
) {
	out := make([]model.NutritionRecognitionItem, 0, len(answer))
	market := ""
	if a.Market != nil {
		market = *a.Market
	}
	labels := make([]string, len(answer))
	for i, item := range answer {
		labels[i] = nutrition.Normalize(item.Label)
	}
	// Optional reads share a short budget. Catalog search uses the remaining parent deadline (D410).
	memoryCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	all, err := h.st.Flags(memoryCtx)
	var remembered map[string]store.RecognitionMemoryMatch
	if err == nil && flags.Enabled(all, model.FlagNutritionRecognitionMemory, a.UserID) {
		remembered, err = h.st.RecognitionMemoryMatches(memoryCtx, a.UserID, h.photoPolicy(), *a.Language, labels)
	}
	cancel()
	if err != nil {
		h.log.Warn("meal photo memory read failed")
		remembered = nil
	}
	var ordinary []model.NutritionRecognitionItem
	if len(remembered) > 0 {
		ordinary = make([]model.NutritionRecognitionItem, 0, len(answer))
	}
	for i, item := range answer {
		line := model.NutritionRecognitionItem{ID: uuid.New(), Label: item.Label, Kind: item.Kind, Quantity: item.Quantity,
			Unit: item.Unit, Assumptions: item.Assumptions, Alternatives: item.Alternatives,
			RecognitionConfidence: item.RecognitionConfidence, PortionConfidence: item.PortionConfidence,
			Candidates: []model.NutritionRecognitionCandidate{}}
		label := labels[i]
		var matches []store.RecognitionFoodMatch
		if label != "" {
			matches, err = h.st.SearchRecognitionFoods(ctx, a.UserID, model.FoodSearch{Query: item.Label, Language: *a.Language, Market: market, Limit: 5})
			if err != nil {
				return nil, nil, err
			}
			line.Candidates = photoCandidates(item, label, *a.Language, matches, store.RecognitionMemoryMatch{})
		}
		if ordinary != nil {
			ordinary = append(ordinary, line)
		}
		if memory := remembered[label]; memory.Food != nil {
			line.Candidates = photoCandidates(item, label, *a.Language, matches, memory)
		}
		out = append(out, line)
	}
	return out, ordinary, nil
}

// photoCandidates promotes the remembered selection before the search results (D403).
func photoCandidates(item mealphoto.Item, label, language string, matches []store.RecognitionFoodMatch,
	memory store.RecognitionMemoryMatch) []model.NutritionRecognitionCandidate {
	candidates := make([]model.NutritionRecognitionCandidate, 0, 5)
	if memory.Food != nil {
		f := *memory.Food
		candidate := model.NutritionRecognitionCandidate{FoodID: f.ID, Name: f.Name, Brand: f.Brand, MatchConfidence: "high",
			MatchBasis:      []string{model.RecognitionMatchPersonal},
			ProposedPortion: nutrition.RecognitionSavedPortion(f, memory.Quantity, memory.Unit, language, memory.PortionID)}
		if candidate.ProposedPortion == nil {
			candidate.ProposedPortion = photoModelPortion(f, item, language)
		}
		candidates = append(candidates, candidate)
	}
	for _, match := range matches {
		f := match.Food
		if memory.Food != nil && f.ID == memory.Food.ID {
			candidates[0].Name = f.Name
			candidates[0].MatchBasis = append(candidates[0].MatchBasis, match.Basis...)
			continue
		}
		if len(candidates) < 5 {
			candidates = append(candidates, model.NutritionRecognitionCandidate{FoodID: f.ID, Name: f.Name, Brand: f.Brand,
				MatchConfidence: photoMatchConfidence(label, match.Normalized, match.Alternate), MatchBasis: match.Basis,
				ProposedPortion: photoModelPortion(f, item, language)})
		}
	}
	return candidates
}

func photoModelPortion(food model.FoodDetail, item mealphoto.Item, language string) *model.FoodPortionSelection {
	if item.Quantity == nil || item.Unit == nil {
		return nil
	}
	q, unit := photoMeasure(*item.Quantity, *item.Unit)
	return nutrition.RecognitionPortion(food, q, unit, language)
}

func (h *handler) finishPhoto(w http.ResponseWriter, r *http.Request, a store.RecognitionAdmission,
	draft model.NutritionRecognitionDraft, ordinary []model.NutritionRecognitionItem,
) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), recognitionFinishBudget)
	defer cancel()
	saved, err := h.st.StoreRecognitionDraft(ctx, store.RecognitionDraftInput{
		Admission: a, Policy: h.photoPolicy(), Draft: draft, OrdinaryItems: ordinary,
	})
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			h.photoError(w, r, errPhotoInFlight)
			return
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
