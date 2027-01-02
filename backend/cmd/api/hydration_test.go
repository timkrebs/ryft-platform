package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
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

func newHydrationRig(t *testing.T, configure ...func(*handler)) *nutritionRig {
	t.Helper()
	return newNutritionRig(t, append([]func(*handler){func(h *handler) {
		h.hydrationPolicyNames = func(version string) bool { return version == nutritionPolicy }
	}}, configure...)...)
}

func TestHydrationHTTP(t *testing.T) {
	rig := newHydrationRig(t, func(h *handler) { h.beta.Consent = config.ModeWarn })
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
	// hydration.enabled is a single-account pilot (D483): list the account that acts next.
	listed := func(who uuid.UUID) {
		t.Helper()
		if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagHydration, Enabled: true,
			AllowUserIDs: []uuid.UUID{who}}); err != nil {
			t.Fatal(err)
		}
	}
	listed(other)
	check(other, "PUT", tagPath, tagBody, 403, "consent_required")
	listed(user)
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
	listed(other)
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
	listed(user)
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
			rig := newHydrationRig(t, func(h *handler) { h.beta.Gate = mode })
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
	rig := newNutritionRig(t, useNutritionPilotPolicy, func(h *handler) { h.hydrationPolicyNames = func(v string) bool { return v == nutritionPilotPolicy } })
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
	read := func(sweat int, source string, weight bool) {
		t.Helper()
		response := rig.do(user, "GET", "/v1/hydration/daily?date="+day.Format(time.DateOnly), nil)
		var out model.HydrationDay
		if err := json.Unmarshal(response.Body.Bytes(), &out); response.Code != 200 || err != nil ||
			(out.Goal.BodyMassKG != nil) != weight || (weight && *out.Goal.BodyMassKG != 70) || out.Goal.SweatML != sweat || out.Goal.SweatSource != source {
			t.Fatalf("goal: %d %s", response.Code, response.Body)
		}
	}
	read(0, "none", true)
	if _, err := rig.st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 80}); err != nil {
		t.Fatal(err)
	}
	read(640, "n2r", true)
	if err := rig.st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	read(0, "none", false)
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
	rig := newHydrationRig(t, func(h *handler) { h.beta.Consent = config.ModeWarn })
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
	rig := newHydrationRig(t)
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

