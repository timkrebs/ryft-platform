package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/language"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

const (
	recognitionImagePath    = "/v1/nutrition/recognition/image"
	recognitionDraftPath    = "/v1/nutrition/recognition/{id}"
	recognitionPathPrefix   = "/v1/nutrition/recognition/"
	recognitionBodyLimit    = 5 << 20
	recognitionBudget       = store.RecognitionBudget
	recognitionDecodeWait   = 2 * time.Second
	recognitionUploadWait   = 2 * time.Second
	recognitionFinishBudget = 2 * time.Second
	defaultPhotoUploadSlots = 4
)

var (
	photoDecodeSlots   = make(chan struct{}, 2)
	photoUploadSlots   = make(chan struct{}, defaultPhotoUploadSlots)
	errPhotoFlag       = errors.New("meal photo recognition disabled")
	errPhotoDiary      = errors.New("meal photo diary disabled")
	errPhotoBusy       = errors.New("meal photo decode slots occupied")
	errPhotoUploadBusy = errors.New("meal photo upload slots occupied")
	errPhotoInFlight   = errors.New("meal photo request in flight")
	errPhotoConnect    = errors.New("meal photo provider unavailable before claim")
)

type mealPhotoSettings struct {
	gateway                                   aigateway.Config
	dailyLimit, unsupportedLimit, uploadSlots int
}

func loadMealPhoto(getenv func(string) string) (mealPhotoSettings, error) {
	cfg, err := aigateway.Load(getenv)
	if err != nil && !errors.Is(err, aigateway.ErrRouteClosed) {
		return mealPhotoSettings{}, err
	}
	limit := func(key string) (int, error) {
		value := getenv(key)
		if value == "" {
			return 20, nil
		}
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || n < 0 {
			return 0, errors.New("invalid " + key)
		}
		return int(n), nil
	}
	photos, err := limit("MEAL_PHOTO_DAILY_LIMIT")
	if err != nil {
		return mealPhotoSettings{}, err
	}
	unsupported, err := limit("MEAL_PHOTO_UNSUPPORTED_DAILY_LIMIT")
	if err != nil {
		return mealPhotoSettings{}, err
	}
	slots := defaultPhotoUploadSlots
	if value := getenv("MEAL_PHOTO_UPLOAD_SLOTS"); value != "" {
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || n <= 0 {
			return mealPhotoSettings{}, errors.New("invalid MEAL_PHOTO_UPLOAD_SLOTS")
		}
		slots = int(n)
	}
	return mealPhotoSettings{gateway: cfg, dailyLimit: photos, unsupportedLimit: unsupported, uploadSlots: slots}, nil
}

func recognitionImageRoute(o auth.Options, mode config.Mode, attest func(http.Handler) http.Handler, fn http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+recognitionImagePath, fn)
	return auth.Middleware(o, attest(betaGate(mode, httpx.Timeout(recognitionBudget, httpx.WithRoutes(mux)))))
}

func isRecognitionDelete(r *http.Request) bool {
	id, ok := strings.CutPrefix(r.URL.Path, recognitionPathPrefix)
	return r.Method == http.MethodDelete && ok && id != "" && !strings.Contains(id, "/")
}

func (h *handler) photoPolicy() store.RecognitionPolicy {
	return store.RecognitionPolicy{HealthVersion: h.beta.PrivacyPolicyVersion, ProviderRoute: h.photoConfig.Provider,
		NamesMealPhotoAI: h.mealPhotoPolicyNames()}
}

func (h *handler) photoPlusPolicy() store.RecognitionPlusPolicy {
	return store.RecognitionPlusPolicy{Features: h.plusPublic().Features,
		IsEntitled: func(facts store.PlusAccountFacts, now time.Time) bool {
			return h.plusEvaluation(now)(facts)
		},
	}
}

func (h *handler) photoGates(r *http.Request, u model.User) (model.AIConsentPurposeState, error) {
	ctx := r.Context()
	all, err := h.st.Flags(ctx)
	if err != nil {
		return model.AIConsentPurposeState{}, err
	}
	switch {
	case !flags.Enabled(all, model.FlagNutritionRecognition, u.ID):
		return model.AIConsentPurposeState{}, errPhotoFlag
	case !flags.FoodDiaryOn(all, u.ID):
		return model.AIConsentPurposeState{}, errPhotoDiary
	case !store.RecognitionAdult(u, time.Now()):
		return model.AIConsentPurposeState{}, store.ErrRecognitionAge
	}
	if err := h.st.CheckRecognitionPlus(ctx, u.ID, h.photoPlusPolicy(), h.plusNow()); err != nil {
		return model.AIConsentPurposeState{}, err
	}
	if h.beta.PrivacyPolicyVersion == "" || !gate.Consented(h.beta, u) {
		return model.AIConsentPurposeState{}, store.ErrConsentRequired
	}
	choices, err := h.st.AIConsents(ctx, u.ID)
	if err != nil {
		return model.AIConsentPurposeState{}, err
	}
	ai := choices[model.AIPurposeMealPhoto]
	if !h.photoPolicy().AIGranted(ai, flags.AllowListed(all, model.FlagNutritionRecognition, u.ID)) {
		return model.AIConsentPurposeState{}, store.ErrAIConsentRequired
	}
	return ai, nil
}

