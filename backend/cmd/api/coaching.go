package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/wearables"
)

func (h *handler) coachingNow() time.Time {
	if h.coachingClock != nil {
		return h.coachingClock()
	}
	return time.Now()
}

func (h *handler) coachingRoutes(api routeMux) {
	api.HandleFunc("GET /v1/users/goal-profile", h.nutritionGate(func(w http.ResponseWriter, r *http.Request) {
		out, err := h.st.CoachingGoal(r.Context(), userOf(r).ID)
		h.coachingGoalAnswer(w, r, http.StatusOK, out, err)
	}))
	api.HandleFunc("PUT /v1/users/goal-profile", h.nutritionGate(h.putCoachingGoal))
	api.HandleFunc("DELETE /v1/users/goal-profile", h.deleteCoachingGoal)
	api.HandleFunc("PUT /v1/coaching/feedback/{date}", h.nutritionGate(func(w http.ResponseWriter, r *http.Request) {
		var in model.CoachingFeedback
		if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
			httpx.WriteDecodeError(w, err)
			return
		}
		out, err := h.st.PutCoachingFeedback(r.Context(), userOf(r).ID, admittedPilotGrant(r), r.PathValue("date"), in, h.coachingNow())
		h.nutritionWriteAnswer(w, r, http.StatusOK, out, err)
	}))
	api.HandleFunc("GET /v1/coaching/daily-briefing", h.nutritionGate(func(w http.ResponseWriter, r *http.Request) {
		ctx, user := r.Context(), userOf(r)
		out, err := h.st.CoachingBriefing(ctx, user.ID, h.coachingNow(), h.statusPolicy())
		if err != nil || out.Plan == nil {
			nutritionAnswer(w, r, 200, out, err)
			return
		}
		all, err := h.st.Flags(ctx)
		if err != nil {
			coachBriefUnavailable(w, r, err)
			return
		}
		if flags.Enabled(all, model.FlagTodayRecommendation, user.ID) {
			result, err := h.coach().Day(ctx, user, all, out.Date, true)
			if err != nil {
				h.coachBriefError(w, r, err)
				return
			}
			out.Plan = servedPlan(out.Plan, result.Plan)
		}
		nutritionAnswer(w, r, 200, out, nil)
	}))
}

// ignoredGoalProfileVersion accepts an echoed version without decoding its value.
type ignoredGoalProfileVersion struct{}

func (*ignoredGoalProfileVersion) UnmarshalJSON([]byte) error { return nil }

func (h *handler) putCoachingGoal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		model.GoalProfile
		Version ignoredGoalProfileVersion `json:"version"`
	}
	if err := httpx.ReadSingleJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	if !periodization.ValidProfile(in.GoalProfile) {
		nutritionAnswer(w, r, 0, nil, nutrition.ErrInvalid)
		return
	}
	condition, err := goalProfilePrecondition(r)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := h.st.PutCoachingGoal(r.Context(), userOf(r).ID, admittedPilotGrant(r), in.GoalProfile, h.coachingNow(), condition)
	h.coachingGoalAnswer(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteCoachingGoal(w http.ResponseWriter, r *http.Request) {
	condition, err := goalProfilePrecondition(r)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := h.st.DeleteCoachingGoal(r.Context(), userOf(r).ID, condition)
	h.coachingGoalAnswer(w, r, http.StatusNoContent, out, err)
}

func goalProfilePrecondition(r *http.Request) (store.GoalProfilePrecondition, error) {
	match, none := r.Header.Values("If-Match"), r.Header.Values("If-None-Match")
	switch {
	case len(match) > 0 && len(none) > 0:
		return store.GoalProfilePrecondition{}, errors.New("send only one of If-Match and If-None-Match")
	case len(none) > 0:
		if r.Method == http.MethodDelete || len(none) != 1 || strings.TrimSpace(none[0]) != "*" {
			return store.GoalProfilePrecondition{}, errors.New("If-None-Match is only supported as * on PUT")
		}
		return store.GoalProfilePrecondition{CreateOnly: true}, nil
	case len(match) > 0:
		value := strings.Join(match, ",")
		if strings.TrimSpace(value) == "*" {
			return store.GoalProfilePrecondition{MatchAny: true}, nil
		}
		return store.GoalProfilePrecondition{Versions: goalProfileMatchVersions(value)}, nil
	default:
		return store.GoalProfilePrecondition{}, nil
	}
}

func goalProfileMatchVersions(value string) []string {
	versions := []string{}
	start, quoted := 0, false
	for i, ch := range value + "," {
		if ch == '"' {
			quoted = !quoted
		}
		if ch != ',' || quoted {
			continue
		}
		tag := strings.TrimSpace(value[start:i])
		start = i + 1
		if tag == "" || strings.HasPrefix(tag, "W/") {
			continue
		}
		if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
			tag = tag[1 : len(tag)-1]
		}
		versions = append(versions, tag)
	}
	return versions
}

