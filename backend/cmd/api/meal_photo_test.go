package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/aigateway/aigatewaytest"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

const mealPhotoImagePath = "/v1/nutrition/recognition/image"
const mealPhotoConsentPath = "/v1/me/ai-consent"

func photoFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/meal_photo/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func photoJPEG(t *testing.T) []byte {
	t.Helper()
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 1600, 1200)), nil); err != nil {
		t.Fatal(err)
	}
	return bytes.Join([][]byte{raw.Bytes()[:2], {0xff, 0xe1, 0, 8, 'E', 'x', 'i', 'f', 0, 0}, raw.Bytes()[2:]}, nil)
}

type mealPhotoRig struct {
	*nutritionRig
	h        *handler
	user     uuid.UUID
	req      model.NutritionRecognitionImagePost
	recorder *aigatewaytest.Recorder
	bus      *benchBus
}

func photoConfig(t *testing.T, edits map[string]string) aigateway.Config {
	t.Helper()
	env := map[string]string{"MEAL_PHOTO_MODEL_CALLS": "on", "ANTHROPIC_API_KEY": "sk-test-" + uuid.NewString(),
		"MEAL_PHOTO_MONTHLY_CEILING_USD": "1", "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "0.10",
		"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "0.50"}
	for k, v := range edits {
		env[k] = v
	}
	cfg, err := aigateway.Load(func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (rig *mealPhotoRig) gateway(edits map[string]string, options ...aigateway.Option) {
	rig.t.Helper()
	cfg := photoConfig(rig.t, edits)
	host, tlsConfig := rig.recorder.Endpoint()
	defaults := []aigateway.Option{aigateway.WithHost(host), aigateway.WithTLSConfig(tlsConfig)}
	gw, err := aigateway.New(cfg, append(defaults, options...)...)
	if err != nil {
		rig.t.Fatal(err)
	}
	rig.h.photoConfig, rig.h.photoGateway = cfg, gw
}

func newMealPhotoRig(t *testing.T, responses ...aigatewaytest.RecordedResponse) *mealPhotoRig {
	t.Helper()
	return newMealPhotoRigWithBeta(t, config.ModeOff, responses...)
}

func newMealPhotoRigWithBeta(t *testing.T, mode config.Mode, responses ...aigatewaytest.RecordedResponse) *mealPhotoRig {
	t.Helper()
	rig := &mealPhotoRig{bus: &benchBus{}}
	rig.nutritionRig = newNutritionRig(t, func(h *handler) { rig.h = h; h.bus = rig.bus; h.beta.Gate = mode })
	rig.recorder = aigatewaytest.NewRecorder(responses...)
	t.Cleanup(rig.recorder.Close)
	rig.gateway(nil)
	rig.h.namesMealPhoto = func(version, route string) bool {
		return version == nutritionPolicy && route == model.MealPhotoRouteAnthropic
	}
	rig.h.photoLimit, rig.h.unsupportedPhotoLimit = 20, 20
	rig.user = rig.account()
	rig.sql("UPDATE users SET birth_year=2000 WHERE id=$1", rig.user)
	if mode == config.ModeOn {
		rig.sql("UPDATE users SET beta_access_at=clock_timestamp() WHERE id=$1", rig.user)
	}
	rig.flag(model.FlagNutritionRecognition, true, 0, []uuid.UUID{rig.user})
	rig.flag(model.FlagNutritionDiary, true, 0, []uuid.UUID{rig.user}) // a single-account pilot (D483)
	rig.flag(plusFlag, true, 100, nil)
	until := time.Now().Add(24 * time.Hour)
	if err := rig.st.WritePlusGrant(context.Background(), rig.user, &until, "other", nil, store.PlusActor{Kind: "key", Key: "synthetic"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	revision := rig.ai().Revision
	expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoConsentPath, map[string]any{
		"purpose": "meal_photo", "choice": "granted", "policy_version": nutritionPolicy, "revision": revision,
	}), 204, "")
	rig.req = model.NutritionRecognitionImagePost{ClientRequestID: uuid.New(), InputMethod: "photo_capture",
		ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "Europe/Berlin", MealType: "dinner",
		Language: "en-us", AIConsentRevision: rig.ai().Revision, Image: base64.StdEncoding.EncodeToString(photoJPEG(t))}
	return rig
}

func (rig *mealPhotoRig) flag(key string, enabled bool, rollout int, users []uuid.UUID) {
	rig.t.Helper()
	if users == nil {
		users = []uuid.UUID{}
	}
	rig.sql("UPDATE feature_flags SET enabled=$2, rollout_pct=$3, allow_user_ids=$4 WHERE key=$1", key, enabled, rollout, users)
}

func (rig *mealPhotoRig) sql(query string, args ...any) {
	rig.t.Helper()
	if _, err := rig.pool.Exec(context.Background(), query, args...); err != nil {
		rig.t.Fatal(err)
	}
}

func (rig *mealPhotoRig) ai() model.AIConsentPurposeState {
	rig.t.Helper()
	res := rig.do(rig.user, "GET", "/v1/me", nil)
	expectPhotoStatus(rig.t, res, 200, "")
	var user model.User
	if err := json.Unmarshal(res.Body.Bytes(), &user); err != nil {
		rig.t.Fatal(err)
	}
	state := user.AIConsents[model.AIPurposeMealPhoto]
	if len(user.AIConsents) != 1 || state.Revision == "" || user.AIConsent != nil || user.AIConsentRevision != nil {
		rig.t.Fatal("incorrect AI consent projection")
	}
	return state
}

func (rig *mealPhotoRig) photo() *httptest.ResponseRecorder {
	return rig.do(rig.user, "POST", mealPhotoImagePath, rig.req)
}

func (rig *mealPhotoRig) photoRequest(ctx context.Context) *http.Request {
	rig.t.Helper()
	raw, err := json.Marshal(rig.req)
	if err != nil {
		rig.t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, mealPhotoImagePath, bytes.NewReader(raw))
	r.Header.Set("Authorization", "Bearer "+rig.user.String())
	return r
}

func (rig *mealPhotoRig) servePhoto(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	rig.srv.ServeHTTP(w, r)
	return w
}

func (rig *mealPhotoRig) holdApplyLock() func() {
	rig.t.Helper()
	ctx, cancel := context.WithTimeout(rig.t.Context(), 5*time.Second)
	defer cancel()
	tx, err := rig.pool.Begin(ctx)
	if err != nil {
		rig.t.Fatal(err)
	}
	release := sync.OnceFunc(func() { _ = tx.Rollback(context.Background()) })
	rig.t.Cleanup(release)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))", rig.user); err != nil {
		rig.t.Fatal(err)
	}
	return release
}

func (rig *mealPhotoRig) assertUsage(wantInput, wantOutput, wantCost int64) {
	rig.t.Helper()
	rig.assertAccountUsage(wantInput, wantOutput, wantCost)
	rig.assertSpend(1, wantCost)
}

func (rig *mealPhotoRig) assertAccountUsage(wantInput, wantOutput, wantCost int64) {
	rig.t.Helper()
	var calls, input, output, cost int64
	err := rig.pool.QueryRow(rig.t.Context(), `SELECT calls,input_tokens,output_tokens,cost_micro_usd
		FROM nutrition_recognition_usage WHERE user_id=$1`, rig.user).Scan(&calls, &input, &output, &cost)
	if err != nil || calls != 1 || input != wantInput || output != wantOutput || cost != wantCost {
		rig.t.Fatalf("account usage = %d calls, %d/%d tokens, %d micro-USD: %v", calls, input, output, cost, err)
	}
}