func (h *handler) recognitionImage(w http.ResponseWriter, r *http.Request) {
	// Bound uploads and refusal drains by the same deadline as the route work.
	if deadline, ok := r.Context().Deadline(); ok {
		_ = http.NewResponseController(w).SetReadDeadline(deadline)
		defer func() { _ = http.NewResponseController(w).SetReadDeadline(time.Time{}) }()
	}
	u := userOf(r)
	ai, err := h.photoGates(r, u)
	if err != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, recognitionBodyLimit))
		h.photoError(w, r, err)
		return
	}
	in, jpeg, reserve, ok := h.intakePhoto(w, r, u.ID, ai.Revision)
	if !ok {
		return
	}
	if err := h.photoConfig.Open(); err != nil {
		h.photoError(w, r, err)
		return
	}
	ctx := r.Context()
	admission, err := h.st.AdmitRecognition(ctx, store.AdmitInput{UserID: u.ID, Request: in, Policy: h.photoPolicy(),
		PhotoLimit: h.photoLimit, CeilingMicroUSD: h.photoConfig.MonthlyCeilingMicroUSD, Reservation: store.RecognitionUsage{
			InputTokens: aigateway.MaxInputTokens, OutputTokens: aigateway.MaxTokens, CostMicroUSD: reserve,
		}})
	if errors.Is(err, store.ErrRecognitionReplay) && h.recognitionReplay(w, r, u.ID, in.ClientRequestID) {
		return
	}
	if err != nil {
		h.photoError(w, r, err)
		return
	}
	h.dispatchPhoto(w, r, admission, jpeg)
}

// intakePhoto bounds the lifetime of the encoded image, including while replay
// and quota checks run. Every early return releases the upload slot.
func (h *handler) intakePhoto(w http.ResponseWriter, r *http.Request, user uuid.UUID, revision string) (model.NutritionRecognitionImagePost, []byte, int64, bool) {
	ctx := r.Context()
	slots := h.photoUploadSlots
	if slots == nil {
		slots = photoUploadSlots
	}
	wait, cancel := context.WithTimeout(ctx, recognitionUploadWait)
	defer cancel()
	select {
	case slots <- struct{}{}:
		defer func() {
			if slots != nil {
				<-slots
			}
		}()
		cancel()
	case <-wait.Done():
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, recognitionBodyLimit))
		h.photoError(w, r, errPhotoUploadBusy)
		return model.NutritionRecognitionImagePost{}, nil, 0, false
	}
	if err := ctx.Err(); err != nil {
		h.photoError(w, r, err)
		return model.NutritionRecognitionImagePost{}, nil, 0, false
	}
	in, err := readRecognitionImage(w, r)
	if err != nil {
		if errors.Is(err, nutrition.ErrInvalid) {
			h.photoError(w, r, err)
		} else {
			writePhotoDecodeError(w, r, err)
		}
		return in, nil, 0, false
	}
	if h.recognitionReplay(w, r, user, in.ClientRequestID) {
		return in, nil, 0, false
	}
	if in.AIConsentRevision != revision {
		h.photoError(w, r, store.ErrConsentChanged)
		return in, nil, 0, false
	}
	reserve, err := h.photoConfig.ReservationCostMicroUSD()
	if err != nil {
		h.photoError(w, r, err)
		return in, nil, 0, false
	}
	quota := store.RecognitionQuotaInput{UserID: user, PhotoLimit: h.photoLimit,
		UnsupportedLimit: h.unsupportedPhotoLimit, CeilingMicroUSD: h.photoConfig.MonthlyCeilingMicroUSD, ReserveMicroUSD: reserve}
	if err := h.st.CheckRecognitionQuota(ctx, quota); err != nil {
		h.photoError(w, r, err)
		return in, nil, 0, false
	}
	jpeg, err := decodePhoto(ctx, in.Image)
	in.Image = ""
	<-slots
	slots = nil
	if errors.Is(err, mealphoto.ErrUnsupported) {
		if countErr := h.st.RecordUnsupportedRecognition(ctx, quota); countErr != nil {
			err = countErr
		}
	}
	if err != nil {
		h.photoError(w, r, err)
		return in, nil, 0, false
	}
	return in, jpeg, reserve, true
}

