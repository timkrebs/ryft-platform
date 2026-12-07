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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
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
	recorder *aigateway.Recorder
	bus      *benchBus
}

func photoConfig(t *testing.T, edits map[string]string) aigateway.Config {
	t.Helper()
	env := map[string]string{"MEAL_PHOTO_MODEL_CALLS": "on", "ANTHROPIC_API_KEY": "sk-test-" + uuid.NewString(), "MEAL_PHOTO_MONTHLY_CEILING_USD": "1"}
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
	gw, err := aigateway.New(cfg, append(rig.recorder.Options(), options...)...)
	if err != nil {
		rig.t.Fatal(err)
	}
	rig.h.photoConfig, rig.h.photoGateway = cfg, gw
}

func newMealPhotoRig(t *testing.T, responses ...aigateway.RecordedResponse) *mealPhotoRig {
	t.Helper()
	rig := &mealPhotoRig{bus: &benchBus{}}
	rig.nutritionRig = newNutritionRig(t, func(h *handler) { rig.h = h; h.bus = rig.bus })
	rig.recorder = aigateway.NewRecorder(responses...)
	t.Cleanup(rig.recorder.Close)
	rig.gateway(nil)
	rig.h.namesMealPhoto = func(v string) bool { return v == nutritionPolicy }
	rig.h.photoLimit, rig.h.unsupportedPhotoLimit = 20, 20
	rig.user = rig.account()
	rig.sql("UPDATE users SET birth_year=2000 WHERE id=$1", rig.user)
	rig.flag(model.FlagNutritionRecognition, true, 0, []uuid.UUID{rig.user})
	rig.flag(model.FlagNutritionDiary, true, 100, nil)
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
			if rig.recorder.Count() != 0 || rig.photos() != 0 {
				t.Fatal("refusal sent or counted a photo")
			}
		})
	}
}

func (rig *mealPhotoRig) withdrawHealth() {
	expectPhotoStatus(rig.t, rig.do(rig.user, "DELETE", "/v1/me/consent", nil), 204, "")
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
			rig := newMealPhotoRig(t, aigateway.RecordedResponse{Body: photoFixture(t, tc.name), Drop: tc.drop})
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
			rig := newMealPhotoRig(t, aigateway.RecordedResponse{Body: body})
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
	expectPhotoStatus(t, rig.do(rig.user, "POST", "/v1/nutrition/foods/search", strings.Repeat("x", 65<<10)), 413, "")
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
	rig := newMealPhotoRig(t, aigateway.RecordedResponse{Body: photoFixture(t, "ready")})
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
	rig := newMealPhotoRig(t, aigateway.RecordedResponse{Body: photoFixture(t, "no_food")})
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

func TestMealPhotoD2_InFlight(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		t.Run(strconv.FormatBool(withdraw), func(t *testing.T) {
			rig := newMealPhotoRig(t, aigateway.RecordedResponse{Body: photoFixture(t, "no_food"), Delay: 750 * time.Millisecond})
			first := make(chan *httptest.ResponseRecorder, 1)
			go func() { first <- rig.photo() }()
			deadline := time.Now().Add(2 * time.Second)
			for rig.recorder.Count() == 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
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
	rig := newMealPhotoRig(t, aigateway.RecordedResponse{Body: photoFixture(t, "ready")})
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
