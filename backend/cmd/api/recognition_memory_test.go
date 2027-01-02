package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
	for outcome, want := range map[string]int{"amount_changed": 1, "food_changed": 1, "kept": 1, "removed": 1, "added": 1} {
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
	// The diary is a single-account pilot (D483): hand its one slot to the other account for its draft, then back.
	rig.flag(model.FlagNutritionDiary, true, 0, []uuid.UUID{other})
	noPersonal(draft(other))
	rig.flag(model.FlagNutritionDiary, true, 0, []uuid.UUID{rig.user})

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
				profile := memoryJSON[model.User](t, rig.do(rig.user, "GET", path, nil), 200)
				if profile.RecognitionMemory == nil || !profile.RecognitionMemory.Enabled || !profile.RecognitionMemory.Applies {
					t.Fatalf("default setting: %+v", profile.RecognitionMemory)
				}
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
	const path = "/v1/admin/nutrition/recognition/corrections"
	// The previous API requires a caller-selected date range.
	expectPhotoStatus(t, memoryAdminRequest(t, rig, path, true), 200, "")
	food := uuid.NewString()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	first, second := monday.AddDate(0, 0, -21), monday.AddDate(0, 0, -14)
	rig.sql(`INSERT INTO nutrition_recognition_correction_weeks (week_start,finalized_at,accounts) VALUES
		($1,now(),20), ($2,now(),20), ($3,NULL,105), ($4,now(),105)`,
		first, second, monday.AddDate(0, 0, -7), monday)
	rig.sql(`INSERT INTO nutrition_recognition_correction_rates (week_start,label,language,outcome,count) VALUES
		($1,$5,'en','kept',5), ($2,$5,'en','kept',6),
		($2,$5,'en','amount_changed',4), ($2,'other','en','kept',4),
		($3,'other','en','added',100), ($4,'other','en','added',100)`,
		first, second, monday.AddDate(0, 0, -7), monday, food)
	for _, query := range []string{
		"?from=2025-12-01&to=2025-12-02", "?from=2025-12-01&to=2025-12-03", "?week=2025-12-01",
		"?from=2026-12-02&to=2026-12-01", "?from=2026-09-01&to=2026-12-02", "?from=2026-02-30&to=2026-12-02",
		"?from=2026-12-02&to=2026-12-02",
	} {
		expectPhotoStatus(t, memoryAdminRequest(t, rig, path+query, true), 422, "")
	}
	expectPhotoStatus(t, memoryAdminRequest(t, rig, path+"?from=2026-12-01&to=2026-12-02", false), 401, "")
	expectPhotoStatus(t, memoryAdminRequest(t, rig, path, false), 401, "")
	res := memoryAdminRequest(t, rig, path, true)
	type stats struct {
		From, To string
		Totals   map[string]*int
		Labels   []struct {
			Label, Language string
			Counts          map[string]*int
		}
		Weeks []struct {
			From, To string
			Labels   []struct {
				Label, Language string
				Counts          map[string]*int
			}
		}
	}
	out := memoryJSON[stats](t, res, 200)
	if len(out.Totals) != 5 || out.Totals["kept"] != nil || out.Totals["removed"] != nil || out.Totals["added"] != nil ||
		len(out.Labels) != 1 || out.Labels[0].Label != food || out.Labels[0].Language != "en" ||
		len(out.Labels[0].Counts) != 5 || out.Labels[0].Counts["kept"] == nil || *out.Labels[0].Counts["kept"] != 6 ||
		out.Labels[0].Counts["amount_changed"] != nil || out.Labels[0].Counts["removed"] != nil ||
		len(out.Weeks) != 2 || out.From != second.Format(time.DateOnly) || out.To != second.AddDate(0, 0, 6).Format(time.DateOnly) ||
		out.Weeks[0].From != out.From || out.Weeks[0].To != out.To ||
		out.Weeks[1].From != first.Format(time.DateOnly) || out.Weeks[1].To != first.AddDate(0, 0, 6).Format(time.DateOnly) ||
		len(out.Weeks[1].Labels) != 1 || out.Weeks[1].Labels[0].Counts["kept"] == nil || *out.Weeks[1].Labels[0].Counts["kept"] != 5 {
		t.Fatalf("incorrect suppression or week boundaries: %s", res.Body)
	}
	for outcome, total := range out.Totals {
		if total != nil {
			t.Fatalf("total for %s would allow differencing", outcome)
		}
	}
	if strings.Contains(res.Body.String(), "user_id") || strings.Contains(res.Body.String(), rig.user.String()) {
		t.Fatal("stats contained an account identifier")
	}
}