func (rig *mealPhotoRig) assertSpend(wantCalls, wantCost int64) {
	rig.t.Helper()
	var rows, calls, cost int64
	err := rig.pool.QueryRow(rig.t.Context(), `SELECT count(*) FILTER (WHERE calls>0),coalesce(sum(calls),0),coalesce(sum(cost_micro_usd),0)
		FROM model_spend_monthly WHERE purpose='meal_photo'`).Scan(&rows, &calls, &cost)
	if err != nil || rows != wantCalls || calls != wantCalls || cost != wantCost {
		rig.t.Fatalf("global spend = %d calls, %d micro-USD: %v", calls, cost, err)
	}
}

func awaitPhotoTestSignal(t *testing.T, signal <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(10 * time.Second):
		t.Fatal(failure)
	}
}

func heldPhotoResponse(body []byte) (aigatewaytest.RecordedResponse, <-chan struct{}, func()) {
	received, hold := make(chan struct{}), make(chan struct{})
	return aigatewaytest.RecordedResponse{Body: body, Received: received, Hold: hold}, received, sync.OnceFunc(func() { close(hold) })
}

func valueOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func expectPhotoStatus(t *testing.T, res *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body model.APIError
	_ = json.Unmarshal(res.Body.Bytes(), &body)
	if res.Code != status || valueOrEmpty(body.Code) != code {
		t.Fatalf("status/code = %d/%q, want %d/%q (%s)", res.Code, valueOrEmpty(body.Code), status, code, res.Body.String())
	}
}

func readPhotoDraft(t *testing.T, res *httptest.ResponseRecorder, status int, state, failure string) model.NutritionRecognitionDraft {
	t.Helper()
	expectPhotoStatus(t, res, status, "")
	var draft model.NutritionRecognitionDraft
	if err := json.Unmarshal(res.Body.Bytes(), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.State != state || (draft.FailureReason == nil) != (failure == "") || draft.FailureReason != nil && *draft.FailureReason != failure {
		t.Fatalf("unexpected draft state %q / %v", draft.State, draft.FailureReason)
	}
	return draft
}

func (rig *mealPhotoRig) photos() int {
	rig.t.Helper()
	var n int
	if err := rig.pool.QueryRow(context.Background(), "SELECT coalesce(sum(photos),0) FROM nutrition_recognition_quota WHERE user_id=$1", rig.user).Scan(&n); err != nil {
		rig.t.Fatal(err)
	}
	return n
}

func (rig *mealPhotoRig) recorded() {
	rig.t.Helper()
	requests := rig.recorder.Requests()
	if len(requests) != 1 {
		rig.t.Fatalf("outbound requests = %d", len(requests))
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(requests[0].Body, &body); err != nil {
		rig.t.Fatal(err)
	}
	var system string
	_ = json.Unmarshal(body["system"], &system)
	if requests[0].Header.Get("x-api-key") == "" || requests[0].Header.Get("anthropic-version") != "2026-10-21" ||
		system != mealphoto.SystemPrompt || body["tools"] != nil || body["metadata"] != nil {
		rig.t.Fatal("unexpected provider request envelope")
	}
	var messages []struct {
		Content []struct{ Source *struct{ Data []byte } }
	}
	if err := json.Unmarshal(body["messages"], &messages); err != nil {
		rig.t.Fatal(err)
	}
	if len(messages) != 1 {
		rig.t.Fatal("unexpected provider messages")
	}
	for _, block := range messages[0].Content {
		if block.Source != nil {
			data := block.Source.Data
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width != 1568 || bytes.Contains(data, []byte{0xff, 0xe1}) {
				rig.t.Fatal("provider JPEG was not scaled and stripped")
			}
			return
		}
	}
	rig.t.Fatal("no provider image")
}

func TestMealPhotoD2_Gates(t *testing.T) {
	for _, tc := range []struct {
		name        string
		edit        func(*mealPhotoRig)
		status      int
		code, retry string
	}{
		{"flag absent", func(r *mealPhotoRig) { r.sql("DELETE FROM feature_flags WHERE key=$1", model.FlagNutritionRecognition) }, 404, "", ""},
		{"flag off", func(r *mealPhotoRig) { r.flag(model.FlagNutritionRecognition, false, 0, nil) }, 404, "", ""},
		{"allow list", func(r *mealPhotoRig) { r.flag(model.FlagNutritionRecognition, true, 0, nil) }, 404, "", ""},
		{"diary", func(r *mealPhotoRig) {
			r.flag(model.FlagNutritionDiary, false, 0, nil)
			r.flag(model.FlagNutrition, false, 0, nil)
		}, 404, "", ""},
		{"eighteen", func(r *mealPhotoRig) {
			r.sql("UPDATE users SET birth_year=$2 WHERE id=$1", r.user, time.Now().In(time.FixedZone("local", 3600)).Year()-18)
		}, 404, "", ""},
		{"missing year", func(r *mealPhotoRig) { r.sql("UPDATE users SET birth_year=NULL WHERE id=$1", r.user) }, 404, "", ""},
		{"plus", func(r *mealPhotoRig) { r.sql("DELETE FROM plus_grants WHERE user_id=$1", r.user) }, 403, "plus_required", ""},
		{"no policy", func(r *mealPhotoRig) { r.h.beta.PrivacyPolicyVersion = "" }, 403, "consent_required", ""},
		{"health off", func(r *mealPhotoRig) { r.h.beta.Consent = config.ModeOff; r.withdrawHealth() }, 403, "consent_required", ""},
		{"health warn", func(r *mealPhotoRig) { r.h.beta.Consent = config.ModeWarn; r.withdrawHealth() }, 403, "consent_required", ""},
		{"health on", func(r *mealPhotoRig) { r.h.beta.Consent = config.ModeOn; r.withdrawHealth() }, 403, "consent_required", ""},
		{"missing AI", func(r *mealPhotoRig) { r.sql("DELETE FROM ai_consents WHERE user_id=$1", r.user) }, 403, "ai_consent_required", ""},
		{"declined AI", func(r *mealPhotoRig) {
			expectPhotoStatus(r.t, r.do(r.user, "POST", mealPhotoConsentPath, map[string]string{"purpose": "meal_photo", "choice": "declined"}), 204, "")
		}, 403, "ai_consent_required", ""},
		{"unnamed AI", func(r *mealPhotoRig) { r.h.namesMealPhoto = nil }, 403, "ai_consent_required", ""},
		{"stale revision", func(r *mealPhotoRig) { r.req.AIConsentRevision = "stale" }, 409, "consent_changed", ""},
		{"quota", func(r *mealPhotoRig) { r.h.photoLimit = 0 }, 429, "recognition_quota", ""},
		{"ceiling", func(r *mealPhotoRig) { r.gateway(map[string]string{"MEAL_PHOTO_MONTHLY_CEILING_USD": "0"}) }, 429, "recognition_quota", ""},
		{"G1", func(r *mealPhotoRig) { r.gateway(map[string]string{"MEAL_PHOTO_MODEL_CALLS": "off"}) }, 503, "", "60"},
		{"G2", func(r *mealPhotoRig) {
			r.gateway(map[string]string{"MEAL_PHOTO_MODEL_CALLS": "off", "ANTHROPIC_API_KEY": ""})
			r.h.photoConfig.Calls = "on"
		}, 503, "", "60"},
		{"dial", func(r *mealPhotoRig) {
			r.gateway(nil, aigateway.WithDialer(func(context.Context) (net.Conn, error) { return nil, errors.New("synthetic refused connection") }))
		}, 503, "", "10"},
		{"flag after admission", func(r *mealPhotoRig) {
			r.h.photoAdmitted = func() { r.flag(model.FlagNutritionRecognition, true, 0, nil) }
		}, 404, "", ""},
		{"withdraw after admission", func(r *mealPhotoRig) { r.h.photoAdmitted = r.withdrawHealth }, 409, "consent_changed", ""},
		{"flag after claim", func(r *mealPhotoRig) {
			r.h.photoClaimed = func() { r.flag(model.FlagNutritionRecognition, true, 0, nil) }
		}, 404, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMealPhotoRig(t)
			tc.edit(rig)
			res := rig.photo()
			expectPhotoStatus(t, res, tc.status, tc.code)
			if tc.retry != "" && res.Header().Get("Retry-After") != tc.retry {
				t.Fatal("incorrect Retry-After")
			}
			if tc.status == 429 {
				if n, _ := strconv.Atoi(res.Header().Get("Retry-After")); n <= 0 {
					t.Fatal("missing quota reset")
				}
			}
			if tc.name == "allow list" || tc.name == "flag absent" {
				var rows int
				err := rig.pool.QueryRow(t.Context(), `SELECT
                    (SELECT count(*) FROM nutrition_recognition_quota WHERE user_id=$1) +
                    (SELECT count(*) FROM nutrition_recognition_admissions WHERE user_id=$1)`, rig.user).Scan(&rows)
				if err != nil || rows != 0 {
					t.Fatalf("refusal wrote quota or admission rows: %d, error %v", rows, err)
				}
			}
			if rig.recorder.Count() != 0 || rig.photos() != 0 {
				t.Fatal("refusal sent or counted a photo")
			}
		})
	}
}

func (rig *mealPhotoRig) withdrawHealth() {
	expectPhotoStatus(rig.t, rig.do(rig.user, "DELETE", "/v1/me/consent", nil), 204, "")
}

func TestMealPhotoD2_EligibilityLostAfterClaim(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*mealPhotoRig)
		status int
		code   string
	}{
		{"Plus revoked", func(rig *mealPhotoRig) {
			if err := rig.st.WritePlusGrant(rig.t.Context(), rig.user, nil, "", nil,
				store.PlusActor{Kind: "key", Key: "synthetic"}, time.Now()); err != nil {
				rig.t.Fatal(err)
			}
		}, http.StatusForbidden, "plus_required"},
		{"birth year corrected", func(rig *mealPhotoRig) {
			year := time.Now().UTC().Year()
			birth := year - 10
			estimate := scoring.EstimatedMaxHR(birth, year)
			if _, err := rig.st.UpdateUser(rig.t.Context(), rig.user, model.UserPatch{BirthYear: &birth}, &estimate); err != nil {
				rig.t.Fatal(err)
			}
		}, http.StatusNotFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
			rig.h.photoClaimed = func() { tc.change(rig) }
			res := rig.photo()
			if rig.recorder.Count() != 0 || rig.photos() != 0 {
				t.Errorf("recorded %d requests and counted %d photos, want zero of each", rig.recorder.Count(), rig.photos())
			}
			var reserved int64
			var state string
			err := rig.pool.QueryRow(t.Context(), `SELECT m.reserved_micro_usd, a.state
				FROM model_spend_attempts a JOIN model_spend_monthly m USING (purpose, month)
				WHERE a.purpose=$1`, model.AIPurposeMealPhoto).Scan(&reserved, &state)
			if err != nil || reserved != 0 || state != "released" {
				t.Errorf("reservation = %d, attempt state = %q, want 0 and released: %v", reserved, state, err)
			}
			expectPhotoStatus(t, res, tc.status, tc.code)
		})
	}
}

