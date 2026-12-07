package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestHydrationHTTP(t *testing.T) {
	rig := newNutritionRig(t, func(h *handler) { h.beta.Consent = config.ModeWarn })
	user, other := rig.account(), rig.account(true)
	tagID, logID := uuid.New(), uuid.New()
	tags, logs := "/v1/hydration/tags", "/v1/hydration/logs"
	tagPath, logPath := tags+"/"+tagID.String(), logs+"/"+logID.String()
	tagBody := map[string]any{"revision": 0, "name": "Private-Bottle-Name", "volume_ml": 2731,
		"drink_type": "water", "default_mode": "ask_half"}
	logBody := map[string]any{"client_log_id": logID, "tag_id": tagID, "volume_ml": 4679, "caffeine_mg": 712.75,
		"drink_type": "tea", "source": "nfc", "timezone": "Europe/Berlin", "logged_at": "2026-12-07T08:30:00+05:30"}
	check := func(who uuid.UUID, method, path string, body any, status int, code string) string {
		t.Helper()
		w := rig.do(who, method, path, body)
		if w.Code != status || code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("%s %s: %d %s, want %d %s", method, path, w.Code, w.Body, status, code)
		}
		if method == http.MethodGet && status == 200 && strings.Contains(path, "hydration") &&
			w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: missing no-store", path)
		}
		return w.Body.String()
	}
	check(uuid.Nil, "GET", tags, nil, 401, "")
	check(user, "PUT", tagPath, tagBody, 404, "")
	check(other, "DELETE", tagPath+"?revision=1", nil, 204, "")
	check(other, "DELETE", logPath, nil, 204, "")
	check(other, "GET", "/v1/me/hydration-export", nil, 200, "")
	var remote model.RemoteConfig
	if err := json.Unmarshal([]byte(check(user, "GET", "/v1/config", nil, 200, "")), &remote); err != nil {
		t.Fatal(err)
	}
	if on, present := remote.Flags[model.FlagHydration]; !present || on {
		t.Fatal("hydration flag must be present and disabled by default")
	}
	if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagHydration, Enabled: true,
		AllowUserIDs: []uuid.UUID{user, other}}); err != nil {
		t.Fatal(err)
	}
	check(other, "PUT", tagPath, tagBody, 403, "consent_required")
	check(user, "PUT", tagPath, "{", 400, "")
	check(user, "PUT", tagPath, strings.Repeat(" ", 65537), 413, "")
	check(user, "PUT", tagPath, `{"name":"Bottle","volume_ml":500,"drink_type":"water","default_mode":"instant"}`, 422, "")
	check(user, "PUT", tagPath, tagBody, 201, "")
	check(user, "PUT", tagPath, tagBody, 200, "")
	tagBody["name"] = "Private-Bottle-Name Updated"
	check(user, "PUT", tagPath, tagBody, 409, "revision_conflict")
	tagBody["revision"] = 1
	check(user, "PUT", tagPath, tagBody, 200, "")
	check(user, "GET", tags, nil, 200, "")
	check(user, "GET", tagPath, nil, 200, "")
	foreign := check(other, "GET", tagPath, nil, 404, "")
	unknown := check(other, "GET", tags+"/"+uuid.NewString(), nil, 404, "")
	var a, b map[string]any
	if err := json.Unmarshal([]byte(foreign), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(unknown), &b); err != nil {
		t.Fatal(err)
	}
	if a["error"] != b["error"] || a["code"] != nil || b["code"] != nil {
		t.Fatal("foreign and unknown scans must look the same")
	}
	check(user, "POST", logs, logBody, 201, "")
	check(user, "PATCH", logPath, `{"revision":1,"caffeine_mg":null}`, 200, "")
	if replay := check(user, "POST", logs, logBody, 200, ""); !strings.Contains(replay, `"revision":2`) ||
		!strings.Contains(replay, `"caffeine_mg":null`) || !strings.Contains(replay, `2026-12-07T08:30:00+05:30`) {
		t.Fatal("replay did not include stored patch and device offset")
	}
	logBody["volume_ml"] = 4680
	check(user, "POST", logs, logBody, 409, "hydration_conflict")
	logBody["volume_ml"] = 4679
	check(user, "PATCH", logPath, `{"revision":1}`, 409, "revision_conflict")
	check(user, "PATCH", logPath, `{"revision":2,"volume_ml":null}`, 422, "")
	check(user, "GET", "/v1/hydration/changes?since=invalid", nil, 422, "")
	check(user, "GET", "/v1/hydration/changes?limit=1", nil, 200, "")
	check(user, "GET", "/v1/hydration/summary?from=2026-12-01&to=2027-01-01", nil, 422, "")
	check(user, "GET", "/v1/hydration/summary?from=2026-12-01&to=2026-12-31", nil, 200, "")
	if err := rig.st.RevokeConsent(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	daily := check(user, "GET", "/v1/hydration/daily?date=2026-12-07", nil, 200, "")
	if !strings.Contains(daily, `"total_ml":4679`) || !strings.Contains(daily, `"sweat_source":"none"`) {
		t.Fatal("owner totals after withdrawal are missing")
	}
	check(user, "POST", logs, logBody, 403, "consent_required")
	check(user, "GET", "/v1/me/hydration-export", nil, 200, "")
	check(user, "DELETE", logPath, nil, 204, "")
	check(user, "DELETE", tagPath+"?revision=2", nil, 204, "")
	check(user, "GET", tags+"/A-Name-In-Path", nil, 400, "")
	private := regexp.MustCompile(`Private-Bottle-Name|A-Name-In-Path|:(2731|4679|712\.75)[,}]`)
	if private.MatchString(rig.logs.String()) {
		t.Fatal("hydration value appeared in logs")
	}
}