func admitMemoryPhoto(t *testing.T, rig *mealPhotoRig) store.RecognitionAdmission {
	t.Helper()
	req := rig.req
	req.Language = "en-US"
	a, err := rig.st.AdmitRecognition(t.Context(), store.AdmitInput{
		UserID: rig.user, Request: req, Policy: rig.h.photoPolicy(), PhotoLimit: 20,
		CeilingMicroUSD: 1_000_000, Reservation: store.RecognitionUsage{CostMicroUSD: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func memoryProviderAnswer(t *testing.T) aigateway.Result {
	t.Helper()
	var response struct{ Content []struct{ Text string } }
	if err := json.Unmarshal(photoFixture(t, "ready"), &response); err != nil {
		t.Fatal(err)
	}
	return aigateway.Result{Answer: []byte(response.Content[0].Text)}
}

func TestRecognitionMemoryEraseRedactsOpenAndInFlightDrafts(t *testing.T) {
	for _, path := range []string{memoryPathForTest, "/v1/me"} {
		t.Run(path, func(t *testing.T) {
			response := aigatewaytest.RecordedResponse{Body: photoFixture(t, "ready")}
			rig := newMealPhotoRig(t, response)
			pear := seedMemoryFood(rig, "Synthetic pear")
			remembered := seedMemoryFood(rig, "Remembered food")
			rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
			rig.sql(`INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
				VALUES ($1,'synthetic pear','en-US',$2,77,'g')`, rig.user, remembered)

			assertCandidates := func(d model.NutritionRecognitionDraft, personal bool) {
				t.Helper()
				var ordinary, memory bool
				for _, c := range d.Items[0].Candidates {
					ordinary = ordinary || c.FoodID == pear && !slices.Contains(c.MatchBasis, "personal")
					memory = memory || c.FoodID == remembered || slices.Contains(c.MatchBasis, "personal")
				}
				if !ordinary || memory != personal {
					t.Fatalf("candidates after erasure = %+v, want ordinary candidate and personal = %v", d.Items[0].Candidates, personal)
				}
			}
			open := readPhotoDraft(t, rig.photo(), 201, "ready", "")
			assertCandidates(open, true)
			openRequest := rig.req
			rig.req.ClientRequestID = uuid.New()
			admission := admitMemoryPhoto(t, rig)
			inFlight, ordinary, outcome := rig.h.photoAnswer(t.Context(), admission, memoryProviderAnswer(t), nil)
			if outcome != "ready" {
				t.Fatalf("in-flight answer = %s", outcome)
			}
			assertCandidates(inFlight, true)

			if path == "/v1/me" {
				expectPhotoStatus(t, rig.do(rig.user, "PATCH", path, `{"recognition_memory":{"enabled":false}}`), 200, "")
				expectPhotoStatus(t, rig.do(rig.user, "PATCH", path, `{"recognition_memory":{"enabled":true}}`), 200, "")
			} else {
				expectPhotoStatus(t, rig.do(rig.user, "DELETE", path, nil), 204, "")
			}

			openPath := "/v1/nutrition/recognition/" + open.ID.String()
			assertCandidates(readPhotoDraft(t, rig.do(rig.user, "GET", openPath, nil), 200, "ready", ""), false)
			assertCandidates(readPhotoDraft(t, rig.do(rig.user, "POST", mealPhotoImagePath, openRequest), 200, "ready", ""), false)
			saved, err := rig.st.StoreRecognitionDraft(t.Context(), store.RecognitionDraftInput{
				Admission: admission, Policy: rig.h.photoPolicy(), Draft: inFlight, OrdinaryItems: ordinary,
			})
			if err != nil {
				t.Fatal(err)
			}
			assertCandidates(saved, false)
			for _, d := range []model.NutritionRecognitionDraft{open, saved} {
				body := model.NutritionRecognitionConfirm{Items: []model.NutritionRecognitionConfirmItem{
					{DraftItemID: &d.Items[0].ID, FoodID: remembered, Quantity: 93, Unit: "g"},
				}}
				meal := memoryJSON[model.NutritionMeal](t, rig.do(rig.user, "POST", "/v1/nutrition/recognition/"+d.ID.String()+"/confirm", body), 201)
				if len(meal.Items) != 1 || meal.Items[0].FoodID == nil || *meal.Items[0].FoodID != remembered || meal.Items[0].Quantity != 93 {
					t.Fatal("stale draft did not save the selected meal")
				}
			}
			if memoryTableCount(t, rig, "SELECT count(*) FROM nutrition_recognition_memory") != 0 ||
				memoryTableCount(t, rig, "SELECT count(*) FROM nutrition_recognition_correction_rates") != 0 {
				t.Fatal("stale draft confirmation contributed memory or rates")
			}
		})
	}
}

func TestRecognitionMemoryRatesUsePublicIDsAndOther(t *testing.T) {
	response := aigatewaytest.RecordedResponse{Body: photoFixture(t, "ready")}
	rig := newMealPhotoRig(t, response, response)
	rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
	pear := seedMemoryFood(rig, "Synthetic pear")
	replacement := seedMemoryFood(rig, "Catalog alternative")
	custom := memoryJSON[model.FoodDetail](t, rig.do(rig.user, "POST", nutritionPrefix+"/foods/custom", map[string]any{
		"client_request_id": uuid.New(), "name": "Private food 117",
	}), 200)
	d := readPhotoDraft(t, rig.photo(), 201, "ready", "")
	if len(d.Items) != 2 || len(d.Items[0].Candidates) == 0 {
		t.Fatalf("fixture draft must have two items and a matched first item: %+v", d.Items)
	}
	// The catalog search also matches by trigram similarity, so "synthetic spring water" may list the pear.
	// A matched item is counted under the chosen public food's UUID, an unmatched one under `other` (D408).
	want := map[string]bool{
		replacement.String() + "/food_changed": true,
		"other/food_changed":                   true, // second draft: the first item changed to the private food
		"other/added":                          true,
		"other/removed":                        true,
	}
	if second := d.Items[1]; len(second.Candidates) == 0 {
		want["other/food_changed"] = true
	} else {
		outcome := "food_changed"
		if top := second.Candidates[0]; top.FoodID == pear {
			outcome = "amount_changed"
			if p := top.ProposedPortion; p != nil && p.Quantity == 90 && p.Unit == "g" && p.PortionID == nil {
				outcome = "kept"
			}
		}
		want[pear.String()+"/"+outcome] = true
	}
	body := model.NutritionRecognitionConfirm{Items: []model.NutritionRecognitionConfirmItem{
		{DraftItemID: &d.Items[0].ID, FoodID: replacement, Quantity: 80, Unit: "g"},
		{DraftItemID: &d.Items[1].ID, FoodID: pear, Quantity: 90, Unit: "g"},
		{FoodID: custom.ID, Quantity: 50, Unit: "g"},
	}}
	expectPhotoStatus(t, rig.do(rig.user, "POST", "/v1/nutrition/recognition/"+d.ID.String()+"/confirm", body), 201, "")
	rig.req.ClientRequestID = uuid.New()
	d = readPhotoDraft(t, rig.photo(), 201, "ready", "")
	body.Items = []model.NutritionRecognitionConfirmItem{
		{DraftItemID: &d.Items[0].ID, FoodID: custom.ID, Quantity: 93, Unit: "g"},
		{FoodID: pear, Quantity: 50, Unit: "g"},
	}
	expectPhotoStatus(t, rig.do(rig.user, "POST", "/v1/nutrition/recognition/"+d.ID.String()+"/confirm", body), 201, "")
	rows, err := rig.pool.Query(t.Context(), `SELECT label||'/'||outcome FROM nutrition_recognition_correction_rates`)
	if err != nil {
		t.Fatal(err)
	}
	cells, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, cell := range cells {
		got[cell] = true
	}
	if len(cells) != len(want) || !maps.Equal(got, want) {
		t.Fatalf("rate cells = %v, want exactly %v (no photo label, no private food)", cells, want)
	}
}

func TestRecognitionMemoryConfirmRechecksRollout(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "switch off", true: "remove from allow-list"}[enabled], func(t *testing.T) {
			rig := newMealPhotoRig(t, aigatewaytest.RecordedResponse{Body: photoFixture(t, "ready")})
			rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
			pear := seedMemoryFood(rig, "Synthetic pear")
			d := readPhotoDraft(t, rig.photo(), 201, "ready", "")
			body, err := json.Marshal(model.NutritionRecognitionConfirm{Items: []model.NutritionRecognitionConfirmItem{
				{DraftItemID: &d.Items[0].ID, FoodID: pear, Quantity: 77, Unit: "g"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			release := rig.holdApplyLock()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/nutrition/recognition/"+d.ID.String()+"/confirm",
				bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+rig.user.String())
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- rig.servePhoto(req) }()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				var waiting bool
				err := rig.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory'
					AND classid=7419005 AND objsubid=2 AND objid::bigint=(hashtext($1::text)::bigint & 4294967295)
					AND NOT granted)`, rig.user).Scan(&waiting)
				if err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case res := <-done:
					t.Fatalf("confirm returned before taking the account apply lock: %d", res.Code)
				case <-ctx.Done():
					t.Fatal("confirm did not reach the account apply lock")
				case <-tick.C:
				}
			}
			rig.flag(memoryFlagForTest, enabled, 0, nil)
			release()
			select {
			case res := <-done:
				expectPhotoStatus(t, res, 201, "")
			case <-time.After(5 * time.Second):
				t.Fatal("confirm did not finish")
			}
			if memoryTableCount(t, rig, "SELECT count(*) FROM nutrition_recognition_memory") != 0 ||
				memoryTableCount(t, rig, "SELECT count(*) FROM nutrition_recognition_correction_rates") != 0 {
				t.Fatal("confirm wrote after losing rollout access")
			}
		})
	}
}

func TestRecognitionMemoryLookupDeadlineKeepsDraftReady(t *testing.T) {
	rig := newMealPhotoRig(t)
	rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
	pear := seedMemoryFood(rig, "Synthetic pear")
	admission := admitMemoryPhoto(t, rig)
	release := rig.holdApplyLock()
	ctx, cancel := context.WithTimeout(t.Context(), recognitionFinishBudget)
	draft, ordinary, outcome := rig.h.photoAnswer(ctx, admission, memoryProviderAnswer(t), nil)
	cancel()
	release()
	if outcome != "ready" || len(draft.Items) == 0 || len(draft.Items[0].Candidates) == 0 ||
		draft.Items[0].Candidates[0].FoodID != pear || slices.Contains(draft.Items[0].Candidates[0].MatchBasis, "personal") {
		t.Fatalf("blocked memory lookup lost the ordinary draft: %s, %+v", outcome, draft.Items)
	}
	saved, err := rig.st.StoreRecognitionDraft(t.Context(), store.RecognitionDraftInput{
		Admission: admission, Policy: rig.h.photoPolicy(), Draft: draft, OrdinaryItems: ordinary,
	})
	if err != nil || saved.State != "ready" {
		t.Fatalf("persisted draft state = %s, error = %v", saved.State, err)
	}
}

func TestRecognitionMemoryDraftRechecksRollout(t *testing.T) {
	for _, path := range []string{"disabled", "removed", "missing", "stale revision"} {
		t.Run(path, func(t *testing.T) {
			rig := newMealPhotoRig(t)
			pear := seedMemoryFood(rig, "Synthetic pear")
			rig.flag(memoryFlagForTest, true, 0, []uuid.UUID{rig.user})
			rig.sql(`INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
				VALUES ($1,'synthetic pear','en-US',$2,77,'g')`, rig.user, pear)

			a := admitMemoryPhoto(t, rig)
			draft, ordinary, outcome := rig.h.photoAnswer(t.Context(), a, memoryProviderAnswer(t), nil)
			// The fixture holds the pear and a water item.
			if outcome != "ready" || len(draft.Items) != 2 || draft.Items[0].Label != "Synthetic pear" ||
				len(draft.Items[0].Candidates) == 0 {
				t.Fatalf("matching did not produce the expected draft: %s, %+v", outcome, draft.Items)
			}
			matched := draft.Items[0].Candidates[0]
			if matched.FoodID != pear || !slices.Contains(matched.MatchBasis, "personal") || len(matched.MatchBasis) < 2 ||
				matched.ProposedPortion == nil || matched.ProposedPortion.Quantity != 77 {
				t.Fatal("the personal candidate must include the search evidence and saved amount")
			}
			switch path {
			case "disabled":
				rig.flag(memoryFlagForTest, false, 0, []uuid.UUID{rig.user})
			case "removed":
				rig.flag(memoryFlagForTest, true, 0, nil)
			case "missing":
				rig.sql(`DELETE FROM feature_flags WHERE key=$1`, memoryFlagForTest)
			case "stale revision":
				expectPhotoStatus(t, rig.do(rig.user, "DELETE", "/v1/nutrition/recognition/memory", nil), 204, "")
			}
			response := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, mealPhotoImagePath, nil)
			rig.h.finishPhoto(response, request, a, draft, ordinary)
			saved := readPhotoDraft(t, response, 201, "ready", "")
			assertOrdinary := func(d model.NutritionRecognitionDraft) {
				t.Helper()
				found := false
				for _, item := range d.Items {
					for _, c := range item.Candidates {
						if slices.Contains(c.MatchBasis, "personal") {
							t.Fatal("the draft retained a personal candidate")
						}
						if c.FoodID == pear && slices.Equal(c.MatchBasis, matched.MatchBasis[1:]) {
							if c.ProposedPortion != nil && c.ProposedPortion.Quantity == 77 {
								t.Fatal("the search candidate retained the personal amount")
							}
							found = true
						}
					}
				}
				if !found {
					t.Fatal("the draft dropped the catalog search match")
				}
			}
			assertOrdinary(saved)
			assertOrdinary(readPhotoDraft(t, rig.do(rig.user, "GET", "/v1/nutrition/recognition/"+saved.ID.String(), nil), 200, "ready", ""))
		})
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
