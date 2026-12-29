package main

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

const nutritionPrefix = "/v1/nutrition"

type nutritionPilotGrantKey struct{}

func admittedPilotGrant(r *http.Request) *model.Consent {
	grant, _ := r.Context().Value(nutritionPilotGrantKey{}).(*model.Consent)
	return grant
}

// redactPrivatePath wraps the api's whole mux: it sets what the access line says for the path of the routes whose
// path holds a private value, before anything can answer the request (the mux's 301 to a cleaned path, a 401, a 429,
// a gate, the mux's 405 and 404 all log the redacted path). Nutrition logs its prefix; the routes with a date or the
// workout id log their pattern.
func redactPrivatePath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logPath := privateLogPath(r.URL.Path); logPath != "" {
			if logPath == hydrationPrefix && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				w.Header().Set("Cache-Control", "no-store")
			}
			if info := httpx.Info(r.Context()); info != nil {
				info.LogPath = logPath
			}
		}
		next.ServeHTTP(w, r)
	})
}

const (
	workoutsPrefix   = "/v1/workouts/"
	workoutRPESuffix = "/rpe"
)

// datePaths are the routes whose path holds the user's day: whatever follows the prefix is logged as the placeholder
// (RFT-75). The list routes without a date (GET /v1/days, GET /v1/coaching/daily-briefing) keep their path.
var datePaths = []struct{ prefix, placeholder string }{
	{"/v1/recovery/checkins/", "{date}"}, // the wake date
	{"/v1/journal/", "{day}"},
	{"/v1/days/", "{day}"},
	{"/v1/coaching/feedback/", "{date}"},
}

// privateLogPath is what the access line logs instead of p, "" when the path holds nothing private. A path the mux
// would clean first (`//`, `.`, `..`: it answers 301 before any route runs) is matched in its cleaned form too.
func privateLogPath(p string) string {
	if logPath := cleanLogPath(p); logPath != "" {
		return logPath
	}
	if c := path.Clean(p); c != p {
		return cleanLogPath(c)
	}
	return ""
}

func cleanLogPath(p string) string {
	if strings.HasPrefix(p, "/v1/admin/users/") && strings.Contains(p, "/plus/purchases/") {
		return "/v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind"
	}
	if p == nutritionPrefix || strings.HasPrefix(p, nutritionPrefix+"/") {
		return nutritionPrefix
	}
	if p == hydrationPrefix || strings.HasPrefix(p, hydrationPrefix+"/") {
		return hydrationPrefix
	}
	if p == hydrationExportPath {
		return hydrationPrefix
	}
	for _, d := range datePaths {
		if strings.HasPrefix(p, d.prefix) {
			return d.prefix + d.placeholder
		}
	}
	// /v1/workouts/{id}/rpe, with or without a trailing slash, only: GET /v1/workouts/{id} keeps its path.
	if rest, ok := strings.CutPrefix(p, workoutsPrefix); ok {
		if id, ok := strings.CutSuffix(strings.TrimSuffix(rest, "/"), workoutRPESuffix); ok && id != "" && !strings.Contains(id, "/") {
			return workoutsPrefix + "{id}" + workoutRPESuffix
		}
	}
	return ""
}

