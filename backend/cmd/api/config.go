package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// remoteConfig is GET /v1/config: every feature flag evaluated for the caller, the policy
// in force, where the app's analytics go (null without a project key, D231) and the App
// Attest mode (AA2, D247), and the caller's manual-entry purposes (D478).
func (h *handler) remoteConfig(w http.ResponseWriter, r *http.Request) {
	all, err := h.st.Flags(r.Context())
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	user := userOf(r)
	out := flags.Evaluate(all, user.ID)
	if _, present := out[model.FlagHydration]; !present {
		out[model.FlagHydration] = false
	}
	if _, present := out[model.FlagSyncGzip]; !present {
		out[model.FlagSyncGzip] = true
	}
	if out[model.FlagSyncFitnessTypes] {
		out[model.FlagSyncFitnessTypes] = user.Consent != nil && h.profilePolicy()(user.Consent.PolicyVersion)
	}
	for k, on := range out {
		metrics.FlagEvaluations.WithLabelValues(k, onOff(on)).Inc()
	}
	// The launch controls (D469), always present: the invite flag from BETA_GATE, the pauses (a failed read is
	// state unknown, never a failed config) and the request's build against the minimums.
	invite := h.beta.Gate == config.ModeOn
	pauses := h.launch.MaintenanceState(r.Context())
	update := h.launch.AppUpdate(r)
	httpx.WriteJSON(w, 200, model.RemoteConfig{Plus: h.plusPublic(), Flags: out, EvaluatedAt: time.Now().UTC().Truncate(time.Second), TTLSec: flags.TTL,
		PrivacyPolicyVersion: h.beta.PrivacyPolicyVersion, PrivacyPolicyURL: h.beta.PrivacyPolicyURL, Analytics: h.analytics,
		AppAttest: attestModeValue(h.attestMode), InviteRequired: &invite, Maintenance: &pauses, AppUpdate: &update,
		Purposes: h.purposeStates(all, user)})
}

// attestModeValue is RemoteConfig.AppAttest for APP_ATTEST: off, warn or on, a closed enum; unset is off.
func attestModeValue(m config.Mode) string {
	switch m {
	case config.ModeWarn:
		return model.AppAttestWarn
	case config.ModeOn:
		return model.AppAttestOn
	}
	return model.AppAttestOff
}

// analyticsConfig is what GET /v1/config serves as analytics: nil (null) without a project key.
func analyticsConfig(a config.Analytics) *model.AnalyticsConfig {
	if a.ProjectKey == "" {
		return nil
	}
	return &model.AnalyticsConfig{Host: a.Host, ProjectKey: a.ProjectKey}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// maxAllowList bounds a flag's allow-list (testers, not a user segment).
const maxAllowList = 1000

// admin serves the operator's /v1/admin routes (feature flags, invite codes, users, feedback, audit).
// They are not user routes: the bearer is ADMIN_API_KEY or an operator's Supabase token (adminauth.go),
// and the caller travels in the context as the admin actor, which every log line and audit row names.
type admin struct {
	h *handler
}

// keyFingerprint names an admin key in logs without revealing it: the first 8
// hex digits of its SHA-256.
func keyFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:4])
}

func (a admin) flags(w http.ResponseWriter, r *http.Request) {
	all, err := a.h.st.Flags(r.Context())
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	httpx.WriteJSON(w, 200, all)
}

func (a admin) putFlag(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	var in model.FlagInput
	if err := httpx.ReadJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteDecodeError(w, err)
		return
	}
	msg := ""
	switch {
	case !flags.ValidKey(key):
		msg = "key must be dotted lowercase segments, e.g. train.enabled (at most 64 characters)"
	case in.Enabled == nil || in.RolloutPct == nil:
		msg = "enabled and rollout_pct are required"
	case flags.AllowListOnly(key) && *in.RolloutPct != 0:
		msg = "rollout_pct must be 0 for the " + key + " allow-list"
	case *in.RolloutPct < 0 || *in.RolloutPct > 100:
		msg = "rollout_pct must be 0-100"
	case len(in.AllowUserIDs) > maxAllowList:
		msg = "allow_user_ids holds at most 1000 ids"
	case flags.Pilot(key) && len(in.AllowUserIDs) > 1:
		msg = "allow_user_ids holds at most one account for the " + key + " pilot"
	}
	if msg != "" {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, 422, msg)
		return
	}
	pre, err := flagPrecondition(r)
	if err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	// A deleted account's id is refused (D328): DeleteUser removed it from every list, a PUT must not put it back.
	deleted, err := a.h.st.DeletedUserIDs(r.Context(), in.AllowUserIDs)
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	if len(deleted) > 0 {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "allow_user_ids holds a deleted account: "+deleted[0].String())
		return
	}
	f, created, err := a.h.st.PutFlagIf(r.Context(), model.FeatureFlag{Key: key, Enabled: *in.Enabled,
		RolloutPct: *in.RolloutPct, AllowUserIDs: in.AllowUserIDs}, pre)
	if errors.Is(err, store.ErrFlagChanged) {
		flagChanged(w, r)
		return
	}
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "feature flag set", "key", f.Key, "enabled", f.Enabled,
		"rollout_pct", f.RolloutPct, "allow_users", len(f.AllowUserIDs), "created", created)
	status := 200
	if created {
		status = 201
	}
	httpx.WriteJSON(w, status, f)
}

func (a admin) deleteFlag(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	pre, err := flagPrecondition(r)
	if err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	err = a.h.st.DeleteFlagIf(r.Context(), key, pre)
	if errors.Is(err, store.ErrFlagChanged) {
		flagChanged(w, r)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, 404, "no such flag")
		return
	}
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "feature flag deleted", "key", key)
	w.WriteHeader(http.StatusNoContent)
}

// flagPrecondition reads PUT/DELETE /v1/admin/flags/{key}'s If-Match (the row's updated_at as GET returned it,
// RFC 3339, quotes optional) or If-None-Match: * (PUT only, create only). D483. Neither header: unconditional.
func flagPrecondition(r *http.Request) (store.FlagPrecondition, error) {
	match, none := r.Header.Values("If-Match"), r.Header.Values("If-None-Match")
	switch {
	case len(match) > 0 && len(none) > 0:
		return store.FlagPrecondition{}, errors.New("send only one of If-Match and If-None-Match")
	case len(none) > 0:
		if r.Method != http.MethodPut || len(none) != 1 || strings.TrimSpace(none[0]) != "*" {
			return store.FlagPrecondition{}, errors.New("If-None-Match is only supported as * on PUT")
		}
		return store.FlagPrecondition{CreateOnly: true}, nil
	case len(match) > 0:
		value := ""
		if len(match) == 1 {
			value = strings.TrimSpace(match[0])
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return store.FlagPrecondition{}, errors.New("If-Match must be the flag's updated_at (RFC 3339)")
		}
		return store.FlagPrecondition{UpdatedAt: &at}, nil
	}
	return store.FlagPrecondition{}, nil
}

// flagChanged is the 412 of a flag write whose precondition failed; the row is untouched.
func flagChanged(w http.ResponseWriter, r *http.Request) {
	metrics.AdminRequests.WithLabelValues("invalid").Inc()
	httpx.WriteCodedError(w, r, http.StatusPreconditionFailed, model.CodeFlagChanged, store.ErrFlagChanged.Error())
}
