package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/aigateway/aigatewaytest"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

const memoryFlagForTest = "nutrition.recognition_memory"
const memoryPathForTest = "/v1/nutrition/recognition/memory"

func memoryJSON[T any](t *testing.T, res *httptest.ResponseRecorder, status int) T {
	t.Helper()
	expectPhotoStatus(t, res, status, "")
	var value T
	if err := json.Unmarshal(res.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func seedMemoryFood(rig *mealPhotoRig, name string) uuid.UUID {
	id, source := uuid.New(), uuid.New()
	rig.sql("INSERT INTO nutrition.foods (id,canonical_name,food_type,status,quality) VALUES ($1,$2,'generic','active','source_reported')", id, name)
	rig.sql("INSERT INTO nutrition.food_sources (id,food_id,provider,external_id,dataset_version,source_url,license_identifier) VALUES ($1,$2,'usda',$3,'synthetic','https://example.com','CC0-1.0')", source, id, id.String())
	rig.sql("INSERT INTO nutrition.food_names (food_id,source_id,language,label,normalized) VALUES ($1,$2,'en',$3,$4)", id, source, name, nutrition.Normalize(name))
	return id
}

func memoryTableCount(t *testing.T, rig *mealPhotoRig, query string, args ...any) int {
	t.Helper()
	var n int
	if err := rig.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRecognitionMemoryDraftConfirmAndExport(t *testing.T) {
	response := aigatewaytest.RecordedResponse{Body: photoFixture(t, "ready")}
	rig := newMealPhotoRig(t, response, response, response, response, response, response, response)
	pear := seedMemoryFood(rig, "Synthetic pear")
	replacement := seedMemoryFood(rig, "Catalog alternative")
	other := rig.account()
	rig.flag(model.FlagNutritionRecognition, true, 0, []uuid.UUID{rig.user, other})
	rig.sql("UPDATE users SET birth_year=2000 WHERE id=$1", other)
	until := time.Now().Add(time.Hour)
	if err := rig.st.WritePlusGrant(t.Context(), other, &until, "other", nil, store.PlusActor{Kind: "key", Key: "synthetic"}, time.Now()); err != nil {
		t.Fatal(err)
	}

	draft := func(user uuid.UUID) model.NutritionRecognitionDraft {
		t.Helper()
		req := rig.req
		req.ClientRequestID = uuid.New()
		profile := memoryJSON[model.User](t, rig.do(user, "GET", "/v1/me", nil), 200)
		req.AIConsentRevision = profile.AIConsents[model.AIPurposeMealPhoto].Revision
		return readPhotoDraft(t, rig.do(user, "POST", mealPhotoImagePath, req), 201, "ready", "")
	}
	profile := memoryJSON[map[string]json.RawMessage](t, rig.do(rig.user, "GET", "/v1/me", nil), 200)
	cfg := memoryJSON[model.RemoteConfig](t, rig.do(rig.user, "GET", "/v1/config", nil), 200)
	if enabled, present := cfg.Flags[memoryFlagForTest]; enabled || !present {
		t.Fatal("recognition memory rollout must be registered and seeded off")
	}
	if _, ok := profile["recognition_memory"]; ok {
		t.Fatal("seeded flag must be off")
	}
	expectPhotoStatus(t, rig.do(rig.user, "PATCH", "/v1/me", `{"recognition_memory":{"enabled":false}}`), 422, "")
	confirm := func(d model.NutritionRecognitionDraft, food uuid.UUID, quantity float64, status int) {
		t.Helper()
		item := d.Items[0]
		body := model.NutritionRecognitionConfirm{Items: []model.NutritionRecognitionConfirmItem{
			{DraftItemID: &item.ID, FoodID: food, Quantity: quantity, Unit: "g"},
			{FoodID: pear, Quantity: 50, Unit: "g"},
		}}
		expectPhotoStatus(t, rig.do(rig.user, "POST", "/v1/nutrition/recognition/"+d.ID.String()+"/confirm", body), status, "")
	}
	checkPersonal := func(d model.NutritionRecognitionDraft, food uuid.UUID, quantity float64) {
		t.Helper()
		candidates := d.Items[0].Candidates
		if len(candidates) == 0 || candidates[0].FoodID != food || candidates[0].MatchConfidence != "high" ||
			!slices.Contains(candidates[0].MatchBasis, "personal") || candidates[0].ProposedPortion == nil ||
			candidates[0].ProposedPortion.Quantity != quantity {
			t.Fatalf("unexpected personal candidates: %+v", candidates)
		}
		for _, c := range candidates[1:] {
			if c.FoodID == food {
				t.Fatal("duplicate personal candidate")
			}
		}
	}
	noPersonal := func(d model.NutritionRecognitionDraft) {
		t.Helper()
		for _, item := range d.Items {
			for _, c := range item.Candidates {
				if slices.Contains(c.MatchBasis, "personal") {
					t.Fatal("unexpected personal match")
				}
			}
		}
	}
	const rows = "SELECT count(*) FROM nutrition_recognition_memory"
	const rates = "SELECT count(*) FROM nutrition_recognition_correction_rates"
	d := draft(rig.user)
	noPersonal(d)
	confirm(d, pear, 77, 201)
	if memoryTableCount(t, rig, rows) != 0 || memoryTableCount(t, rig, rates) != 0 {
		t.Fatal("dark confirm wrote memory or correction rates")
	}
	rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user, other})
	profile = memoryJSON[map[string]json.RawMessage](t, rig.do(rig.user, "GET", "/v1/me", nil), 200)
	var setting struct{ Enabled, Applies bool }
	if err := json.Unmarshal(profile["recognition_memory"], &setting); err != nil || !setting.Enabled || !setting.Applies {
		t.Fatalf("default setting: %+v, %v", setting, err)
	}
	d = draft(rig.user)
	confirm(d, pear, 77, 201)
	confirm(d, pear, 77, 200)
	d = draft(rig.user)
	checkPersonal(d, pear, 77)
	confirm(d, replacement, 82, 201)
	d = draft(rig.user)
	checkPersonal(d, replacement, 82)
	confirm(d, replacement, 82, 201)
	if memoryTableCount(t, rig, rows) != 1 ||
		memoryTableCount(t, rig, "SELECT times_chosen FROM nutrition_recognition_memory WHERE user_id=$1 AND label='synthetic pear'", rig.user) != 3 {
		t.Fatal("corrections and kept personal selection must update one row exactly once per confirm")
	}
	for outcome, want := range map[string]int{"amount_changed": 1, "food_changed": 1, "kept": 1, "removed": 3, "added": 3} {
		query := "SELECT COALESCE(sum(count),0) FROM nutrition_recognition_correction_rates WHERE outcome=$1"
		if got := memoryTableCount(t, rig, query, outcome); got != want {
			t.Fatalf("%s count = %d, want %d", outcome, got, want)
		}
	}
	for _, export := range []struct {
		key string
		res *httptest.ResponseRecorder
	}{
		{"recognition_memory", rig.do(rig.user, "GET", "/v1/me/nutrition-export", nil)},
		{"memory", memoryAdminRequest(t, rig, "/v1/admin/users/"+rig.user.String()+"/nutrition-recognition", true)},
	} {
		body := memoryJSON[map[string]json.RawMessage](t, export.res, 200)
		var entries []struct {
			FoodID   uuid.UUID `json:"food_id"`
			Quantity float64
		}
		if err := json.Unmarshal(body[export.key], &entries); err != nil || len(entries) != 1 ||
			entries[0].FoodID != replacement || entries[0].Quantity != 82 {
			t.Fatalf("%s did not export the saved selection: %+v, %v", export.key, entries, err)
		}
	}
	otherExport := memoryJSON[map[string]json.RawMessage](t, rig.do(other, "GET", "/v1/me/nutrition-export", nil), 200)
	if string(otherExport["recognition_memory"]) != "[]" {
		t.Fatal("account export crossed accounts")
	}
	otherProfile := memoryJSON[model.User](t, rig.do(other, "GET", "/v1/me", nil), 200)
	expectPhotoStatus(t, rig.do(other, "POST", mealPhotoConsentPath, map[string]any{
		"purpose": "meal_photo", "choice": "granted", "policy_version": nutritionPolicy,
		"revision": otherProfile.AIConsents[model.AIPurposeMealPhoto].Revision,
	}), 204, "")
	noPersonal(draft(other))

	rig.flag(memoryFlagForTest, false, 0, nil)
	noPersonal(draft(rig.user))
	if memoryTableCount(t, rig, rows) != 1 {
		t.Fatal("closing the rollout changed stored memory")
	}
	rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
	rig.sql("DELETE FROM nutrition.foods WHERE id=$1", replacement)
	noPersonal(draft(rig.user))
	if memoryTableCount(t, rig, rows) != 0 {
		t.Fatal("unselectable food survived in memory")
	}
}

func TestRecognitionMemorySettingsAndErasure(t *testing.T) {
	for _, path := range []string{"/v1/me", mealPhotoConsentPath, "/v1/me/consent", memoryPathForTest} {
		t.Run(path, func(t *testing.T) {
			rig := newMealPhotoRigWithBeta(t, config.ModeOn)
			rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
			seed := func(user uuid.UUID) {
				rig.sql(`INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
					VALUES ($1,'apple','en',$2,50,'g')`, user, uuid.New())
			}
			seed(rig.user)
			other := rig.account()
			seed(other)
			switch path {
			case "/v1/me":
				res := rig.do(rig.user, "PATCH", path, `{"recognition_memory":{"enabled":false}}`)
				body := memoryJSON[map[string]json.RawMessage](t, res, 200)
				var setting struct{ Enabled, Applies bool }
				if err := json.Unmarshal(body["recognition_memory"], &setting); err != nil || setting.Enabled || !setting.Applies {
					t.Fatalf("updated setting: %+v, %v", setting, err)
				}
				expectPhotoStatus(t, rig.do(rig.user, "PATCH", path, `{"recognition_memory":{}}`), 422, "")
			case mealPhotoConsentPath:
				expectPhotoStatus(t, rig.do(rig.user, "POST", path, `{"purpose":"meal_photo","choice":"declined"}`), 204, "")
			case "/v1/me/consent":
				expectPhotoStatus(t, rig.do(rig.user, "DELETE", path, nil), 204, "")
			default:
				rig.flag(memoryFlagForTest, false, 0, nil)
				rig.sql("UPDATE users SET beta_access_at=NULL WHERE id=$1", rig.user)
				rig.withdrawHealth()
				seed(rig.user)
				for range 2 {
					expectPhotoStatus(t, rig.do(rig.user, "DELETE", path, nil), 204, "")
				}
			}
			query := "SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1"
			if memoryTableCount(t, rig, query, rig.user) != 0 || memoryTableCount(t, rig, query, other) != 1 {
				t.Fatal("erasure must delete exactly the caller's memory")
			}
		})
	}
}

func memoryAdminRequest(t *testing.T, rig *mealPhotoRig, path string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	key := uuid.NewString()
	srv := adminRoutes(rig.h, adminOptions{Key: key, Timeout: readTimeout, Clients: httpx.NewClientKeys(1)})
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if auth {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res := httptest.NewRecorder()
	srv.ServeHTTP(res, req)
	return res
}

func TestRecognitionMemoryCorrectionStats(t *testing.T) {
	rig := newMealPhotoRig(t)
	rig.sql(`INSERT INTO nutrition_recognition_correction_rates (day,label,language,outcome,count) VALUES
		('2026-12-01','apple','en','kept',2), ('2026-12-02','apple','en','kept',3),
		('2026-12-02','apple','en','removed',4), ('2026-12-02','rare','en','kept',4),
		('2026-11-30','outside','en','added',100)`)
	const path = "/v1/admin/nutrition/recognition/corrections"
	for _, query := range []string{"", "?from=2026-12-02&to=2026-12-01", "?from=2026-09-01&to=2026-12-02", "?from=2026-02-30&to=2026-12-02"} {
		expectPhotoStatus(t, memoryAdminRequest(t, rig, path+query, true), 422, "")
	}
	expectPhotoStatus(t, memoryAdminRequest(t, rig, path+"?from=2026-12-02&to=2026-12-02", true), 200, "")
	url := path + "?from=2026-12-01&to=2026-12-02"
	expectPhotoStatus(t, memoryAdminRequest(t, rig, url, false), 401, "")
	res := memoryAdminRequest(t, rig, url, true)
	type stats struct {
		Totals map[string]*int
		Labels []struct {
			Label, Language string
			Counts          map[string]*int
		}
	}
	out := memoryJSON[stats](t, res, 200)
	if len(out.Totals) != 5 || out.Totals["kept"] == nil || *out.Totals["kept"] != 9 || out.Totals["removed"] != nil || out.Totals["added"] != nil ||
		len(out.Labels) != 1 || out.Labels[0].Label != "apple" || out.Labels[0].Language != "en" ||
		len(out.Labels[0].Counts) != 5 || out.Labels[0].Counts["kept"] == nil || *out.Labels[0].Counts["kept"] != 5 || out.Labels[0].Counts["removed"] != nil {
		t.Fatalf("incorrect suppression or window sums: %s", res.Body)
	}
	if strings.Contains(res.Body.String(), "user_id") || strings.Contains(res.Body.String(), rig.user.String()) {
		t.Fatal("stats contained an account identifier")
	}
}

func TestRecognitionMemoryCandidateFallbackAndLimit(t *testing.T) {
	food := model.FoodDetail{FoodSummary: model.FoodSummary{ID: uuid.New(), Name: "Apple"}}
	missing := uuid.New()
	saved := store.RecognitionMemoryMatch{Food: &food, Quantity: 2, Unit: "portion", PortionID: &missing}
	quantity, unit := 125.0, "g"
	matches := make([]store.RecognitionFoodMatch, 5)
	for i := range matches {
		matches[i].Food.ID = uuid.New()
	}
	candidates := photoCandidates(mealphoto.Item{Quantity: &quantity, Unit: &unit}, "apple", "en", matches, saved)
	if len(candidates) != 5 || candidates[4].FoodID != matches[3].Food.ID {
		t.Fatalf("personal candidate did not keep the next four search results: %+v", candidates)
	}
	first := candidates[0]
	if first.FoodID != food.ID || !slices.Equal(first.MatchBasis, []string{model.RecognitionMatchPersonal}) ||
		first.ProposedPortion == nil || first.ProposedPortion.PortionID != nil || first.ProposedPortion.Quantity != quantity {
		t.Fatalf("missing portion did not fall back to the model amount: %+v", first)
	}
}