func (h *handler) nutritionRoutes(mux routeMux) {
	register := func(method, path string, fn http.HandlerFunc) {
		mux.HandleFunc(method+" "+nutritionPrefix+path, h.nutritionAccess(false, fn))
	}
	advanced := func(method, path string, fn http.HandlerFunc) {
		mux.HandleFunc(method+" "+nutritionPrefix+path, h.nutritionGate(fn))
	}
	erasure := func(path string, fn http.HandlerFunc) {
		mux.HandleFunc("DELETE "+nutritionPrefix+path, fn)
	}
	diaryWrite := func(fn http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			user := userOf(r)
			if !model.NamesFoodDiary(h.beta.PrivacyPolicyVersion) || user.Consent == nil || !model.NamesFoodDiary(user.Consent.PolicyVersion) {
				h.healthConsentRequired(w, r)
				return
			}
			if gate.Consent(w, r, h.writeConsentBeta(), user, "api") {
				fn(w, r)
			}
		}
	}
	register("POST", "/foods/search", nutritionBody(http.StatusOK, h.searchNutritionFoods))
	register("POST", "/foods/barcode", nutritionBody(http.StatusOK, h.nutritionBarcode))
	// D477: private barcode links. Neither pattern overlaps /foods/{id}, /foods/{id}/portions or /foods/{id}/favorite
	// (another last segment or another segment count), so the mux needs no precedence between them.
	register("POST", "/foods/barcode/links", diaryWrite(h.linkFoodBarcode))
	erasure("/foods/barcode/links/{id}", h.unlinkFoodBarcode)
	register("GET", "/foods/{id}", h.nutritionFoodDetail)
	register("GET", "/foods/{id}/portions", nutritionByID(h.st.FoodPortions))
	register("PUT", "/foods/{id}/favorite", diaryWrite(h.nutritionFoodFavorite))
	erasure("/foods/{id}/favorite", h.nutritionFoodFavorite)
	register("POST", "/foods/custom", diaryWrite(diaryBody(h, h.st.CreateCustomFood)))
	advanced("POST", "/foods/submissions", diaryWrite(diaryBody(h, h.st.SubmitFood)))
	register("POST", "/meals", diaryWrite(h.createNutritionMeal))
	register("GET", "/meals", h.listNutritionMeals)
	register("GET", "/meals/{id}", nutritionByID(h.st.NutritionMeal))
	register("PATCH", "/meals/{id}", diaryWrite(h.patchNutritionMeal))
	erasure("/meals/{id}", h.deleteNutritionMeal)
	register("GET", "/daily", h.dailyNutrition)
	register("GET", "/summary", h.dailyNutrition)
	advanced("PUT", "/glucose", h.putNutritionGlucose)
	erasure("/glucose", h.deleteNutritionGlucose)
	register("GET", "/goals", h.nutritionGoals)
	register("PUT", "/goals", diaryWrite(diaryBody(h, h.st.PutNutritionGoals)))
	advanced("GET", "/n2r/profile", h.getN2RProfile)
	advanced("PUT", "/n2r/profile", h.putN2RProfile)
	erasure("/n2r/profile", h.deleteN2RProfile)
	advanced("GET", "/guidance/current", h.currentN2RGuidance)
}

func (h *handler) nutritionGate(fn http.HandlerFunc) http.HandlerFunc {
	return h.nutritionAccess(true, fn)
}

func nutritionPilotEnabled(all []model.FeatureFlag, user uuid.UUID) bool {
	return flags.Enabled(all, model.FlagNutrition, user)
}

func (h *handler) nutritionAccess(advancedOnly bool, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if info := httpx.Info(r.Context()); info != nil && r.Pattern != "" {
			info.LogPath = r.Pattern
		}
		user := userOf(r)
		all, err := h.st.Flags(r.Context())
		if err != nil {
			nutritionAnswer(w, r, 0, nil, err)
			return
		}
		pilot := nutritionPilotEnabled(all, user.ID)
		if !pilot && (advancedOnly || !flags.Enabled(all, model.FlagNutritionDiary, user.ID)) {
			httpx.NotFound(w, r)
			return
		}
		grant := h.st.PilotPolicy.Grant(user.Consent, h.beta.PrivacyPolicyVersion)
		if advancedOnly && grant == nil {
			h.healthConsentRequired(w, r)
			return
		}
		if pilot && grant != nil {
			r = r.WithContext(context.WithValue(r.Context(), nutritionPilotGrantKey{}, grant))
		}
		fn(w, r)
	}
}

func nutritionAnswer(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	switch {
	case err == nil:
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		httpx.WriteJSON(w, status, body)
	case errors.Is(err, nutrition.ErrInvalid):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid nutrition input")
	case errors.Is(err, nutrition.ErrConversion):
		httpx.WriteError(w, http.StatusUnprocessableEntity, nutrition.ErrConversion.Error())
	case errors.Is(err, store.ErrNotFound):
		httpx.NotFound(w, r)
	case errors.Is(err, store.ErrNutritionConflict):
		httpx.WriteError(w, http.StatusConflict, "nutrition revision or request conflicts with a saved record")
	default:
		// PostgreSQL errors can contain private field values in constraint detail.
		httpx.Fail(w, r, errors.New("nutrition store operation failed"))
	}
}

func nutritionBody[I, O any](status int, fn func(context.Context, uuid.UUID, I) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in I
		if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
			httpx.WriteDecodeError(w, err)
			return
		}
		out, err := fn(r.Context(), userOf(r).ID, in)
		nutritionAnswer(w, r, status, out, err)
	}
}

func diaryBody[I, O any](h *handler, write func(context.Context, uuid.UUID, *model.Consent, I) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in I
		if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
			httpx.WriteDecodeError(w, err)
			return
		}
		u := userOf(r)
		out, err := write(r.Context(), u.ID, u.Consent, in)
		h.nutritionWriteAnswer(w, r, http.StatusOK, out, err)
	}
}