func (h *handler) canReadCoachingGoal(ctx context.Context, userID uuid.UUID) bool {
	all, err := h.st.Flags(ctx)
	if err != nil || !nutritionPilotEnabled(all, userID) {
		return false
	}
	fresh, _, err := h.st.GetUser(ctx, userID)
	return err == nil && h.st.PilotPolicy.Grant(fresh.Consent, h.beta.PrivacyPolicyVersion) != nil
}

func (h *handler) coachingGoalAnswer(w http.ResponseWriter, r *http.Request, status int, out *model.GoalProfile, err error) {
	if errors.Is(err, store.ErrHealthKitConsentChanged) {
		h.healthConsentRequired(w, r)
		return
	}
	changed := errors.Is(err, store.ErrGoalProfileChanged)
	redacted := changed && !h.canReadCoachingGoal(r.Context(), userOf(r).ID)
	if out != nil && (err == nil || (changed && !redacted)) {
		w.Header().Set("ETag", strconv.Quote(out.Version))
	}
	if changed {
		httpx.SetCode(r, model.CodePreconditionFailed)
		var current **model.GoalProfile
		if !redacted {
			current = &out
		}
		httpx.WriteJSON(w, http.StatusPreconditionFailed, model.GoalProfilePreconditionFailed{
			Error:     store.ErrGoalProfileChanged.Error(),
			Code:      model.CodePreconditionFailed,
			RequestID: w.Header().Get(httpx.RequestIDHeader),
			Current:   current,
		})
		return
	}
	nutritionAnswer(w, r, status, out, err)
}

// servedPlan is the plan of the daily briefing once the brief is served: the brief's variant of it, or the
// briefing's own when the brief has no plan for the day (it applies RyftAgeAdult and reads the day on its own
// terms), never a null where the briefing had one.
func servedPlan(own, brief *model.CoachingPlan) *model.CoachingPlan {
	if brief == nil {
		return own
	}
	return brief
}

func (a admin) evaluationMetrics(w http.ResponseWriter, r *http.Request) {
	since := r.URL.Query().Get("since")
	if since == "" {
		since = time.Now().UTC().AddDate(0, 0, -30).Format(time.DateOnly)
	}
	if date, err := time.Parse(time.DateOnly, since); err != nil || date.Year() < 2000 || date.Year() > 2200 {
		httpx.WriteError(w, 422, "since must be a calendar date")
		return
	}
	out, err := a.h.st.CoachingCohorts(r.Context(), since)
	if out == nil && err == nil {
		out = []model.EvaluationCohort{}
	}
	nutritionAnswer(w, r, 200, out, err)
}

type partnerConfig struct {
	secrets   map[string]string
	fetch     wearables.Fetchers
	token     string
	transport http.RoundTripper
}

func loadPartnerConfig() (partnerConfig, error) {
	out := partnerConfig{secrets: map[string]string{"garmin": os.Getenv("COACHING_GARMIN_WEBHOOK_SECRET"),
		"suunto": os.Getenv("COACHING_SUUNTO_WEBHOOK_SECRET")}, token: os.Getenv("COACHING_PARTNER_FETCH_TOKEN")}
	garminURL, suuntoURL := os.Getenv("COACHING_GARMIN_FETCH_URL"), os.Getenv("COACHING_SUUNTO_FETCH_URL")
	if httpx.CloudRunService() || os.Getenv("CLOUD_RUN_JOB") != "" {
		if out.secrets["garmin"] != "" || out.secrets["suunto"] != "" || out.token != "" || garminURL != "" || suuntoURL != "" {
			return out, errors.New("coaching relays require an approved connector before Cloud Run activation")
		}
	}
	if out.secrets["garmin"] != "" && out.secrets["garmin"] == out.secrets["suunto"] {
		return out, errors.New("coaching relays must use distinct signing keys")
	}
	var err error
	out.fetch, err = wearables.NewFetchers(garminURL, suuntoURL)
	if err != nil {
		return out, err
	}
	for kind, key := range out.secrets {
		if key != "" && len(key) < 32 {
			return out, errors.New("partner webhook key must be at least 32 bytes")
		}
		if key != "" && kind == "suunto" && (out.fetch[kind] == nil || out.token == "") {
			return out, errors.New("suunto webhook requires its authenticated fetch bridge")
		}
	}
	return out, nil
}