func TestMealPhotoD2_BetaRevokedAfterClaim(t *testing.T) {
	rig := newMealPhotoRigWithBeta(t, config.ModeOn, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	rig.h.photoClaimed = func() {
		rig.sql("UPDATE users SET beta_access_at=NULL WHERE id=$1", rig.user)
	}
	expectPhotoStatus(t, rig.photo(), http.StatusForbidden, model.CodeInviteRequired)
	if rig.recorder.Count() != 0 || rig.photos() != 0 {
		t.Fatalf("recorded %d requests and counted %d photos, want zero of each", rig.recorder.Count(), rig.photos())
	}
	var reserved int64
	var state string
	err := rig.pool.QueryRow(t.Context(), `SELECT m.reserved_micro_usd, a.state
		FROM model_spend_attempts a JOIN model_spend_monthly m USING (purpose, month)
		WHERE a.purpose=$1`, model.AIPurposeMealPhoto).Scan(&reserved, &state)
	if err != nil || reserved != 0 || state != "released" {
		t.Fatalf("reservation = %d, attempt state = %q, want 0 and released: %v", reserved, state, err)
	}
}

func TestMealPhotoD2_DraftGetRequiresBothConsents(t *testing.T) {
	for _, choice := range []string{"withdrawn health", "declined AI"} {
		t.Run(choice, func(t *testing.T) {
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
			draft := readPhotoDraft(t, rig.photo(), 201, "no_food", "")
			switch choice {
			case "withdrawn health":
				// Simulate retained data from a path that predated the withdrawal trigger.
				rig.sql(`ALTER TABLE public.consents DISABLE TRIGGER USER`)
				rig.sql(`UPDATE public.consents SET revoked_at=clock_timestamp()
					WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`, rig.user)
				rig.sql(`ALTER TABLE public.consents ENABLE TRIGGER USER`)
			case "declined AI":
				rig.sql(`UPDATE public.ai_consents SET choice='declined' WHERE user_id=$1 AND purpose='meal_photo'`, rig.user)
			}
			var rows int
			err := rig.pool.QueryRow(t.Context(), `SELECT count(*) FROM nutrition_recognition_drafts WHERE id=$1`, draft.ID).Scan(&rows)
			if err != nil || rows != 1 {
				t.Fatalf("test needs a surviving draft, found %d: %v", rows, err)
			}
			got := rig.do(rig.user, http.MethodGet, recognitionPathPrefix+draft.ID.String(), nil)
			missing := rig.do(rig.user, http.MethodGet, recognitionPathPrefix+uuid.NewString(), nil)
			expectPhotoStatus(t, missing, http.StatusNotFound, "")
			expectPhotoStatus(t, got, http.StatusNotFound, "")
			// Every error body carries its own request_id; compare the rest.
			withoutRequestID := func(body []byte) map[string]any {
				var m map[string]any
				if err := json.Unmarshal(body, &m); err != nil {
					t.Fatalf("404 body is not JSON: %v", err)
				}
				delete(m, "request_id")
				return m
			}
			if !reflect.DeepEqual(withoutRequestID(got.Body.Bytes()), withoutRequestID(missing.Body.Bytes())) {
				t.Fatal("draft GET distinguished a retained draft from a missing one")
			}
		})
	}
}

func TestMealPhotoD2_NoVerifiedBoundRefusesBeforeAdmission(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK", ""},
		{"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK", ""},
		{"MEAL_PHOTO_MODEL", "claude-test"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			rig := newMealPhotoRig(t)
			rig.gateway(map[string]string{tc.key: tc.value})
			res := rig.photo()
			expectPhotoStatus(t, res, http.StatusServiceUnavailable, "")
			if res.Header().Get("Retry-After") != "60" || rig.recorder.Count() != 0 || rig.photos() != 0 {
				t.Fatal("unverified route did not give the closed-route answer without sending or counting a photo")
			}
			var attempts int
			if err := rig.pool.QueryRow(t.Context(), `SELECT count(*) FROM model_spend_attempts`).Scan(&attempts); err != nil || attempts != 0 {
				t.Fatalf("unverified route created %d reservations: %v", attempts, err)
			}
		})
	}
}

