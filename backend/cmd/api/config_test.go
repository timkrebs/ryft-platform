package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The seeded flags, an admin change and the evaluation for two users.
func TestRemoteConfig(t *testing.T) {
	st := store.New(testPool(t))
	ctx := context.Background()
	h := &handler{st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a, b := uuid.New(), uuid.New()
	ua, _ := st.EnsureUser(ctx, store.Identity{ID: a})
	ub, _ := st.EnsureUser(ctx, store.Identity{ID: b})
	get := func(u model.User) model.RemoteConfig {
		t.Helper()
		rec := httptest.NewRecorder()
		h.remoteConfig(rec, asUser(httptest.NewRequest(http.MethodGet, "/v1/config", nil), u))
		var c model.RemoteConfig
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &c) != nil {
			t.Fatalf("GET /v1/config: %d %s", rec.Code, rec.Body)
		}
		return c
	}
	c := get(ua)
	want := map[string]bool{"train.enabled": true, "sleep.planner": true, "today.redesign": false,
		"coach.enabled": false, "push.enabled": false, "physiology.card": false, "train.import": false,
		"analytics.enabled": false, model.FlagNutrition: false, model.FlagNutritionDiary: false, "connect.garmin": false,
		model.FlagRecoveryCheckin: false, model.FlagSyncFitnessTypes: false, "app.structure_v2": false,
		model.FlagTodayRecommendation: false, model.FlagTodayStrainTarget: false, model.FlagRyftAge: false, plusFlag: false, model.FlagNutritionRecognition: false,
		model.FlagHydration: false, model.FlagNutritionRecognitionMemory: false, model.FlagSyncGzip: true,
		"app.design_direction": false}
	if c.TTLSec != 21600 || len(c.Flags) != len(want) {
		t.Fatalf("config %+v", c)
	}
	for k, v := range want {
		if on, ok := c.Flags[k]; !ok || on != v {
			t.Errorf("seeded %s = %v, want %v", k, c.Flags[k], v)
		}
	}

	put := func(key, body string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, "/v1/admin/flags/"+key, strings.NewReader(body))
		r.SetPathValue("key", key)
		rec := httptest.NewRecorder()
		admin{h: h}.putFlag(rec, r)
		return rec.Code
	}
	t.Run("sync gzip overrides", func(t *testing.T) {
		const key = model.FlagSyncGzip
		for _, c := range []struct {
			body   string
			status int
			on     bool
		}{
			{`{"enabled": false, "rollout_pct": 100}`, http.StatusCreated, false},
			{`{"enabled": true, "rollout_pct": 0}`, http.StatusOK, false},
			{`{"enabled": true, "rollout_pct": 100}`, http.StatusOK, true},
		} {
			if code := put(key, c.body); code != c.status {
				t.Fatalf("PUT %s: got %d, want %d", key, code, c.status)
			}
			if on, present := get(ua).Flags[key]; !present || on != c.on {
				t.Errorf("%s = %v (present %v), want %v after %s", key, on, present, c.on, c.body)
			}
		}
		if get(ua).Flags["sync.unknown"] {
			t.Error("an unknown flag evaluated on")
		}
	})
	// D439: the kill switch for RYFT · Direction. One key on, off, and deleted (absent is off for the app).
	t.Run("design direction kill switch", func(t *testing.T) {
		const key = "app.design_direction"
		if code := put(key, `{"enabled": true, "rollout_pct": 100}`); code != http.StatusOK {
			t.Fatalf("PUT on: %d", code)
		}
		if on, present := get(ua).Flags[key]; !present || !on {
			t.Errorf("%s = %v (present %v) after on, want true", key, on, present)
		}
		if code := put(key, `{"enabled": false, "rollout_pct": 0, "allow_user_ids": []}`); code != http.StatusOK {
			t.Fatalf("PUT off: %d", code)
		}
		if on, present := get(ua).Flags[key]; !present || on {
			t.Errorf("%s = %v (present %v) after off, want false", key, on, present)
		}
		r := httptest.NewRequest(http.MethodDelete, "/v1/admin/flags/"+key, nil)
		r.SetPathValue("key", key)
		rec := httptest.NewRecorder()
		admin{h: h}.deleteFlag(rec, r)
		if _, present := get(ua).Flags[key]; rec.Code != http.StatusNoContent || present {
			t.Errorf("delete: %d, key present %v, want 204 and absent", rec.Code, present)
		}
		// Back to the seed (enabled, 0 %, an empty allow-list) for whatever reads the row later.
		if code := put(key, `{"enabled": true, "rollout_pct": 0, "allow_user_ids": []}`); code != http.StatusCreated {
			t.Fatalf("PUT seed: %d", code)
		}
		if on, present := get(ua).Flags[key]; !present || on {
			t.Errorf("%s = %v (present %v) at the seed, want false", key, on, present)
		}
	})
	if code := put("today.redesign", `{"enabled": true, "rollout_pct": 0, "allow_user_ids": ["`+b.String()+`"]}`); code != 200 {
		t.Fatalf("update: %d", code)
	}
	if get(ua).Flags["today.redesign"] || !get(ub).Flags["today.redesign"] {
		t.Fatal("the allow-list turns it on for b only")
	}
	if code := put("check.new_flag", `{"enabled": true, "rollout_pct": 100}`); code != 201 || !get(ua).Flags["check.new_flag"] {
		t.Fatalf("create: %d", code)
	}
	for key, body := range map[string]string{"Bad.Key": `{"enabled": true, "rollout_pct": 0}`,
		"a.b": `{"enabled": true}`, "a.c": `{"enabled": true, "rollout_pct": 101}`} {
		if code := put(key, body); code != 422 {
			t.Errorf("PUT %s %s: %d, want 422", key, body, code)
		}
	}
	if code := put("a.d", `{"enabled": true, "rollout_pct": 5, "extra": 1}`); code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	r := httptest.NewRequest(http.MethodDelete, "/v1/admin/flags/check.new_flag", nil)
	r.SetPathValue("key", "check.new_flag")
	rec := httptest.NewRecorder()
	admin{h: h}.deleteFlag(rec, r)
	if _, still := get(ua).Flags["check.new_flag"]; rec.Code != 204 || still {
		t.Fatalf("delete: %d", rec.Code)
	}
}

