package main

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/notify"
	"github.com/timkrebs/ryft/internal/store"
)

// apnsToken is a device token as the app sends it (hex; 32 bytes today, Apple
// may make them longer).
var apnsToken = regexp.MustCompile(`^[0-9a-f]{64,200}$`)

// registerPush is POST /v1/devices/{id}/push: the install's APNs token.
func (h *handler) registerPush(w http.ResponseWriter, r *http.Request) {
	device, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, 400, "device id must be a UUID")
		return
	}
	var reg model.PushRegistration
	if err := httpx.ReadJSON(w, r, &reg, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	reg.Token = strings.ToLower(strings.TrimSpace(reg.Token))
	switch {
	case !apnsToken.MatchString(reg.Token):
		httpx.WriteError(w, 422, "token must be the APNs device token in hex")
		return
	case reg.Env != "sandbox" && reg.Env != "production":
		httpx.WriteError(w, 422, "env must be sandbox or production")
		return
	}
	if reg.PushNonce != nil {
		nonce, err := uuid.Parse(*reg.PushNonce)
		if err != nil || nonce.Version() != 4 || nonce.Variant() != uuid.RFC4122 || !strings.EqualFold(nonce.String(), *reg.PushNonce) {
			httpx.WriteError(w, 422, "push_nonce must be a UUIDv4")
			return
		}
	}
	reg.Locale = notify.Language(reg.Locale)
	if p, ok := auth.FromContext(r.Context()); ok {
		reg.AuthIssuedAt = p.IssuedAt
	}
	err = h.st.RegisterPushToken(r.Context(), userOf(r).ID, device, reg)
	switch {
	case errors.Is(err, store.ErrPushSuperseded):
		// Older than a binding of the install or token: another account's (sent
		// before its account signed out here) or this account's under another
		// install ID. The newer binding stays. Nothing for the app to do (D327).
		h.log.InfoContext(r.Context(), "push registration superseded")
	case err != nil:
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deletePush is DELETE /v1/devices/{id}/push (sign-out); idempotent.
func (h *handler) deletePush(w http.ResponseWriter, r *http.Request) {
	device, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, 400, "device id must be a UUID")
		return
	}
	principal, _ := auth.FromContext(r.Context())
	if err := h.st.DeletePushToken(r.Context(), userOf(r).ID, device, principal.IssuedAt); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// patchNotifications is PATCH /v1/me/notifications: categories on or off,
// quiet hours set (local "HH:MM") or cleared (null).
func (h *handler) patchNotifications(w http.ResponseWriter, r *http.Request) {
	var p model.NotificationPatch
	if err := httpx.ReadJSON(w, r, &p, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	served, err := h.st.TodayRecommendationEnabled(r.Context(), userOf(r).ID)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	categories := model.NotifyCategoriesFor(served)
	for c := range p.Categories {
		if !slices.Contains(categories, c) {
			// The message names what this account is served: COACH_GUARDRAIL only while the brief is.
			httpx.WriteError(w, 422, "unknown category "+c+" ("+strings.Join(categories, ", ")+")")
			return
		}
	}
	if q := p.QuietHours.Value; q != nil {
		_, _, okFrom := notify.ParseClock(q.From)
		_, _, okTo := notify.ParseClock(q.To)
		if !okFrom || !okTo {
			httpx.WriteError(w, 422, "quiet_hours.from and .to must be local times HH:MM")
			return
		}
	}
	u, err := h.st.UpdateNotificationPrefs(r.Context(), userOf(r).ID, p)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	serveGuardrailPreference(&u.Notifications, served)
	httpx.WriteJSON(w, 200, u.Notifications)
}

func serveGuardrailPreference(prefs *model.NotificationPrefs, served bool) {
	if !served {
		delete(prefs.Categories, model.NotifyCoachGuardrail)
		return
	}
	if _, stored := prefs.Categories[model.NotifyCoachGuardrail]; !stored {
		prefs.Categories[model.NotifyCoachGuardrail] = true
	}
}