func TestHydrationRecoveryRejectsQueuedRevisions(t *testing.T) {
	rig := newHydrationRig(t)
	ctx := t.Context()
	user, tagID, missingLogID := rig.account(), uuid.New(), uuid.New()
	tagPath := "/v1/hydration/tags/" + tagID.String()
	logs, logID := "/v1/hydration/logs", uuid.New()
	logPath := logs + "/" + logID.String()
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	check := func(method, path, body string, status int, match string) *httptest.ResponseRecorder {
		t.Helper()
		w := rig.do(user, method, path, body)
		if w.Code != status || match != "" && !strings.Contains(w.Body.String(), match) {
			t.Fatalf("%s %s: got %d, want %d %s", method, path, w.Code, status, match)
		}
		return w
	}
	tag := func(revision, name string) string {
		return `{"revision":` + revision + `,"name":"` + name + `","volume_ml":500,"drink_type":"water","default_mode":"instant"}`
	}
	log := func(id uuid.UUID) string {
		return `{"client_log_id":"` + id.String() + `","volume_ml":500,"drink_type":"water","logged_at":"2026-12-07T10:00:00Z","timezone":"UTC","source":"manual"}`
	}
	check("PUT", tagPath, tag("0", "Before"), 201, "")
	check("POST", logs, log(logID), 201, "")
	check("PUT", tagPath, tag("1", "Lost edit"), 200, `"revision":2`)
	check("PATCH", logPath, `{"revision":1,"volume_ml":300}`, 200, `"revision":2`)
	check("POST", logs, log(missingLogID), 201, "")
	var before model.HydrationChanges
	if err := json.Unmarshal(check("GET", "/v1/hydration/changes", "", 200, "").Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	export, err := os.ReadFile("../../../scripts/sql/hydration_restore_export.sql")
	if err != nil {
		t.Fatal(err)
	}
	repair, err := os.ReadFile("../../../scripts/sql/hydration_restore_tombstones.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := rig.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "CREATE TEMP TABLE hydration_restore_snapshot ON COMMIT DROP AS "+string(export)); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"UPDATE hydration_tags SET revision=1,change_seq=1,name='Before' WHERE user_id=$1",
		"DELETE FROM hydration_logs WHERE user_id=$1 AND change_seq=5",
		"UPDATE hydration_logs SET revision=1,change_seq=2,volume_ml=500,effective_hydration_ml=500 WHERE user_id=$1",
		"UPDATE hydration_sync_state SET last_seq=2 WHERE user_id=$1",
	} {
		if _, err := tx.Exec(ctx, stmt, user); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, string(repair)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	check("GET", "/v1/hydration/changes?since="+before.NextCursor, "", 409, "hydration_sync_reset")
	check("PUT", tagPath, tag("3", "New preset"), 200, `"revision":4`)
	check("PATCH", logPath, `{"revision":3,"volume_ml":250}`, 200, `"revision":4`)
	check("DELETE", tagPath+"?revision=2", "", 409, "revision_conflict")
	check("PATCH", logPath, `{"revision":2,"volume_ml":100}`, 409, "revision_conflict")
	check("GET", tagPath, "", 200, `"name":"New preset"`)
	check("POST", logs, log(logID), 200, `"volume_ml":250`)
	check("POST", logs, log(missingLogID), 409, "hydration_conflict")
}

func TestHydrationConsentMustNameHydration(t *testing.T) {
	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn, config.ModeOff} {
		t.Run(string(mode), func(t *testing.T) {
			const oldPolicy, namingPolicy = "2026-12-01", "2026-12-08"
			var h *handler
			rig := newNutritionRig(t, func(handler *handler) {
				h = handler
				h.beta.Consent, h.beta.PrivacyPolicyVersion = mode, oldPolicy
			})
			ctx, user := t.Context(), rig.account(true)
			tagID, logID := uuid.New(), uuid.New()
			tagPath := "/v1/hydration/tags/" + tagID.String()
			logs := "/v1/hydration/logs"
			logPath := logs + "/" + logID.String()
			if err := rig.st.GrantConsent(ctx, user, oldPolicy, nil); err != nil {
				t.Fatal(err)
			}
			if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
				t.Fatal(err)
			}
			tag := `{"revision":0,"name":"Bottle","volume_ml":500,"drink_type":"water","default_mode":"instant"}`
			replacement := strings.Replace(tag, `"revision":0`, `"revision":2`, 1)
			log := `{"client_log_id":"` + logID.String() + `","volume_ml":500,"drink_type":"water","logged_at":"2026-12-07T10:00:00Z","timezone":"UTC","source":"manual"}`
			check := func(method, path, body string, status int) {
				t.Helper()
				w := rig.do(user, method, path, body)
				if w.Code != status || status == 403 && !strings.Contains(w.Body.String(), `"code":"consent_required"`) {
					t.Errorf("%s %s: got %d, want %d", method, path, w.Code, status)
				}
			}
			check("PUT", tagPath, tag, 403)
			check("POST", tagPath+"/restore", replacement, 403)
			check("POST", logs, log, 403)
			check("PATCH", logPath, `{"revision":1}`, 403)
			h.beta.PrivacyPolicyVersion = namingPolicy
			if err := rig.st.GrantConsent(ctx, user, namingPolicy, nil); err != nil {
				t.Fatal(err)
			}
			check("PUT", tagPath, tag, 201)
			check("DELETE", tagPath+"?revision=1", "", 204)
			check("POST", tagPath+"/restore", replacement, 200)
			check("POST", logs, log, 201)
			check("PATCH", logPath, `{"revision":1}`, 200)
			h.beta.PrivacyPolicyVersion = oldPolicy
			if err := rig.st.GrantConsent(ctx, user, oldPolicy, nil); err != nil {
				t.Fatal(err)
			}
			check("GET", "/v1/me/hydration-export", "", 200)
			check("DELETE", tagPath+"?revision=3", "", 204)
			check("DELETE", logPath, "", 204)
		})
	}
}