func TestHydrationBetaAndExport(t *testing.T) {
	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn} {
		t.Run(string(mode), func(t *testing.T) {
			rig := newNutritionRig(t, func(h *handler) { h.beta.Gate = mode })
			user := rig.account(true)
			for _, route := range []struct{ method, path string }{
				{"GET", "/v1/hydration/tags"},
				{"DELETE", "/v1/hydration/tags/" + uuid.NewString() + "?revision=1"},
				{"DELETE", "/v1/hydration/logs/" + uuid.NewString()},
			} {
				response := rig.do(user, route.method, route.path, nil)
				switch {
				case mode == config.ModeOn:
					if response.Code != 403 || !strings.Contains(response.Body.String(), "invite_required") {
						t.Fatalf("beta on: %d %s", response.Code, response.Body)
					}
				case response.Header().Get("X-RYFT-Gate") != "invite_required":
					t.Fatal("missing beta warning")
				}
			}
			response := rig.do(user, "GET", "/v1/me/hydration-export", nil)
			if response.Code != 200 || response.Header().Get("X-RYFT-Gate") != "" {
				t.Fatalf("export: %d %s", response.Code, response.Body)
			}
		})
	}
}

func TestHydrationAttestBeforeBeta(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	mux := newMux(&handler{log: log}, muxOptions{
		log: log, verifier: nutritionVerifier{}, ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: config.ModeOn, attest: config.AppAttest{Mode: config.ModeOn},
		authMode: config.AuthAPIKey, clients: httpx.NewClientKeys(1),
		loadUser: func(_ context.Context, principal auth.Principal) (model.User, error) {
			return model.User{ID: principal.UserID}, nil
		},
	})
	user := uuid.NewString()
	for _, path := range []string{"/v1/hydration/tags", "/v1/me/hydration-export"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("bearer comes first: %d", w.Code)
		}
		r.Header.Set("Authorization", "Bearer "+user)
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "app_attest_required") {
			t.Fatalf("attest before beta: %d %s", w.Code, w.Body)
		}
	}
}

func TestHydrationPatchBody(t *testing.T) {
	for _, tt := range []struct {
		body         string
		want         int
		setsCaffeine bool
	}{
		{`{"revision":1}`, 200, false},
		{`{"revision":1,"caffeine_mg":null}`, 200, true},
		{`{"revision":1,"healthkit_sample_uuid":"invalid"}`, 422, false},
		{`{"revision":1,"volume_ml":1.0000000000000001}`, 422, false},
		{`{"revision":1,"unknown":null}`, 400, false},
		{`{"revision"`, 400, false},
		{"null", 422, false},
		{strings.Repeat(" ", 65537), 413, false},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPatch, "/v1/hydration/logs/id", strings.NewReader(tt.body))
		var p model.HydrationLogPatch
		if ok := readHydrationBody(w, r, &p); (tt.want == 200) != ok || w.Code != tt.want ||
			p.CaffeineMG.Set != tt.setsCaffeine || p.CaffeineMG.Value != nil {
			t.Errorf("patch body: status %d, want %d", w.Code, tt.want)
		}
	}
}