func nutritionByID[O any](fn func(context.Context, uuid.UUID, uuid.UUID) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil {
			httpx.NotFound(w, r)
			return
		}
		out, err := fn(r.Context(), userOf(r).ID, id)
		nutritionAnswer(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) nutritionFoodDetail(w http.ResponseWriter, r *http.Request) {
	nutritionByID(func(ctx context.Context, user, id uuid.UUID) (model.FoodDetail, error) {
		return h.st.FoodForLanguage(ctx, user, id, r.URL.Query().Get("language"))
	})(w, r)
}

func (h *handler) nutritionFoodFavorite(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httpx.NotFound(w, r)
		return
	}
	u := userOf(r)
	if r.Method == http.MethodDelete {
		err = h.st.DeleteFoodFavorite(r.Context(), u.ID, id)
	} else {
		err = h.st.PutFoodFavorite(r.Context(), u.ID, id, u.Consent)
	}
	h.nutritionWriteAnswer(w, r, http.StatusNoContent, nil, err)
}

// linkFoodBarcode stores a private barcode link (D477): 201, or 200 with X-RYFT-Already-Stored on a repeat. The
// barcode stays in the body; nothing of it is logged.
func (h *handler) linkFoodBarcode(w http.ResponseWriter, r *http.Request) {
	var in model.FoodBarcodeLinkInput
	if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	u := userOf(r)
	out, created, err := h.st.LinkFoodBarcode(r.Context(), u.ID, u.Consent, in)
	status := http.StatusOK
	switch {
	case err != nil:
	case created:
		status = http.StatusCreated
	default:
		w.Header().Set(model.HeaderAlreadyStored, "true")
	}
	h.nutritionWriteAnswer(w, r, status, out, err)
}

// unlinkFoodBarcode is an erasure route: 204 for any valid link ID, the caller's or not; a malformed ID is 404.
func (h *handler) unlinkFoodBarcode(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httpx.NotFound(w, r)
		return
	}
	err = h.st.UnlinkFoodBarcode(r.Context(), userOf(r).ID, id)
	nutritionAnswer(w, r, http.StatusNoContent, nil, err)
}

func (h *handler) searchNutritionFoods(ctx context.Context, user uuid.UUID, in model.FoodSearch) (model.FoodSearchPage, error) {
	out, err := h.st.SearchFoods(ctx, user, in)
	if err == nil {
		metrics.NutritionSearchResults.Observe(float64(len(out.Foods)))
	}
	return out, err
}

func (h *handler) nutritionBarcode(ctx context.Context, user uuid.UUID, in model.FoodBarcodeQuery) (model.FoodBarcodeResult, error) {
	out, err := h.st.LookupFoodBarcode(ctx, user, in)
	if err == nil {
		result := "miss"
		switch {
		case out.Conflicted:
			result = "conflict"
		case len(out.Matches) > 0:
			result = "hit"
		case out.OwnLinked:
			result = "own" // only the account's own links (D477), no public match
		}
		metrics.NutritionBarcode.WithLabelValues(result).Inc()
	}
	return out, err
}

func (h *handler) createNutritionMeal(w http.ResponseWriter, r *http.Request) {
	var in model.NutritionMealInput
	if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	out, created, err := h.st.CreateNutritionMeal(r.Context(), userOf(r).ID, userOf(r).Consent, in)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	h.nutritionWriteAnswer(w, r, status, out, err)
}

func (h *handler) listNutritionMeals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 20, 0
	for key, target := range map[string]*int{"limit": &limit, "offset": &offset} {
		if q.Has(key) {
			n, err := strconv.Atoi(q.Get(key))
			if err != nil {
				nutritionAnswer(w, r, 0, nil, nutrition.ErrInvalid)
				return
			}
			*target = n
		}
	}
	out, err := h.st.NutritionMeals(r.Context(), userOf(r).ID, q.Get("from"), q.Get("to"), limit, offset)
	nutritionAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) patchNutritionMeal(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httpx.NotFound(w, r)
		return
	}
	var in model.NutritionMealPatch
	if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	out, err := h.st.PatchNutritionMeal(r.Context(), userOf(r).ID, id, userOf(r).Consent, in)
	h.nutritionWriteAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteNutritionMeal(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httpx.NotFound(w, r)
		return
	}
	err = h.st.DeleteNutritionMeal(r.Context(), userOf(r).ID, id)
	nutritionAnswer(w, r, http.StatusNoContent, nil, err)
}