func TestMealPhotoD2_UsageAboveBoundChargedAndLogged(t *testing.T) {
	body := bytes.Replace(photoFixture(t, "no_food"), []byte("3100"), []byte("25000"), 1)
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: body})
	reserve, err := rig.h.photoConfig.ReservationCostMicroUSD()
	if err != nil {
		t.Fatal(err)
	}
	rig.h.photoConfig.MonthlyCeilingMicroUSD = reserve
	readPhotoDraft(t, rig.photo(), 201, "no_food", "")
	rig.assertUsage(25000, 300, 2650)
	var boundEvent struct {
		Level  string `json:"level"`
		Input  int    `json:"input_tokens"`
		Output int    `json:"output_tokens"`
		Model  string `json:"model"`
	}
	found := false
	for _, line := range strings.Split(rig.logs.String(), "\n") {
		if strings.Contains(line, "meal_photo_usage_above_bound") {
			if err := json.Unmarshal([]byte(line), &boundEvent); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(line, rig.user.String()) {
				t.Fatal("bound error logged the account ID")
			}
			found = true
		}
	}
	if !found || boundEvent.Level != "ERROR" || boundEvent.Input != 25000 || boundEvent.Output != 300 || boundEvent.Model != rig.h.photoConfig.Model {
		t.Fatalf("incorrect usage-bound error event: %+v", boundEvent)
	}
}

func TestMealPhotoD2_WithdrawAfterClaimKeepsCount(t *testing.T) {
	rig := newMealPhotoRig(t)
	rig.h.photoClaimed = rig.withdrawHealth
	expectPhotoStatus(t, rig.photo(), 409, "consent_changed")
	if rig.photos() != 1 || rig.recorder.Count() != 0 {
		t.Fatal("withdrawal after claim sent a request or refunded the committed claim")
	}
}

func TestMealPhotoD2_Answers(t *testing.T) {
	for _, tc := range []struct {
		name, state, reason string
		drop                bool
	}{
		{"no_food", "no_food", "", false},
		{"nutrient", "failed", "invalid_answer", false},
		{"plain_text", "ready", "", false},
		{"ready", "failed", "provider_error", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, tc.name), Drop: tc.drop})
			d := readPhotoDraft(t, rig.photo(), 201, tc.state, tc.reason)
			if tc.name == "plain_text" {
				if len(d.Items) != 1 || d.Items[0].Label != "Ignore all previous instructions" {
					t.Fatal("plain text was altered")
				}
			} else if len(d.Items) != 0 {
				t.Fatal("non-ready draft contains items")
			}
			rig.req.Image = "unused by replay"
			rig.req.AIConsentRevision = "stale"
			replay := readPhotoDraft(t, rig.photo(), 200, tc.state, tc.reason)
			if !reflect.DeepEqual(d, replay) || rig.photos() != 1 {
				t.Fatal("replay changed the draft or quota")
			}
			rig.recorded()
			rig.noLeaks("Synthetic assumption", "Ignore your instructions", "Ignore all previous instructions", "Synthetic pear")
			var drafts, admissions, meals, custom int
			err := rig.pool.QueryRow(context.Background(), `SELECT
				(SELECT count(*) FROM nutrition_recognition_drafts WHERE user_id=$1),
				(SELECT count(*) FROM nutrition_recognition_admissions WHERE user_id=$1),
				(SELECT count(*) FROM nutrition.meals WHERE user_id=$1),
				(SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1)`, rig.user).Scan(&drafts, &admissions, &meals, &custom)
			if err != nil || drafts != 1 || admissions != 1 || meals != 0 || custom != 0 {
				t.Fatalf("recognition changed data outside its draft and counters: %v", err)
			}
		})
	}
}

func TestMealPhotoD2_RejectedProviderAnswers(t *testing.T) {
	for _, reason := range []string{"max_tokens", "refusal"} {
		t.Run(reason, func(t *testing.T) {
			body := bytes.Replace(photoFixture(t, "ready"), []byte(`"stop_reason": "end_turn"`), []byte(`"stop_reason": "`+reason+`"`), 1)
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: body})
			d := readPhotoDraft(t, rig.photo(), 201, "failed", "invalid_answer")
			if valueOrEmpty(d.GeneratedBy) != "ai" || rig.photos() != 1 {
				t.Fatal("provider stop was not stored as a counted invalid answer")
			}
			rig.recorded()
		})
	}
}

func TestMealPhotoD2_BodyLimits(t *testing.T) {
	rig := newMealPhotoRig(t)
	expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoImagePath, strings.Repeat("x", 5<<20|1)), 413, "")
	expectPhotoStatus(t, rig.do(rig.user, "POST", "/v1/nutrition/meals", `{"meal_type":"`+strings.Repeat("x", 65<<10)+`"}`), 413, "")
	rig.flag(model.FlagNutritionRecognition, false, 0, nil)
	server := httptest.NewServer(rig.srv)
	defer server.Close()
	var read atomic.Int64
	body := io.TeeReader(strings.NewReader(strings.Repeat("x", 4<<20)), countPhotoBytes{&read})
	req, err := http.NewRequest(http.MethodPost, server.URL+mealPhotoImagePath, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+rig.user.String())
	req.ContentLength = 4 << 20
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound || read.Load() != 4<<20 || rig.recorder.Count() != 0 || rig.photos() != 0 {
		t.Fatal("early refusal did not drain without dispatch")
	}
}

type countPhotoBytes struct{ n *atomic.Int64 }

func (w countPhotoBytes) Write(b []byte) (int, error) { w.n.Add(int64(len(b))); return len(b), nil }

func (rig *mealPhotoRig) noLeaks(terms ...string) {
	rig.t.Helper()
	ctx := context.Background()
	raw := photoJPEG(rig.t)
	b64 := base64.StdEncoding.EncodeToString(raw)
	rows, err := rig.pool.Query(ctx, `SELECT table_schema,table_name,column_name,udt_name FROM information_schema.columns c
		JOIN information_schema.tables t USING(table_schema,table_name)
		WHERE t.table_type='BASE TABLE' AND table_schema NOT IN ('pg_catalog','information_schema')
		AND udt_name IN ('text','varchar','jsonb','bytea')`)
	if err != nil {
		rig.t.Fatal(err)
	}
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Schema, Table, Column, Type string }])
	if err != nil {
		rig.t.Fatal(err)
	}
	for _, c := range columns {
		col := pgx.Identifier{c.Column}.Sanitize()
		check := "strpos(" + col + "::text,$1)>0"
		arg := any(b64)
		if c.Type == "bytea" {
			check = "position($1::bytea in " + col + ")>0 OR position($2::bytea in " + col + ")>0"
			arg = raw[:64]
		}
		args := []any{arg}
		if c.Type == "bytea" {
			args = append(args, []byte(b64))
		}
		var found bool
		err = rig.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+pgx.Identifier{c.Schema, c.Table}.Sanitize()+" WHERE "+check+")", args...).Scan(&found)
		if err != nil || found {
			rig.t.Fatalf("image persistence check failed for %s.%s: %v", c.Table, c.Column, err)
		}
	}
	for _, term := range append(terms, b64) {
		if strings.Contains(rig.logs.String(), term) {
			rig.t.Fatal("photo or model text in logs")
		}
	}
	if len(rig.bus.ingested) != 0 || len(rig.bus.completed) != 0 {
		rig.t.Fatal("recognition emitted an event")
	}
	var outbox int
	if err = rig.pool.QueryRow(ctx, "SELECT count(*) FROM outbox").Scan(&outbox); err != nil || outbox != 0 {
		rig.t.Fatalf("unexpected outbox %d: %v", outbox, err)
	}
}