func TestRemoteConfigFitnessTypes(t *testing.T) {
	st := store.New(testPool(t))
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	const namedPolicy = "test-named-policy"
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &handler{st: st, log: log, beta: defaultBeta(),
		profilePolicyNames: func(version string) bool { return version == namedPolicy }}
	const apiKey = "fitness-config-test-0123456789"
	srv := newMux(h, muxOptions{log: log, verifier: auth.NewAPIKey(apiKey, user),
		ready: func(context.Context) error { return nil }, tick: http.NotFoundHandler(),
		gate: config.ModeOff, authMode: config.AuthAPIKey})
	check := func(state string, want bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var c model.RemoteConfig
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &c) != nil {
			t.Fatalf("%s: GET /v1/config: %d %s", state, rec.Code, rec.Body)
		}
		if on, ok := c.Flags[model.FlagSyncFitnessTypes]; !ok || on != want {
			t.Errorf("%s: fitness flag = %v (present %v), want %v", state, on, ok, want)
		}
	}
	flag := model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: true, AllowUserIDs: []uuid.UUID{user}}
	if _, _, err := st.PutFlag(ctx, flag); err != nil {
		t.Fatal(err)
	}
	check("no consent", false)
	if err := st.GrantConsent(ctx, user, "test-old-policy", nil); err != nil {
		t.Fatal(err)
	}
	check("older consent", false)
	if err := st.GrantConsent(ctx, user, namedPolicy, nil); err != nil {
		t.Fatal(err)
	}
	check("named consent", true)
	flag.Enabled = false
	if _, _, err := st.PutFlag(ctx, flag); err != nil {
		t.Fatal(err)
	}
	check("flag switched off", false)
	flag.Enabled = true
	if _, _, err := st.PutFlag(ctx, flag); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	check("revoked consent", false)
}

// The allow-list-only keys refuse a percentage: Garmin (D459) and the GPS pilot keys (D481).
func TestAdminRefusesGarminRollout(t *testing.T) {
	for _, tc := range []struct{ key, body string }{
		{"connect.garmin", `{"enabled":true,"rollout_pct":1}`},
		{model.FlagActivitiesGPSWalking, `{"enabled":true,"rollout_pct":5}`},
		{model.FlagActivitiesGPSRunning, `{"enabled":true,"rollout_pct":5}`},
	} {
		t.Run(tc.key, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPut, "/v1/admin/flags/"+tc.key, strings.NewReader(tc.body))
			r.SetPathValue("key", tc.key)
			w := httptest.NewRecorder()
			admin{}.putFlag(w, r)
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "rollout_pct must be 0 for the "+tc.key+" allow-list") {
				t.Fatalf("admin allowed a percentage rollout: %d %s", w.Code, w.Body.String())
			}
		})
	}
}