func (h *handler) recognitionReplay(w http.ResponseWriter, r *http.Request, user, request uuid.UUID) bool {
	draft, inflight, found, err := h.st.RecognitionReplay(r.Context(), store.RecognitionReplayInput{
		UserID: user, ClientRequestID: request, Now: time.Now(),
	})
	switch {
	case err != nil:
		h.photoError(w, r, err)
	case inflight:
		h.photoError(w, r, errPhotoInFlight)
	case found:
		httpx.WriteJSON(w, http.StatusOK, draft)
	default:
		return false
	}
	return true
}

func decodePhoto(ctx context.Context, image string) ([]byte, error) {
	wait, cancel := context.WithTimeout(ctx, recognitionDecodeWait)
	defer cancel()
	select {
	case photoDecodeSlots <- struct{}{}:
		defer func() { <-photoDecodeSlots }()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return mealphoto.Intake(image)
	case <-wait.Done():
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, errPhotoBusy
	}
}

// readPhotoJSON reads the bounded body before parsing, so an oversized body
// receives 413 regardless of the location of invalid JSON.
func readPhotoJSON(w http.ResponseWriter, r *http.Request, limit int64, body any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err = dec.Decode(body)
	var badType *json.UnmarshalTypeError
	if err != nil && !errors.As(err, &badType) {
		return err
	}
	if trailing := dec.Decode(new(struct{})); !errors.Is(trailing, io.EOF) {
		return errors.New("expected a single JSON value")
	}
	return err
}

// JSON errors can contain client-supplied field names. Keep them out of the
// error body alongside the photo and model text.
func writePhotoDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		metrics.MealPhotoRefusals.WithLabelValues("body_size").Inc()
		httpx.WriteDecodeError(w, err)
	case errors.Is(err, httpx.ErrNUL):
		httpx.WriteDecodeError(w, err)
	case r.Context().Err() != nil:
		photoError(w, r, r.Context().Err())
	default:
		metrics.MealPhotoRefusals.WithLabelValues("json").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "bad json")
	}
}

// photoImage decodes text directly. Other JSON types reach the image check as
// empty text so they use the same quota and error as an unsupported JPEG.
type photoImage string

func (i *photoImage) UnmarshalJSON(raw []byte) error {
	if len(raw) != 0 && raw[0] == '"' {
		return json.Unmarshal(raw, (*string)(i))
	}
	*i = ""
	return nil
}

func readRecognitionImage(w http.ResponseWriter, r *http.Request) (model.NutritionRecognitionImagePost, error) {
	var raw struct {
		ClientID    string     `json:"client_request_id"`
		InputMethod string     `json:"input_method"`
		ConsumedAt  string     `json:"consumed_at"`
		Timezone    string     `json:"timezone"`
		MealType    string     `json:"meal_type"`
		Language    string     `json:"language"`
		Market      *string    `json:"market"`
		Revision    string     `json:"ai_consent_revision"`
		Image       photoImage `json:"image"`
	}
	var out model.NutritionRecognitionImagePost
	if err := readPhotoJSON(w, r, recognitionBodyLimit, &raw); err != nil {
		var badType *json.UnmarshalTypeError
		if errors.As(err, &badType) && badType.Field != "" {
			err = nutrition.ErrInvalid
		}
		return out, err
	}
	id, err := uuid.Parse(raw.ClientID)
	at, timeErr := time.Parse(time.RFC3339Nano, raw.ConsumedAt)
	if err != nil || id == uuid.Nil || timeErr != nil || raw.InputMethod != "photo_capture" && raw.InputMethod != "photo_import" {
		return out, nutrition.ErrInvalid
	}
	if _, err := nutrition.ValidateMeal(model.NutritionMealInput{ConsumedAt: at, Timezone: raw.Timezone, MealType: raw.MealType, InputMethod: raw.InputMethod}); err != nil {
		return out, err
	}
	tag, err := language.Parse(raw.Language)
	base, _ := tag.Base()
	if err != nil || (base.String() != "de" && base.String() != "en") || len(tag.Extensions()) != 0 ||
		!nutrition.Language(strings.ToLower(tag.String())) || strings.Contains(raw.Language, "_") ||
		strings.HasPrefix(strings.ToLower(raw.Language), "x-") {
		return out, nutrition.ErrInvalid
	}
	if raw.Market != nil && !nutrition.CatalogMarket(*raw.Market) {
		return out, nutrition.ErrInvalid
	}
	revision, _ := json.Marshal(raw.Revision)
	if _, ok := (model.AIConsentPost{Revision: revision}).GrantRevision(); !ok {
		return out, nutrition.ErrInvalid
	}
	return model.NutritionRecognitionImagePost{ClientRequestID: id, InputMethod: raw.InputMethod, ConsumedAt: at,
		Timezone: raw.Timezone, MealType: raw.MealType, Language: tag.String(), Market: raw.Market,
		AIConsentRevision: raw.Revision, Image: string(raw.Image)}, nil
}