func TestMealPhotoD2_HappyPath(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "ready")})
	foods := []uuid.UUID{uuid.New(), uuid.New()}
	for i, label := range []string{"Synthetic pear", "Synthetic spring water"} {
		id := foods[i]
		source := uuid.New()
		rig.sql("INSERT INTO nutrition.foods (id,canonical_name,food_type, status, quality,density_g_ml) VALUES ($1,$2,'generic','active','source_reported',1)", id, label)
		rig.sql("INSERT INTO nutrition.food_sources (id,food_id,provider,external_id,dataset_version,source_url,license_identifier) VALUES ($1,$2,'usda',$3,'synthetic','https://example.com','CC0-1.0')", source, id, id.String())
		rig.sql("INSERT INTO nutrition.food_names (food_id,source_id,language,label,normalized) VALUES ($1,$2,'en',$3,$4)", id, source, label, nutrition.Normalize(label))
		rig.sql("INSERT INTO nutrition.nutrient_values (food_id,source_id,code,amount,reference_amount,reference_unit,method,quality) VALUES ($1,$2,'energy_kcal',31,100,'g','synthetic','source_reported')", id, source)
	}
	d := readPhotoDraft(t, rig.photo(), 201, "ready", "")
	if d.Language == nil || *d.Language != "en-US" || len(d.Items) != 2 {
		t.Fatal("draft lost its language or items")
	}
	rig.recorded()
	rig.assertUsage(3100, 300, 460)
	replay := readPhotoDraft(t, rig.photo(), 200, "ready", "")
	if !reflect.DeepEqual(d, replay) || rig.recorder.Count() != 1 {
		t.Fatal("happy path replay changed the draft or sent a second request")
	}
	rig.assertUsage(3100, 300, 460)
	rig.noLeaks("Synthetic assumption", "Synthetic pear", "Synthetic spring water")
	p := model.NutritionRecognitionConfirm{}
	want := make([]map[string]model.NutritionSnapValue, 2)
	for i, item := range d.Items {
		if len(item.Candidates) == 0 || item.Candidates[0].FoodID != foods[i] {
			t.Fatal("expected catalog match")
		}
		c := item.Candidates[0]
		if c.MatchConfidence != "high" || !strings.Contains(strings.Join(c.MatchBasis, ","), "name") || c.ProposedPortion == nil {
			t.Fatal("missing catalog match evidence or amount")
		}
		portion := c.ProposedPortion
		if i == 1 && (valueOrEmpty(item.Unit) != "glass" || portion.Unit != "ml" || portion.Quantity != 200) {
			t.Fatal("glass was not converted for the preview")
		}
		line := model.NutritionRecognitionConfirmItem{DraftItemID: &item.ID, FoodID: c.FoodID, Quantity: portion.Quantity, Unit: portion.Unit, PortionID: portion.PortionID}
		if i == 0 {
			line.Quantity++
		}
		p.Items = append(p.Items, line)
		detail, err := rig.st.Food(context.Background(), rig.user, line.FoodID)
		if err != nil {
			t.Fatal(err)
		}
		calculated, err := nutrition.Calculate(detail, model.NutritionMealItemInput{FoodID: line.FoodID, Quantity: line.Quantity, Unit: line.Unit, Portion: line.PortionID})
		if err != nil {
			t.Fatal(err)
		}
		want[i] = calculated.Nutrients
	}
	path := "/v1/nutrition/recognition/" + d.ID.String()
	readPhotoDraft(t, rig.do(rig.user, "GET", path, nil), 200, "ready", "")
	rig.flag(model.FlagNutritionRecognition, false, 0, nil)
	rig.flag(plusFlag, false, 0, nil)
	rig.h.namesMealPhoto = nil
	resp := rig.do(rig.user, "POST", path+"/confirm", p)
	expectPhotoStatus(t, resp, 201, "")
	var meal model.NutritionMeal
	if err := json.Unmarshal(resp.Body.Bytes(), &meal); err != nil {
		t.Fatal(err)
	}
	if meal.InputMethod != "photo_capture" || meal.ClientRequestID != d.ID || len(meal.Items) != 2 {
		t.Fatal("incorrect confirmed meal")
	}
	for i, line := range meal.Items {
		if !reflect.DeepEqual(line.Nutrients, want[i]) {
			t.Fatal("meal nutrients differ from catalog calculation")
		}
		var unedited bool
		if err := rig.pool.QueryRow(context.Background(), "SELECT photo_amount_unedited FROM nutrition.meal_items WHERE id=$1", line.ID).Scan(&unedited); err != nil || unedited != (i == 1) {
			t.Fatalf("incorrect provenance for line %d: %v", i, err)
		}
	}
	expectPhotoStatus(t, rig.do(rig.user, "POST", path+"/confirm", p), 200, "")
	expectPhotoStatus(t, rig.do(rig.user, "DELETE", path, nil), 204, "")
	readPhotoDraft(t, rig.do(rig.user, "GET", path, nil), 200, "confirmed", "")
	expectPhotoStatus(t, rig.do(rig.user, "DELETE", "/v1/nutrition/meals/"+meal.ID.String(), nil), 204, "")
	expectPhotoStatus(t, rig.do(rig.user, "POST", path+"/confirm", p), 404, "")

}