func (h *handler) dailyNutrition(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if r.URL.Path == nutritionPrefix+"/daily" {
		from = q.Get("date")
		to = from
	}
	var penalty bool
	if q.Has("chrononutrition") {
		var err error
		penalty, err = strconv.ParseBool(q.Get("chrononutrition"))
		if err != nil {
			nutritionAnswer(w, r, 0, nil, nutrition.ErrInvalid)
			return
		}
	}
	out, err := h.st.NutritionDailyForPolicy(r.Context(), userOf(r).ID, from, to, penalty, time.Now(),
		h.beta.PrivacyPolicyVersion, admittedPilotGrant(r) != nil)
	if err != nil {
		nutritionAnswer(w, r, 0, nil, err)
	} else if r.URL.Path == nutritionPrefix+"/daily" {
		httpx.WriteJSON(w, http.StatusOK, out[0])
	} else {
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}

func (h *handler) healthConsentRequired(w http.ResponseWriter, r *http.Request) {
	consent := h.beta
	consent.Consent = config.ModeOn
	gate.Consent(w, r, consent, model.User{}, "api")
}

func (h *handler) getN2RProfile(w http.ResponseWriter, r *http.Request) {
	out, err := h.st.N2RProfile(r.Context(), userOf(r).ID)
	nutritionAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) putN2RProfile(w http.ResponseWriter, r *http.Request) {
	var in model.N2RProfile
	if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	out, err := h.st.PutN2RProfile(r.Context(), userOf(r).ID, admittedPilotGrant(r), in)
	h.nutritionWriteAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteN2RProfile(w http.ResponseWriter, r *http.Request) {
	err := h.st.DeleteN2RProfile(r.Context(), userOf(r).ID)
	nutritionAnswer(w, r, http.StatusNoContent, nil, err)
}

func (h *handler) currentN2RGuidance(w http.ResponseWriter, r *http.Request) {
	out, err := h.st.N2RGuidance(r.Context(), userOf(r).ID, time.Now())
	nutritionAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) refreshN2R(ctx context.Context) error {
	if !h.st.PilotPolicy.Names(h.beta.PrivacyPolicyVersion) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	all, err := h.st.Flags(ctx)
	if err != nil {
		return errors.New("read nutrition rollout")
	}
	if !nutritionRolloutActive(all) {
		return nil
	}
	// D469: blocked accounts are left out, read once for the pass; a failed read calibrates nobody.
	blocked, err := h.st.BlockedAccounts(ctx)
	if err != nil {
		return errors.New("read blocked accounts")
	}
	err = h.st.RefreshN2RNights(ctx, time.Now(), h.beta.PrivacyPolicyVersion, func(user uuid.UUID) bool {
		return !blocked[user] && flags.Enabled(all, model.FlagNutrition, user)
	})
	if err != nil {
		return errors.New("nutrition calibration pass failed")
	}
	return nil
}

func nutritionRolloutActive(all []model.FeatureFlag) bool {
	for _, f := range all {
		if f.Key == model.FlagNutrition && f.Enabled && (f.RolloutPct > 0 || len(f.AllowUserIDs) > 0) {
			return true
		}
	}
	return false
}

func (h *handler) nutritionGoals(w http.ResponseWriter, r *http.Request) {
	out, err := h.st.NutritionGoals(r.Context(), userOf(r).ID)
	nutritionAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) putNutritionGlucose(w http.ResponseWriter, r *http.Request) {
	var in model.NutritionGlucoseUpload
	if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	user := userOf(r)
	err := h.st.PutNutritionGlucose(r.Context(), user.ID, admittedPilotGrant(r), in.Samples)
	h.nutritionWriteAnswer(w, r, http.StatusNoContent, nil, err)
}

func (h *handler) nutritionWriteAnswer(w http.ResponseWriter, r *http.Request, status int, out any, err error) {
	if errors.Is(err, store.ErrHealthKitConsentChanged) || errors.Is(err, store.ErrConsentRequired) {
		h.healthConsentRequired(w, r)
		return
	}
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) && pgErr.SQLState() == "40001" {
		writeRetryableUnavailable(w, r, errors.New("nutrition write serialization failure"), retryDatabaseMessage)
		return
	}
	nutritionAnswer(w, r, status, out, err)
}

func (h *handler) deleteNutritionGlucose(w http.ResponseWriter, r *http.Request) {
	err := h.st.DeleteNutritionGlucose(r.Context(), userOf(r).ID)
	nutritionAnswer(w, r, http.StatusNoContent, nil, err)
}