func (h *handler) photoError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrRecognitionBeta) {
		metrics.MealPhotoRefusals.WithLabelValues("dispatch_beta").Inc()
		_ = gate.Invite(w, r, config.ModeOn, model.User{}, "api")
		return
	}
	if errors.Is(err, store.ErrConsentRequired) {
		metrics.MealPhotoRefusals.WithLabelValues("health_consent").Inc()
		_ = gate.Apply(w, r, config.ModeOn, true, model.CodeConsentRequired,
			"consent to the privacy policy "+h.beta.PrivacyPolicyVersion+" is required before uploading health data", "api")
		return
	}
	photoError(w, r, err)
}

func photoError(w http.ResponseWriter, r *http.Request, err error) {
	var quota *store.RecognitionLimitError
	switch {
	case errors.Is(err, errPhotoFlag):
		photoNotFound(w, r, "flag")
	case errors.Is(err, errPhotoDiary), errors.Is(err, store.ErrPurposeOff):
		// ErrPurposeOff: the diary flag closed before the confirm committed (D478), answered as the route gate does.
		photoNotFound(w, r, "diary")
	case errors.Is(err, store.ErrRecognitionAge):
		photoNotFound(w, r, "age")
	case errors.Is(err, store.ErrGateClosed):
		photoNotFound(w, r, "dispatch_flag")
	case errors.Is(err, store.ErrNotFound):
		httpx.NotFound(w, r)
	case errors.Is(err, store.ErrRecognitionPlus):
		metrics.MealPhotoRefusals.WithLabelValues("plus").Inc()
		httpx.WriteCodedError(w, r, http.StatusForbidden, model.CodePlusRequired, "RYFT Plus is required")
	case errors.Is(err, store.ErrAIConsentRequired):
		metrics.MealPhotoRefusals.WithLabelValues("ai_consent").Inc()
		httpx.WriteCodedError(w, r, http.StatusForbidden, model.CodeAIConsentRequired, model.MessageAIConsentRequired)
	case errors.Is(err, store.ErrConsentChanged), errors.Is(err, store.ErrClaimLost):
		metrics.MealPhotoRefusals.WithLabelValues("revision").Inc()
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeConsentChanged, "the account's consent changed: read GET /v1/me")
	case errors.As(err, &quota):
		metrics.MealPhotoRefusals.WithLabelValues("quota").Inc()
		w.Header().Set("Retry-After", strconv.Itoa(quota.RetryAfter))
		httpx.WriteCodedError(w, r, http.StatusTooManyRequests, model.CodeRecognitionQuota, model.MessageRecognitionQuota)
	case errors.Is(err, mealphoto.ErrUnsupported):
		metrics.MealPhotoRefusals.WithLabelValues("image").Inc()
		httpx.WriteCodedError(w, r, http.StatusUnprocessableEntity, model.CodeImageUnsupported, model.MessageImageUnsupported)
	case errors.Is(err, store.ErrRecognitionNotOpen), errors.Is(err, store.ErrNutritionConflict):
		metrics.MealPhotoRefusals.WithLabelValues("draft").Inc()
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeRecognitionNotOpen, model.MessageRecognitionNotOpen)
	case errors.Is(err, nutrition.ErrInvalid), errors.Is(err, nutrition.ErrConversion):
		metrics.MealPhotoRefusals.WithLabelValues("fields").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid nutrition data")
	case errors.Is(err, aigateway.ErrCallsOff), errors.Is(err, aigateway.ErrRouteClosed):
		photoUnavailable(w, "provider", "60", "meal photo recognition unavailable")
	case errors.Is(err, errPhotoConnect):
		photoUnavailable(w, "connection", "10", "meal photo recognition unavailable")
	case errors.Is(err, errPhotoBusy):
		photoUnavailable(w, "decode", "2", "meal photo recognition unavailable")
	case errors.Is(err, errPhotoUploadBusy):
		photoUnavailable(w, "upload", "2", "meal photo recognition unavailable")
	case errors.Is(err, errPhotoInFlight), errors.Is(err, store.ErrRecognitionReplay):
		photoUnavailable(w, "in_flight", "5", "meal photo recognition in progress")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		photoUnavailable(w, "deadline", "5", "request timed out")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func photoNotFound(w http.ResponseWriter, r *http.Request, gate string) {
	metrics.MealPhotoRefusals.WithLabelValues(gate).Inc()
	httpx.NotFound(w, r)
}

func photoUnavailable(w http.ResponseWriter, gate, retry, msg string) {
	metrics.MealPhotoRefusals.WithLabelValues(gate).Inc()
	w.Header().Set("Retry-After", retry)
	httpx.WriteError(w, http.StatusServiceUnavailable, msg)
}