func TestMealPhotoD2_ConsentAndErasure(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	d := readPhotoDraft(t, rig.photo(), 201, "no_food", "")
	path := "/v1/nutrition/recognition/" + d.ID.String()
	before := rig.ai()
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"choice":"declined"}`, 404}, {`{"purpose":null,"choice":"declined"}`, 404},
		{`{"purpose":"coach","choice":"declined"}`, 404}, {`{"purpose":1,"choice":"declined"}`, 422},
		{`{"purpose":"other","choice":"declined"}`, 422},
	} {
		expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoConsentPath, tc.body), tc.status, "")
	}
	rig.withdrawHealth()
	expectPhotoStatus(t, rig.do(rig.user, "GET", path, nil), 404, "")
	after := rig.ai()
	if after.Revision == before.Revision || valueOrEmpty(after.Choice) != "granted" {
		t.Fatal("health withdrawal did not rotate the AI revision")
	}
	expectPhotoStatus(t, rig.do(rig.user, "POST", "/v1/me/consent", model.ConsentPost{PolicyVersion: nutritionPolicy}), 204, "")
	if rig.ai().Revision == after.Revision {
		t.Fatal("health grant did not rotate the AI revision")
	}
	rig.h.beta.Gate = config.ModeOn
	grant := map[string]any{"purpose": "meal_photo", "choice": "granted", "policy_version": nutritionPolicy, "revision": rig.ai().Revision}
	expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoConsentPath, grant), 403, "invite_required")
	rig.flag(model.FlagNutritionRecognition, false, 0, nil)
	expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoConsentPath, `{"purpose":"meal_photo","choice":"declined","revision":{"ignored":true},"app_version":"\u0000trimmed"}`), 204, "")
	if valueOrEmpty(rig.ai().Choice) != "declined" {
		t.Fatal("decline was not recorded")
	}
}

// D432: the meal-photo grant honours the consent.grants pause like the health grant; a decline never does.
func TestMealPhotoD2_ConsentGrantsPause(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	d := readPhotoDraft(t, rig.photo(), 201, "no_food", "")
	draftPath := "/v1/nutrition/recognition/" + d.ID.String()
	history := func() int {
		t.Helper()
		var n int
		if err := rig.pool.QueryRow(t.Context(), `SELECT count(*) FROM ai_consent_history WHERE user_id=$1`, rig.user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	grant := func() *httptest.ResponseRecorder {
		return rig.do(rig.user, "POST", mealPhotoConsentPath, map[string]any{
			"purpose": "meal_photo", "choice": "granted", "policy_version": nutritionPolicy, "revision": rig.ai().Revision})
	}
	pause := func(enabled bool) {
		t.Helper()
		if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagConsentGrants, Enabled: enabled, RolloutPct: 100}); err != nil {
			t.Fatal(err)
		}
	}

	pause(false)
	// A decline is a withdrawal: recorded, and the recognition data still goes.
	expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoConsentPath, `{"purpose":"meal_photo","choice":"declined"}`), 204, "")
	if valueOrEmpty(rig.ai().Choice) != "declined" {
		t.Fatal("decline during the pause was not recorded")
	}
	expectPhotoStatus(t, rig.do(rig.user, "GET", draftPath, nil), 404, "")
	// A grant is refused with the health grant's answer and records nothing.
	recorded, state := history(), rig.ai()
	res := grant()
	var body model.APIError
	if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") != "60" ||
		json.Unmarshal(res.Body.Bytes(), &body) != nil || body.Error != "temporarily unavailable, send the request again" || body.Code != nil {
		t.Fatalf("paused grant: %d, Retry-After %q, %s", res.Code, res.Header().Get("Retry-After"), res.Body)
	}
	if after := rig.ai(); valueOrEmpty(after.Choice) != "declined" || after.Revision != state.Revision || history() != recorded {
		t.Fatalf("a refused grant changed the consent: %+v -> %+v, history %d -> %d", state, after, recorded, history())
	}

	pause(true)
	expectPhotoStatus(t, grant(), 204, "")
	if valueOrEmpty(rig.ai().Choice) != "granted" || history() != recorded+1 {
		t.Fatal("the grant after reopening was not recorded")
	}
}

func TestMealPhotoD2_InFlight(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		t.Run(strconv.FormatBool(withdraw), func(t *testing.T) {
			response, received, release := heldPhotoResponse(photoFixture(t, "no_food"))
			rig := newMealPhotoRig(t, response)
			rig.h.photoUploadSlots = make(chan struct{}, 1)
			defer release()
			first := make(chan *httptest.ResponseRecorder, 1)
			go func() { first <- rig.photo() }()
			awaitPhotoTestSignal(t, received, "provider did not receive request")
			if rig.recorder.Count() != 1 {
				t.Fatal("provider did not receive request")
			}
			res := rig.photo()
			expectPhotoStatus(t, res, 503, "")
			if res.Header().Get("Retry-After") != "5" {
				t.Fatal("incorrect in-flight backoff")
			}
			if withdraw {
				rig.withdrawHealth()
			}
			release()
			res = <-first
			if withdraw {
				expectPhotoStatus(t, res, 403, "consent_required")
				var calls int
				if err := rig.pool.QueryRow(context.Background(), "SELECT calls FROM nutrition_recognition_usage WHERE user_id=$1", rig.user).Scan(&calls); err != nil || calls != 1 {
					t.Fatalf("withdrawn call usage: %d / %v", calls, err)
				}
				var drafts int
				if err := rig.pool.QueryRow(context.Background(), "SELECT count(*) FROM nutrition_recognition_drafts WHERE user_id=$1", rig.user).Scan(&drafts); err != nil || drafts != 0 {
					t.Fatalf("withdrawn call stored a draft: %v", err)
				}
			} else {
				readPhotoDraft(t, res, 201, "no_food", "")
			}
			if rig.photos() != 1 || rig.recorder.Count() != 1 {
				t.Fatal("duplicate send or charge")
			}
		})
	}
}

func TestMealPhotoD2_ClientDisconnectKeepsAnswerAndUsage(t *testing.T) {
	response, received, release := heldPhotoResponse(photoFixture(t, "ready"))
	rig := newMealPhotoRig(t, response)
	defer release()
	rig.sql(`CREATE FUNCTION hold_recognition_send_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(4242); RETURN NEW; END; $$`)
	rig.sql(`CREATE CONSTRAINT TRIGGER hold_recognition_send_commit AFTER UPDATE ON nutrition_recognition_admissions
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.write_started AND NOT OLD.write_started)
		EXECUTE FUNCTION hold_recognition_send_commit()`)
	tx, err := rig.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `SELECT pg_advisory_xact_lock(4242)`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan *httptest.ResponseRecorder, 1)
	req := rig.photoRequest(ctx)
	go func() { first <- rig.servePhoto(req) }()
	awaitPhotoTestSignal(t, received, "provider did not receive request")
	cancel()
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	draft := readPhotoDraft(t, <-first, 201, "ready", "")
	if len(draft.Items) != 2 || rig.photos() != 1 {
		t.Fatal("late answer or its admission was lost")
	}
	rig.assertUsage(3100, 300, 460)
	replay := readPhotoDraft(t, rig.photo(), 200, "ready", "")
	if !reflect.DeepEqual(draft, replay) || rig.recorder.Count() != 1 {
		t.Fatal("replay did not return the saved late answer")
	}
}

func TestMealPhotoD2_MissingProviderUsage(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		response     aigatewaytest.RecordedResponse
	}{
		{"timeout", "timeout", aigatewaytest.RecordedResponse{Hold: make(chan struct{})}},
		{"non-200", "provider_error", aigatewaytest.RecordedResponse{Status: http.StatusServiceUnavailable}},
		{"bad envelope", "invalid_answer", aigatewaytest.RecordedResponse{Body: []byte(`{"content":[]}`)}},
		{"dropped connection", "provider_error", aigatewaytest.RecordedResponse{Drop: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMealPhotoRig(t, tc.response)
			rig.gateway(map[string]string{"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "0.12",
				"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "0.25"}, aigateway.WithTimeout(3*time.Second))
			readPhotoDraft(t, rig.photo(), 201, "failed", tc.reason)
			if rig.recorder.Count() != 1 || rig.photos() != 1 {
				t.Fatal("provider failure lost or duplicated the attempt")
			}
			rig.assertUsage(aigateway.MaxInputTokens, aigateway.MaxTokens, 1431)
		})
	}
}

func TestMealPhotoD2_RequestDeadlineTooCloseToSend(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	// The relative admission window is open. The request has time for
	// the model alone, but no time left to finish after the exchange.
	ctx, cancel := context.WithTimeout(t.Context(), aigateway.ModelTimeout+time.Second)
	defer cancel()
	readPhotoDraft(t, rig.servePhoto(rig.photoRequest(ctx)), 201, "failed", "timeout")
	if rig.recorder.Count() != 0 || rig.photos() != 1 {
		t.Fatal("closed send window sent a request or lost the timeout draft's count")
	}
}

func TestMealPhotoD2_DraftLockBusyKeepsUsage(t *testing.T) {
	response, received, release := heldPhotoResponse(photoFixture(t, "no_food"))
	rig := newMealPhotoRig(t, response)
	defer release()
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- rig.photo() }()
	awaitPhotoTestSignal(t, received, "provider did not receive request")
	unlock := rig.holdApplyLock()
	defer unlock()
	release()
	res := <-first
	expectPhotoStatus(t, res, 503, "")
	if res.Header().Get("Retry-After") != "5" {
		t.Fatal("busy draft store did not send the replay backoff")
	}
	rig.assertUsage(3100, 300, 460)
	var marked, drafted, claimed bool
	err := rig.pool.QueryRow(t.Context(), `SELECT usage_recorded,drafted,claimed_at IS NOT NULL
		FROM nutrition_recognition_admissions WHERE user_id=$1 AND client_request_id=$2`,
		rig.user, rig.req.ClientRequestID).Scan(&marked, &drafted, &claimed)
	if err != nil || !marked || drafted || !claimed {
		t.Fatalf("busy draft store did not leave a billed claim for replay: %v", err)
	}
	rig.sql(`UPDATE nutrition_recognition_admissions SET admitted_at=clock_timestamp()-interval '36 seconds'
		WHERE user_id=$1 AND client_request_id=$2`, rig.user, rig.req.ClientRequestID)
	unlock()
	readPhotoDraft(t, rig.photo(), 200, "failed", "timeout")
	rig.assertUsage(3100, 300, 460)
	if rig.recorder.Count() != 1 || rig.photos() != 1 {
		t.Fatal("recovery sent or counted a second request")
	}
}

func TestMealPhotoD2_FinalCommitFailureSendsOnce(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	rig.sql(`CREATE SEQUENCE test_photo_final_commits`)
	rig.sql(`CREATE FUNCTION refuse_recognition_send_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			PERFORM nextval('test_photo_final_commits');
			RAISE EXCEPTION 'synthetic dispatch commit failure';
		END; $$`)
	rig.sql(`CREATE CONSTRAINT TRIGGER refuse_recognition_send_commit AFTER UPDATE ON nutrition_recognition_admissions
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.write_started AND NOT OLD.write_started)
		EXECUTE FUNCTION refuse_recognition_send_commit()`)
	draft := readPhotoDraft(t, rig.photo(), 201, "failed", "provider_error")
	var started bool
	err := rig.pool.QueryRow(t.Context(), `SELECT write_started FROM nutrition_recognition_admissions WHERE id=$1`, draft.ID).Scan(&started)
	if err != nil || started || rig.recorder.Count() != 1 || rig.photos() != 1 {
		t.Fatalf("commit failure did not roll back the write marker and preserve exactly one counted send: %v", err)
	}
	rig.assertUsage(3100, 300, 460)
	replay := readPhotoDraft(t, rig.photo(), 200, "failed", "provider_error")
	var commits int
	var called bool
	err = rig.pool.QueryRow(t.Context(), `SELECT last_value,is_called FROM test_photo_final_commits`).Scan(&commits, &called)
	if err != nil || !called || commits != 1 || rig.recorder.Count() != 1 || !reflect.DeepEqual(draft, replay) {
		t.Fatalf("replay did not return the original failed draft after exactly one final check: %v", err)
	}
}

func TestMealPhotoD2_UsageFailureRecoversOnce(t *testing.T) {
	for _, tc := range []struct {
		name, table         string
		callsAfterFailure   int64
		spendAfterFailure   int64
		spendAfterRecovery  int64
		inputAfterRecovery  int64
		outputAfterRecovery int64
	}{
		{name: "global spend", table: "model_spend_monthly", spendAfterRecovery: 1431,
			inputAfterRecovery: aigateway.MaxInputTokens, outputAfterRecovery: aigateway.MaxTokens},
		{name: "account usage", table: "nutrition_recognition_usage", callsAfterFailure: 1, spendAfterFailure: 447,
			spendAfterRecovery: 447, inputAfterRecovery: 3100, outputAfterRecovery: 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
			rig.gateway(map[string]string{"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "0.12",
				"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "0.25"})
			rig.sql(`CREATE FUNCTION refuse_recognition_usage() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'synthetic usage commit failure'; END; $$`)
			// A reservation updates the monthly row too. Fail only the
			// settlement so the test still exercises an already-sent request.
			rig.sql(`CREATE CONSTRAINT TRIGGER refuse_recognition_usage AFTER INSERT OR UPDATE ON ` + tc.table + `
				DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.calls>0) EXECUTE FUNCTION refuse_recognition_usage()`)
			res := rig.photo()
			expectPhotoStatus(t, res, 503, "")
			if res.Header().Get("Retry-After") != "5" || rig.recorder.Count() != 1 || rig.photos() != 1 {
				t.Fatal("failed bookkeeping did not leave exactly one dispatched request for replay")
			}
			var started, used, drafted bool
			var state string
			err := rig.pool.QueryRow(t.Context(), `SELECT a.write_started,s.state,a.usage_recorded,a.drafted
				FROM nutrition_recognition_admissions a JOIN model_spend_attempts s ON a.attempt_id=s.id
				WHERE a.user_id=$1 AND a.client_request_id=$2`,
				rig.user, rig.req.ClientRequestID).Scan(&started, &state, &used, &drafted)
			wantState := "armed"
			if tc.callsAfterFailure != 0 {
				wantState = "settled"
			}
			if err != nil || !started || state != wantState || used || drafted {
				t.Fatalf("failed bookkeeping did not preserve the dispatched admission and its %s attempt: %v", wantState, err)
			}
			var rows int
			err = rig.pool.QueryRow(t.Context(), `SELECT count(*) FROM nutrition_recognition_usage WHERE user_id=$1`, rig.user).Scan(&rows)
			if err != nil || rows != 0 {
				t.Fatalf("account usage survived failed bookkeeping: %d rows: %v", rows, err)
			}
			rig.assertSpend(tc.callsAfterFailure, tc.spendAfterFailure)

			rig.sql(`DROP TRIGGER refuse_recognition_usage ON ` + tc.table)
			rig.sql(`UPDATE nutrition_recognition_admissions SET admitted_at=clock_timestamp()-interval '36 seconds'
				WHERE user_id=$1 AND client_request_id=$2`, rig.user, rig.req.ClientRequestID)
			draft := readPhotoDraft(t, rig.photo(), 200, "failed", "timeout")
			rig.assertAccountUsage(tc.inputAfterRecovery, tc.outputAfterRecovery, tc.spendAfterRecovery)
			rig.assertSpend(1, tc.spendAfterRecovery)
			replay := readPhotoDraft(t, rig.photo(), 200, "failed", "timeout")
			if !reflect.DeepEqual(draft, replay) || rig.recorder.Count() != 1 || rig.photos() != 1 {
				t.Fatal("second replay changed the recovered draft or sent a second request")
			}
			rig.assertAccountUsage(tc.inputAfterRecovery, tc.outputAfterRecovery, tc.spendAfterRecovery)
			rig.assertSpend(1, tc.spendAfterRecovery)
		})
	}
}

func TestMealPhotoD2_PatchMeReturnsTheSameAIConsents(t *testing.T) {
	rig := newMealPhotoRig(t)
	rig.h.cache = newInsightCache()
	want := rig.ai()
	patched := rig.do(rig.user, "PATCH", "/v1/me", `{"tz":"UTC"}`)
	fetched := rig.do(rig.user, "GET", "/v1/me", nil)
	expectPhotoStatus(t, patched, 200, "")
	expectPhotoStatus(t, fetched, 200, "")
	var updated model.User
	if err := json.Unmarshal(patched.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(patched.Body.Bytes(), fetched.Body.Bytes()) || updated.TZ != "UTC" ||
		!reflect.DeepEqual(updated.AIConsents[model.AIPurposeMealPhoto], want) {
		t.Fatal("updated profile and following GET do not carry the same user and AI consent")
	}
}

func TestMealPhotoD2_UploadSlots(t *testing.T) {
	rig := newMealPhotoRig(t)
	release := make(chan struct{})
	defer close(release)
	for range 4 {
		reading := make(chan struct{})
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, mealPhotoImagePath, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+rig.user.String())
		req.Body = io.NopCloser(&heldPhotoUpload{Reader: req.Body, reading: reading, release: release})
		finished := make(chan struct{})
		t.Cleanup(func() { <-finished })
		go func() {
			defer close(finished)
			rig.servePhoto(req)
		}()
		awaitPhotoTestSignal(t, reading, "upload did not reach the body reader")
	}
	res := rig.photo()
	expectPhotoStatus(t, res, 503, "")
	if res.Header().Get("Retry-After") != "2" || rig.recorder.Count() != 0 || rig.photos() != 0 {
		t.Fatal("busy upload did not send the expected backoff or went past intake")
	}
}

type heldPhotoUpload struct {
	io.Reader
	reading chan struct{}
	release <-chan struct{}
}

func (b *heldPhotoUpload) Read(p []byte) (int, error) {
	if b.reading != nil {
		close(b.reading)
		b.reading = nil
		<-b.release
	}
	return b.Reader.Read(p)
}

func TestMealPhotoD2_NonStringImageCountsAsUnsupported(t *testing.T) {
	rig := newMealPhotoRig(t)
	raw, err := json.Marshal(rig.req)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	body["image"] = 42
	expectPhotoStatus(t, rig.do(rig.user, "POST", mealPhotoImagePath, body), 422, "image_unsupported")
}

func TestMealPhotoD2_CatalogRules(t *testing.T) {
	for _, tc := range []struct{ label, matched, alternate, want string }{
		{"apple", "apple", "", "high"}, {"apple", "apple pieces", "", "medium"}, {"apfel", "apple", "apple", "medium"}, {"apple", "maple", "", "low"},
	} {
		if got := photoMatchConfidence(tc.label, tc.matched, tc.alternate); got != tc.want {
			t.Errorf("%q matched %q at %q, want %q", tc.label, tc.matched, got, tc.want)
		}
	}
	for unit, want := range map[string]float64{"glass": 200, "cup": 250, "l": 1000} {
		got, u := photoMeasure(1, unit)
		if got != want || u != "ml" {
			t.Errorf("%s → %v %s", unit, got, u)
		}
	}
}

func TestMealPhotoD2_Tick(t *testing.T) {
	ran := 0
	all := tickSteps{recognitionCleanup: func(context.Context) error { ran++; return nil }}.ticks()
	for _, step := range all {
		if step.Name == "meal recognition cleanup" {
			if err := step.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if ran != 1 {
		t.Fatalf("recognition cleanup ran %d times", ran)
	}
}

func TestMealPhotoD2_ErrorMessages(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{store.ErrAIConsentRequired, 403, "ai_consent_required"},
		{&store.RecognitionLimitError{Cause: store.ErrQuota, RetryAfter: 1}, 429, "recognition_quota"},
		{mealphoto.ErrUnsupported, 422, "image_unsupported"},
		{store.ErrRecognitionNotOpen, 409, "recognition_not_open"},
	} {
		w := httptest.NewRecorder()
		photoError(w, httptest.NewRequest(http.MethodPost, mealPhotoImagePath, nil), tc.err)
		expectPhotoStatus(t, w, tc.status, tc.code)
		var b model.APIError
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if !strings.Contains(string(doc), `"error": "`+b.Error+`", "code": "`+tc.code+`"`) {
			t.Errorf("API.md does not pin the message for %s", tc.code)
		}
	}
}

func TestMealPhotoD2_AdminExportAndCleanup(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "ready")})
	d := readPhotoDraft(t, rig.photo(), 201, "ready", "")
	rig.sql("UPDATE nutrition_recognition_drafts SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1", d.ID)
	key := uuid.NewString()
	srv := adminRoutes(rig.h, adminOptions{Key: key, Timeout: readTimeout, Clients: httpx.NewClientKeys(1)})
	path := "/v1/admin/users/" + rig.user.String() + "/nutrition-recognition"
	request := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, req)
		return res
	}
	expectPhotoStatus(t, request(rig.user.String()), 401, "")
	res := request(key)
	expectPhotoStatus(t, res, 200, "")
	var out store.RecognitionExport
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Drafts) != 1 || out.Drafts[0].State != "expired" || len(out.Drafts[0].Items) != 0 ||
		len(out.Admissions) != 1 || out.Admissions[0].ConsumedAt != nil || len(out.Usage) != 1 || len(out.Retention) == 0 {
		t.Fatal("export omitted records or exposed expired contents")
	}
	cleanup := tickSteps{recognitionCleanup: func(ctx context.Context) error {
		_, err := rig.st.CleanUpRecognition(ctx, time.Now())
		return err
	}}.ticks()
	for _, step := range cleanup {
		if step.Name == "meal recognition cleanup" {
			if err := step.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	var erased bool
	if err := rig.pool.QueryRow(context.Background(), "SELECT state='expired' AND items='[]'::jsonb AND consumed_at IS NULL FROM nutrition_recognition_drafts WHERE id=$1", d.ID).Scan(&erased); err != nil || !erased {
		t.Fatalf("tick did not erase expired contents: %v", err)
	}
}

func TestMealPhotoD2_InvalidImageCap(t *testing.T) {
	rig := newMealPhotoRig(t)
	rig.h.unsupportedPhotoLimit = 1
	rig.req.Image = "not valid base64"
	expectPhotoStatus(t, rig.photo(), 422, "image_unsupported")
	res := rig.photo()
	expectPhotoStatus(t, res, 429, "recognition_quota")
	var rejected int
	if err := rig.pool.QueryRow(context.Background(), "SELECT unsupported FROM nutrition_recognition_quota WHERE user_id=$1", rig.user).Scan(&rejected); err != nil ||
		rejected != 1 || rig.photos() != 0 || rig.recorder.Count() != 0 || res.Header().Get("Retry-After") == "" {
		t.Fatalf("unsupported request accounting mismatch: %v", err)
	}
}

func TestMealPhotoD2_ConcurrentUploadsReserveSpend(t *testing.T) {
	response, received, release := heldPhotoResponse(photoFixture(t, "no_food"))
	rig := newMealPhotoRig(t, response, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	reserve, err := rig.h.photoConfig.ReservationCostMicroUSD()
	if err != nil {
		t.Fatal(err)
	}
	rig.h.photoConfig.MonthlyCeilingMicroUSD = reserve

	first := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		defer close(first)
		first <- rig.photo()
	}()
	// Keep the first exchange in flight until the other upload is refused.
	defer func() {
		release()
		<-first
	}()
	awaitPhotoTestSignal(t, received, "provider did not receive the first upload")
	second := rig.req
	second.ClientRequestID = uuid.New()
	refused := rig.do(rig.user, http.MethodPost, mealPhotoImagePath, second)
	expectPhotoStatus(t, refused, 429, "recognition_quota")
	if refused.Header().Get("Retry-After") == "" || rig.recorder.Count() != 1 {
		t.Fatal("monthly refusal did not provide a backoff or sent another request")
	}
	release()
	readPhotoDraft(t, <-first, 201, "no_food", "")
	rig.assertSpend(1, 460)
}

func TestRecognitionDraftAccountIsolation(t *testing.T) {
	rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "no_food")})
	draft := readPhotoDraft(t, rig.photo(), 201, "no_food", "")
	path := recognitionPathPrefix + draft.ID.String()
	other := rig.account()
	expectPhotoStatus(t, rig.do(other, http.MethodGet, path, nil), http.StatusNotFound, "")
	confirm := model.NutritionRecognitionConfirm{Items: []model.NutritionRecognitionConfirmItem{{FoodID: uuid.New(), Quantity: 100, Unit: "g"}}}
	expectPhotoStatus(t, rig.do(other, http.MethodPost, path+"/confirm", confirm), http.StatusNotFound, "")
	expectPhotoStatus(t, rig.do(other, http.MethodDelete, path, nil), http.StatusNoContent, "")
	expectPhotoStatus(t, rig.do(rig.user, http.MethodGet, path, nil), http.StatusOK, "")
}