func TestHydrationUnknownLogDeleteEligibilityAndCap(t *testing.T) {
	const policy = "2026-12-08"
	var h *handler
	rig := newNutritionRig(t, func(handler *handler) {
		h = handler
		h.beta.PrivacyPolicyVersion = policy
	})
	ctx, user, never, target := t.Context(), rig.account(true), rig.account(true), rig.account(true)
	for _, id := range []uuid.UUID{user, never} {
		if err := rig.st.GrantConsent(ctx, id, policy, nil); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(id, logID uuid.UUID) {
		t.Helper()
		if w := rig.do(id, "DELETE", "/v1/hydration/logs/"+logID.String(), nil); w.Code != 204 {
			t.Fatalf("log delete returned %d", w.Code)
		}
	}
	remove(never, uuid.New())
	var hasRows bool
	if err := rig.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM hydration_logs WHERE user_id=$1)
		OR EXISTS (SELECT FROM hydration_tags WHERE user_id=$1)
		OR EXISTS (SELECT FROM hydration_sync_state WHERE user_id=$1)`, never).Scan(&hasRows); err != nil || hasRows {
		t.Errorf("unknown delete on a dark account left hydration state: %v", err)
	}
	h.cache, h.bus = &insightCache{}, &fakeBus{}
	key := "test-admin-key-0123456789abcdef0123456789"
	admin := httpx.Instrument(h.log, nil, adminRoutes(h, adminOptions{Key: key, Timeout: 30 * time.Second}))
	for _, query := range []string{"?dry_run=1", ""} {
		r := httptest.NewRequest(http.MethodPost, "/v1/admin/users/"+never.String()+"/merge-into/"+target.String()+query, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		admin.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("merge %q after empty erasure got %d, want 200", query, w.Code)
		}
	}
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	currentUnknown, saved := uuid.New(), uuid.New()
	remove(user, currentUnknown)
	body := `{"client_log_id":"` + saved.String() + `","volume_ml":500,"drink_type":"water","logged_at":"2026-12-07T10:00:00Z","timezone":"UTC","source":"manual"}`
	if w := rig.do(user, "POST", "/v1/hydration/logs", body); w.Code != 201 {
		t.Fatalf("log create returned %d", w.Code)
	}
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration}); err != nil {
		t.Fatal(err)
	}
	if err := rig.st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	priorUnknown := uuid.New()
	remove(user, priorUnknown)
	var marks int
	if err := rig.pool.QueryRow(ctx, `SELECT count(*) FROM hydration_logs
		WHERE user_id=$1 AND client_log_id IN ($2,$3) AND deleted_at IS NOT NULL AND unknown_delete`, user, currentUnknown, priorUnknown).Scan(&marks); err != nil || marks != 2 {
		t.Fatalf("eligible unknown deletes left %d markers: %v", marks, err)
	}
	if _, err := rig.pool.Exec(ctx, `INSERT INTO hydration_logs
		(user_id,client_log_id,revision,change_seq,deleted_at,unknown_delete)
		SELECT $1,gen_random_uuid(),1,n,now(),true FROM generate_series(4,1001) n`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, "UPDATE hydration_sync_state SET last_seq=1001 WHERE user_id=$1", user); err != nil {
		t.Fatal(err)
	}
	blocked := uuid.New()
	remove(user, blocked)
	var head int
	if err := rig.pool.QueryRow(ctx, `SELECT last_seq, EXISTS (SELECT FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2)
		FROM hydration_sync_state WHERE user_id=$1`, user, blocked).Scan(&head, &hasRows); err != nil || hasRows || head != 1001 {
		t.Errorf("delete at cap left state or reserved a sequence: %v", err)
	}
	remove(user, saved)
	var erased bool
	if err := rig.pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL AND volume_ml IS NULL AND NOT unknown_delete
		FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2`, user, saved).Scan(&erased); err != nil || !erased {
		t.Errorf("delete at cap failed to erase a saved log: %v", err)
	}
}