func TestHydrationDateQuery(t *testing.T) {
	for query, want := range map[string]bool{
		"from=2026-12-01&to=2026-12-31": true,
		"from=2026-12-01&to=2027-01-01": false,
		"from=2026-02-29&to=2026-03-01": false,
		"from=2026-12-09&to=2026-12-08": false,
	} {
		q, err := hydrationQuery(query, "from", "to")
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = hydrationDateRange(q.Get("from"), q.Get("to"))
		if (err == nil) != want {
			t.Errorf("%s: %v", query, err)
		}
	}
	if _, err := hydrationQuery("limit=1&limit=2", "limit"); err == nil {
		t.Fatal("duplicate parameter accepted")
	}
}

func TestHydrationCurrentWeightAndSweat(t *testing.T) {
	rig := newNutritionRig(t)
	user := rig.account()
	ctx := t.Context()
	for _, key := range []string{model.FlagHydration, model.FlagNutrition} {
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rig.pool.Exec(ctx, "UPDATE users SET weight_manual_kg=70, weight_manual_at=now() WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-12 * time.Hour)
	if _, err := rig.pool.Exec(ctx, "INSERT INTO workouts (id,user_id,start_at,end_at,activity,source) VALUES ($1,$2,$3,$4,'running','test')",
		uuid.New(), user, day, day.Add(48*time.Minute)); err != nil {
		t.Fatal(err)
	}
	read := func(sweat int, source string) {
		t.Helper()
		response := rig.do(user, "GET", "/v1/hydration/daily?date="+day.Format(time.DateOnly), nil)
		var out model.HydrationDay
		if err := json.Unmarshal(response.Body.Bytes(), &out); response.Code != 200 || err != nil ||
			out.Goal.BodyMassKG == nil || *out.Goal.BodyMassKG != 70 || out.Goal.SweatML != sweat || out.Goal.SweatSource != source {
			t.Fatalf("goal: %d %s", response.Code, response.Body)
		}
	}
	read(0, "none")
	if _, err := rig.st.PutN2RProfile(ctx, user, model.N2RProfile{BodyMassKG: 80}); err != nil {
		t.Fatal(err)
	}
	read(640, "n2r")
	if err := rig.st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	read(0, "none")
}

// Codex r1 finding 1
func TestHydrationConsentChangedMatchesGate(t *testing.T) {
	r := httptest.NewRequest(http.MethodPut, "/v1/hydration/tags/"+uuid.NewString(), nil)
	want := httptest.NewRecorder()
	gate.Consent(want, r, config.Beta{Consent: config.ModeOn, PrivacyPolicyVersion: nutritionPolicy}, model.User{}, "api")
	got := httptest.NewRecorder()
	h := &handler{beta: config.Beta{Consent: config.ModeWarn, PrivacyPolicyVersion: nutritionPolicy}}
	h.hydrationWriteAnswer(got, r, http.StatusOK, nil, store.ErrHealthKitConsentChanged)
	if got.Code != want.Code || got.Body.String() != want.Body.String() {
		t.Errorf("changed grant response = %d %s, want %d %s", got.Code, got.Body, want.Code, want.Body)
	}
}

// Codex r1 finding 1
func TestHydrationHTTPWithdrawalDuringBodyRead(t *testing.T) {
	rig := newNutritionRig(t, func(h *handler) { h.beta.Consent = config.ModeWarn })
	user, id := rig.account(), uuid.NewString()
	if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagHydration, Enabled: true,
		AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	path := "/v1/hydration/tags/" + id
	r := httptest.NewRequest(http.MethodPut, path, nil)
	payload := strings.NewReader(`{"revision":0,"name":"Bottle","volume_ml":500,"drink_type":"water","default_mode":"instant"}`)
	r.ContentLength = int64(payload.Len())
	var withdrew bool
	r.Body = io.NopCloser(hydrationReadFunc(func(p []byte) (int, error) {
		if !withdrew {
			if err := rig.st.RevokeConsent(t.Context(), user); err != nil {
				t.Fatal(err)
			}
			withdrew = true
		}
		return payload.Read(p)
	}))
	r.Header.Set("Authorization", "Bearer "+user.String())
	got := httptest.NewRecorder()
	rig.srv.ServeHTTP(got, r)
	want := rig.do(user, http.MethodPut, path, "{}")
	var a, b model.APIError
	if err := json.Unmarshal(got.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if got.Code != http.StatusForbidden || want.Code != got.Code || a.Error != b.Error ||
		a.Code == nil || b.Code == nil || *a.Code != model.CodeConsentRequired || *a.Code != *b.Code {
		t.Errorf("body read withdrawal response = %d, gate response = %d", got.Code, want.Code)
	}
}

type hydrationReadFunc func([]byte) (int, error)

func (f hydrationReadFunc) Read(p []byte) (int, error) { return f(p) }

// Codex r1 finding 3
func TestHydrationTagDelayedSetupRestoreAndDelete(t *testing.T) {
	rig := newNutritionRig(t)
	user := rig.account()
	if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagHydration, Enabled: true,
		AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	path := "/v1/hydration/tags/" + uuid.NewString()
	setup := map[string]any{"revision": 0, "name": "Bottle", "volume_ml": 500, "drink_type": "water", "default_mode": "instant"}
	check := func(method, path string, body any, status int, code string) *httptest.ResponseRecorder {
		t.Helper()
		w := rig.do(user, method, path, body)
		if w.Code != status || code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("%s: got status %d, want %d %s", method, w.Code, status, code)
		}
		return w
	}
	feed := func() model.HydrationChanges {
		t.Helper()
		w := check("GET", "/v1/hydration/changes", nil, 200, "")
		var out model.HydrationChanges
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Tags) != 1 {
			t.Fatalf("read single tag change: %v", err)
		}
		return out
	}
	check("PUT", path, setup, 201, "")
	check("DELETE", path+"?revision=1", nil, 204, "")
	erased := feed()
	check("DELETE", path+"?revision=1", nil, 204, "")
	check("PUT", path, setup, 409, "hydration_tag_deleted")
	if since := feed(); since.NextCursor != erased.NextCursor || since.Tags[0].DeletedAt == nil || since.Tags[0].Name != nil {
		t.Fatal("delayed setup changed the tombstone")
	}
	setup["revision"] = 1
	check("PUT", path, setup, 409, "revision_conflict")
	check("POST", path+"/restore", setup, 409, "revision_conflict")
	setup["revision"] = erased.Tags[0].Revision
	check("POST", "/v1/hydration/tags/"+uuid.NewString()+"/restore", setup, 404, "")
	check("POST", path+"/restore", setup, 200, "")
	restored := feed()
	if restored.Tags[0].Revision != erased.Tags[0].Revision+1 || restored.NextCursor == erased.NextCursor {
		t.Fatal("restore did not advance the tag revision and feed")
	}
	check("POST", path+"/restore", setup, 200, "")
	setup["name"] = "Different preset"
	check("POST", path+"/restore", setup, 409, "revision_conflict")
	check("DELETE", path+"?revision=1", nil, 409, "revision_conflict")
	if final := feed(); final.NextCursor != restored.NextCursor || final.Tags[0].DeletedAt != nil ||
		final.Tags[0].Revision != 3 || final.Tags[0].Name == nil {
		t.Fatal("restored tag changed on replay or stale deletion")
	}
}

// Codex r1 finding 3
func TestHydrationTagDeleteRequiresRevision(t *testing.T) {
	mux := http.NewServeMux()
	(&handler{}).hydrationRoutes(mux)
	for _, query := range []string{"", "?revision=", "?revision=-1", "?revision=word", "?revision=1&revision=2", "?revision=2147483648"} {
		r := httptest.NewRequest(http.MethodDelete, "/v1/hydration/tags/"+uuid.NewString()+query, nil)
		w := httptest.NewRecorder()
		httpx.Recover(mux).ServeHTTP(w, r)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%q: got %d, want 422", query, w.Code)
		}
	}
}

// Codex r1 finding 4
func TestHydrationChangesLegacyCursorHTTP(t *testing.T) {
	h := &handler{}
	r := httptest.NewRequest(http.MethodGet, "/v1/hydration/changes?since=AQAAAAAAAAAH", nil)
	w := httptest.NewRecorder()
	httpx.Recover(http.HandlerFunc(h.hydrationChanges)).ServeHTTP(w, r)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"hydration_sync_reset"`) {
		t.Errorf("legacy cursor response = %d %s, want 409 hydration_sync_reset", w.Code, w.Body)
	}
}