func (h *handler) partnerWebhook(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret := h.partners.secrets[kind]
		if secret == "" {
			httpx.NotFound(w, r)
			return
		}
		signatures := r.Header.Values("X-HMAC-SHA256-Signature")
		if len(signatures) != 1 || signatures[0] == "" {
			httpx.WriteError(w, 401, "invalid wearable signature")
			return
		}
		const deadline = 1700 * time.Millisecond
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(deadline))
		ctx, cancel := context.WithTimeout(r.Context(), deadline)
		defer cancel()
		payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, wearables.PartnerBodyLimit))
		if err != nil {
			httpx.WriteError(w, 413, "wearable payload exceeds the request budget")
			return
		}
		if !wearables.Signed(payload, signatures[0], secret) {
			httpx.WriteError(w, 401, "invalid wearable signature")
			return
		}
		httpx.MarkVerified(r)
		contentTypes := r.Header.Values("Content-Type")
		if len(contentTypes) != 1 {
			httpx.WriteError(w, 415, "unsupported wearable content type")
			return
		}
		mediaType, _, err := mime.ParseMediaType(contentTypes[0])
		supportedContentType := mediaType == "application/json" || kind == "suunto" && mediaType == "application/x-www-form-urlencoded"
		if err != nil || !supportedContentType {
			httpx.WriteError(w, 415, "unsupported wearable content type")
			return
		}
		if kind == "suunto" && json.Valid(payload) != (mediaType == "application/json") {
			httpx.WriteError(w, 422, "invalid wearable notification")
			return
		}
		deliveries, err := wearables.DecodeDelivery(kind, payload)
		if err != nil || len(deliveries) > 128 {
			httpx.WriteError(w, 422, "invalid wearable notification")
			return
		}
		if len(deliveries) > 0 && h.st.PilotPolicy.Names(h.beta.PrivacyPolicyVersion) {
			// Per-account admission needs a migration: only enqueue_wearable can resolve the private link.
			all, err := h.st.Flags(ctx)
			if err != nil {
				httpx.WriteError(w, http.StatusServiceUnavailable, "wearable rollout unavailable")
				return
			}
			if !nutritionRolloutActive(all) {
				w.WriteHeader(http.StatusOK)
				return
			}
			if err := h.st.EnqueueWearable(ctx, kind, h.beta.PrivacyPolicyVersion, deliveries); err != nil {
				httpx.WriteError(w, 503, "wearable queue unavailable")
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (h *handler) processWearables(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Retention applies to existing data even after disabling the last provider.
	if err := h.st.PurgeWearableInbox(ctx, h.coachingNow()); err != nil {
		return errors.New("wearable queue retention failed")
	}
	if !h.st.PilotPolicy.Names(h.beta.PrivacyPolicyVersion) {
		return nil
	}
	var providers []string
	for provider, secret := range h.partners.secrets {
		if secret != "" {
			providers = append(providers, provider)
		}
	}
	if len(providers) == 0 {
		return nil
	}
	// D469: partner deliveries wait, pending and with their attempts untouched, while connections is paused or its
	// state cannot be read. The retention above runs anyway but keeps them: while connections or all is paused it
	// purges completed rows only, and a blocked account's pending rows never (purge_wearable, 0124); the unblock and
	// the resume restart their 7 days. A blocked account's are never leased (claim_wearable).
	if paused, err := controls.Paused(ctx, h.workerPauses(), model.ScopeConnections); paused {
		controls.Skipped("api", "wearable_inbox", controls.Cause(err))
		if err != nil {
			return errors.New("wearable queue: the pause state could not be read")
		}
		return nil
	}
	for range 6 {
		job, err := h.st.ClaimWearable(ctx, h.coachingNow(), h.beta.PrivacyPolicyVersion, providers)
		if err != nil {
			return errors.New("wearable claim failed")
		}
		if job == nil {
			return nil
		}
		all, err := h.st.Flags(ctx)
		if err != nil {
			if err := h.st.FinishWearable(ctx, *job, h.coachingNow(), false); err != nil {
				return errors.New("wearable queue completion failed")
			}
			return errors.New("read wearable rollout")
		}
		if !flags.Enabled(all, model.FlagNutrition, job.User) {
			if err := h.st.FinishWearable(ctx, *job, h.coachingNow(), true); err != nil {
				return errors.New("wearable queue completion failed")
			}
			continue
		}
		body, err := h.partners.fetch.Fetch(ctx, job.Source, job.Delivery, h.partners.token, h.partners.transport)
		if err == nil {
			err = h.st.ApplyWearable(ctx, *job, body, h.beta.PrivacyPolicyVersion, h.coachingNow())
		}
		if err != nil {
			if finalize := h.st.FinishWearable(ctx, *job, h.coachingNow(), false); finalize != nil {
				return errors.New("wearable queue completion failed")
			}
			return errors.New("wearable processing failed, retry scheduled")
		}
	}
	return nil
}

func (h *handler) refreshCoaching(ctx context.Context) error {
	if !h.st.PilotPolicy.Names(h.beta.PrivacyPolicyVersion) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	all, err := h.st.Flags(ctx)
	if err != nil {
		return errors.New("read coaching rollout")
	}
	for _, flag := range all {
		if flag.Key == model.FlagNutrition && flag.Enabled && (flag.RolloutPct > 0 || len(flag.AllowUserIDs) > 0) {
			// D469: blocked accounts are left out, read once for the pass; a failed read evaluates nobody.
			blocked, err := h.st.BlockedAccounts(ctx)
			if err != nil {
				return errors.New("read blocked accounts")
			}
			err = h.st.RefreshCoaching(ctx, h.coachingNow(), h.beta.PrivacyPolicyVersion, func(user uuid.UUID) bool {
				return !blocked[user] && flags.Enabled(all, model.FlagNutrition, user)
			})
			if err != nil {
				return errors.New("coaching evaluation pass failed")
			}
			break
		}
	}
	return nil
}