func TestHydrationRetentionTickAndCursor(t *testing.T) {
	t.Run("step budget and error", func(t *testing.T) {
		steps := tickSteps{hydrationCleanup: func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if left := time.Until(deadline); !ok || left <= 0 || left > dbStepBudget {
				t.Errorf("hydration retention step deadline = %v", left)
			}
			return errors.New("private database detail")
		}}
		for _, step := range steps.ticks() {
			if step.Name == "hydration retention" {
				if err := step.Run(t.Context()); err == nil || err.Error() != "prune hydration tombstones" {
					t.Errorf("hydration retention step error = %v", err)
				}
				return
			}
		}
		t.Fatal("hydration retention step is missing")
	})
	rig := newHydrationRig(t)
	ctx := t.Context()
	user := rig.account()
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	writeTag := func(tagID uuid.UUID) {
		t.Helper()
		in := model.HydrationTagInput{Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"}
		if _, _, err := rig.st.PutHydrationTag(ctx, user, nil, tagID, in); err != nil {
			t.Fatal(err)
		}
	}
	writeTag(uuid.New())
	before, err := rig.st.HydrationChanges(ctx, user, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	writeTag(uuid.New())
	oldTag, recentTag, restored := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{oldTag, recentTag, restored} {
		writeTag(id)
		if err := rig.st.DeleteHydrationTag(ctx, user, id, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rig.st.RestoreHydrationTag(ctx, user, nil, restored, model.HydrationTagInput{
		Revision: new(2), Name: "Replacement", VolumeML: 750, DrinkType: "tea", DefaultMode: "instant",
	}); err != nil {
		t.Fatal(err)
	}
	oldLog, recentLog := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{oldLog, recentLog} {
		in := model.HydrationLogInput{ClientLogID: id, VolumeML: 500, DrinkType: "water", LoggedAt: time.Now(), Timezone: "UTC", Source: "manual"}
		if _, _, err := rig.st.CreateHydrationLog(ctx, user, nil, in); err != nil {
			t.Fatal(err)
		}
		if err := rig.st.DeleteHydrationLog(ctx, user, id, false); err != nil {
			t.Fatal(err)
		}
	}
	var now time.Time
	if err := rig.pool.QueryRow(ctx, "SELECT statement_timestamp()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, `UPDATE hydration_tags
		SET erased_at=$4::timestamptz-interval '2160 hours' + CASE WHEN tag_id=$2 THEN interval '1 second' ELSE interval '-1 second' END,
		    deleted_at=CASE WHEN deleted_at IS NOT NULL THEN
		        $4::timestamptz-interval '2160 hours' + CASE WHEN tag_id=$2 THEN interval '1 second' ELSE interval '-1 second' END END
		WHERE tag_id IN ($1,$2,$3)`, oldTag, recentTag, restored, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, `UPDATE hydration_logs
		SET deleted_at=$3::timestamptz-interval '2160 hours' + CASE WHEN client_log_id=$2 THEN interval '1 second' ELSE interval '-1 second' END
		WHERE client_log_id IN ($1,$2)`, oldLog, recentLog, now); err != nil {
		t.Fatal(err)
	}
	boundary, err := rig.st.HydrationChanges(ctx, user, "", 6)
	if err != nil || len(boundary.Logs) != 1 || boundary.Logs[0].ClientLogID != oldLog {
		t.Fatalf("read cursor at the last pruned change: %v", err)
	}

	step := tickSteps{hydrationCleanup: func(ctx context.Context) error { return rig.st.PruneHydration(ctx, now) }}
	// Only the retention step: the struct leaves the other steps' functions unset.
	steps := step.ticks()
	retention := steps[:0]
	for _, s := range steps {
		if s.Name == "hydration retention" {
			retention = append(retention, s)
		}
	}
	if len(retention) != 1 {
		t.Fatalf("tick has %d hydration retention steps", len(retention))
	}
	tick, err := localTransport(t).Tick(tickBudget, nil, retention...)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		w := httptest.NewRecorder()
		tick.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/internal/tick", strings.NewReader(tickEnvelope)))
		if w.Code != 204 {
			t.Fatalf("hydration retention tick returned %d", w.Code)
		}
	}
	var tags, logs int
	var cleared bool
	if err := rig.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM hydration_tags WHERE tag_id=$1 AND deleted_at IS NOT NULL AND erased_revision=2),
		(SELECT count(*) FROM hydration_logs WHERE client_log_id=$2 AND deleted_at IS NOT NULL),
		(SELECT erased_at IS NULL AND erased_revision IS NULL FROM hydration_tags WHERE tag_id=$3)`,
		recentTag, recentLog, restored).Scan(&tags, &logs, &cleared); err != nil || tags != 1 || logs != 1 || !cleared {
		t.Fatalf("retention lost recent tombstones or kept expired erasure metadata: %v", err)
	}
	if _, err := rig.st.HydrationTag(ctx, user, oldTag); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired tag is still live: %v", err)
	}
	if w := rig.do(user, "GET", "/v1/hydration/changes?since="+before.NextCursor, nil); w.Code != 409 ||
		!strings.Contains(w.Body.String(), "hydration_sync_reset") {
		t.Fatalf("pre-prune cursor got %d", w.Code)
	}
	afterBoundary, err := rig.st.HydrationChanges(ctx, user, boundary.NextCursor, 1)
	if err != nil || len(afterBoundary.Logs) != 1 || afterBoundary.Logs[0].ClientLogID != recentLog {
		t.Fatalf("cursor at prune boundary: %v", err)
	}
	if _, err := rig.st.HydrationChanges(ctx, user, afterBoundary.NextCursor, 1); err != nil {
		t.Fatalf("cursor after prune boundary: %v", err)
	}
	var seen int
	cursor := ""
	for range 5 {
		page, err := rig.st.HydrationChanges(ctx, user, cursor, 1)
		if err != nil {
			t.Fatalf("page fresh snapshot across prune boundary: %v", err)
		}
		seen += len(page.Tags) + len(page.Logs)
		cursor = page.NextCursor
	}
	if seen != 5 {
		t.Errorf("fresh snapshot served %d retained rows, want 5", seen)
	}
	writeTag(oldTag)
	newTag, err := rig.st.HydrationTag(ctx, user, oldTag)
	if err != nil || newTag.Revision <= 2 {
		t.Fatalf("re-created tag reused a pruned revision: %v", err)
	}
	newLog, _, err := rig.st.CreateHydrationLog(ctx, user, nil, model.HydrationLogInput{
		ClientLogID: oldLog, VolumeML: 500, DrinkType: "water", LoggedAt: time.Now(), Timezone: "UTC", Source: "manual",
	})
	if err != nil || newLog.Revision <= 2 {
		t.Fatalf("re-created log reused a pruned revision: %v", err)
	}
}
