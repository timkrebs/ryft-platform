package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
)

// Include new directly account-keyed tables automatically. Compare complete rows,
// including the outbox, without printing their contents on failure.
func ownerSnapshot(t *testing.T, r *connRig, owner uuid.UUID) func(*testing.T) string {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT table_schema,table_name,column_name
		FROM information_schema.columns JOIN information_schema.tables USING (table_schema,table_name)
		WHERE table_type='BASE TABLE' AND table_schema IN ('public','nutrition')
		AND data_type='uuid' AND (column_name IN ('user_id','owner_user_id') OR (table_name='users' AND column_name='id'))
		ORDER BY 1,2,3`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var schema, table, col string
		if err := rows.Scan(&schema, &table, &col); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, "SELECT tableoid::oid AS tbl,to_jsonb(x) AS item FROM "+pgx.Identifier{schema, table}.Sanitize()+" x WHERE "+pgx.Identifier{col}.Sanitize()+"=$1")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	query := "SELECT jsonb_agg(item ORDER BY tbl,item)::text FROM (" + strings.Join(parts, " UNION ALL ") + ") AS owned"
	return func(t *testing.T) string {
		t.Helper()
		var result string
		if err := r.pool.QueryRow(t.Context(), query, owner).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
}

const privateMarker = "PrivateFixtureOrchid"

func TestEveryUserRouteIsolatesAccounts(t *testing.T) {
	r := newConnRig(t)
	r.h.bus = &benchBus{}
	r.h.hydrationPolicyNames = func(string) bool { return true }
	if err := db.Seed(t.Context(), r.pool, r.h.log); err != nil {
		t.Fatal(err)
	}
	owner := r.account()
	for _, key := range []string{model.FlagNutritionDiary, model.FlagHydration, model.FlagRecoveryCheckin} {
		if _, _, err := r.st.PutFlag(t.Context(), model.FeatureFlag{Key: key, Enabled: true, RolloutPct: 100}); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(method, path string, body, out any) {
		t.Helper()
		w := r.do(owner, method, path, body)
		if w.Code/100 != 2 {
			t.Fatalf("fixture %s: %d", path, w.Code)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	id := uuid.New()
	suffix := "/" + id.String()
	seed("POST", "/v1/exercises", trainExercise(id, privateMarker), nil)
	seed("PUT", "/v1/plans"+suffix, trainPlan(id, privateMarker), nil)
	seed("PUT", "/v1/sessions"+suffix, trainSession(id, privateMarker), nil)
	seed("POST", "/v1/behaviors", map[string]any{"id": id, "name": privateMarker, "kind": "yes_no"}, nil)
	seed("PUT", "/v1/hydration/tags"+suffix, map[string]any{"revision": 0, "name": privateMarker, "volume_ml": 500, "drink_type": "water", "default_mode": "ask_half"}, nil)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	if _, err := r.pool.Exec(t.Context(), `INSERT INTO workouts (id,user_id,activity,start_at,end_at,source) VALUES ($1,$2,'running',$3,$4,'watch')`, id, owner, at, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var food model.FoodDetail
	seed("POST", nutritionPrefix+"/foods/custom", map[string]any{"client_request_id": uuid.New(), "name": privateMarker, "nutrients": []map[string]any{{"code": "energy_kcal", "amount": 200, "unit": "kcal", "reference_amount": 100, "reference_unit": "g"}}}, &food)
	var link model.FoodBarcodeLink
	seed("POST", nutritionPrefix+"/foods/barcode/links", model.FoodBarcodeLinkInput{Barcode: "4099999123452", Market: "DE", FoodID: food.ID}, &link)
	var meal model.NutritionMeal
	seed("POST", nutritionPrefix+"/meals", model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry", Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}}, &meal)
	day := at.Format(time.DateOnly)
	yesterday := at.AddDate(0, 0, -1).Format(time.DateOnly)
	seed("POST", "/v1/hydration/logs", map[string]any{"client_log_id": id, "tag_id": id, "volume_ml": 500, "drink_type": "water", "source": "nfc", "timezone": "UTC", "logged_at": at}, nil)
	seed("PUT", checkins+yesterday, night(yesterday, 3, 3), nil)
	snapshot := ownerSnapshot(t, r, owner)
	before := snapshot(t)
	if !strings.Contains(before, privateMarker) {
		t.Fatal("missing private rows in owner snapshot")
	}
	for _, pattern := range userPatterns(t) {
		if pattern == "/v1/" {
			continue
		}
		t.Run(pattern, func(t *testing.T) {
			target := id
			switch {
			case strings.Contains(pattern, nutritionPrefix+"/foods/barcode/links/"):
				target = link.ID
			case strings.Contains(pattern, nutritionPrefix+"/foods/"):
				target = food.ID
			case strings.Contains(pattern, nutritionPrefix+"/meals/"):
				target = meal.ID
			}
			method, path := pathOf(strings.ReplaceAll(pattern, "{id}", target.String()))
			var body any
			switch pattern {
			case "PATCH /v1/me":
				body = map[string]any{"tz": "Europe/Berlin"}
			case "POST /v1/me/consent":
				body = map[string]string{"policy_version": connPolicy}
			case "POST /v1/feedback":
				body = map[string]string{"message": "Synthetic feedback"}
			case "GET /v1/trends":
				path += "?metric=steps"
			case "GET /v1/sleep/plan":
				path += "?wake=07:00"
			case "POST /v1/recompute":
				body = map[string]string{"from": day, "to": day}
			case "GET /v1/nutrition/meals", "GET /v1/nutrition/summary", "GET /v1/hydration/summary":
				path += "?from=" + day + "&to=" + day
			case "GET /v1/nutrition/daily", "GET /v1/hydration/daily":
				path += "?date=" + day
			case "POST /v1/nutrition/foods/search":
				body = model.FoodSearch{Query: "PrivateFixture"}
			case "POST /v1/nutrition/foods/barcode":
				body = model.FoodBarcodeQuery{Barcode: "4099999123452", Market: "DE", IncludeOwn: true}
			case "POST /v1/nutrition/foods/barcode/links":
				body = model.FoodBarcodeLinkInput{Barcode: "4099999123452", Market: "DE", FoodID: food.ID}
			case "POST /v1/nutrition/meals":
				body = model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry", Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}}
			case "PUT /v1/workouts/{id}/rpe":
				body = map[string]int{"session_rpe": 8}
			case "DELETE /v1/hydration/tags/{id}":
				path += "?revision=1"
			case "PATCH /v1/hydration/logs/{id}":
				body = map[string]int{"revision": 1, "volume_ml": 300}
			case "POST /v1/devices/{id}/push":
				body = model.PushRegistration{Token: strings.Repeat("ab", 32), Env: "sandbox", Locale: "en"}
			case "PUT /v1/me/status":
				body = map[string]string{"status": "sick"}
			case "PUT /v1/nutrition/goals":
				body = model.NutritionGoalInput{Targets: map[string]float64{"energy_kcal": 2000}}
			case "PATCH /v1/nutrition/meals/{id}":
				body = map[string]any{"revision": 1, "name": "Caller"}
			case "POST /v1/nutrition/foods/custom":
				body = map[string]any{"client_request_id": uuid.New(), "name": "Caller", "nutrients": []map[string]any{{"code": "energy_kcal", "amount": 200, "unit": "kcal", "reference_amount": 100, "reference_unit": "g"}}}
			case "POST /v1/hydration/logs":
				body = map[string]any{"client_log_id": uuid.New(), "tag_id": id, "volume_ml": 500, "drink_type": "water", "source": "nfc", "timezone": "UTC", "logged_at": at}
			case "PUT /v1/recovery/checkins/{date}":
				path, body = checkins+yesterday, night(yesterday, 4, 4)
			case "GET /v1/recovery/checkins/{date}", "DELETE /v1/recovery/checkins/{date}":
				path = checkins + yesterday
			case "POST /v1/exercises":
				body = trainExercise(id, "Caller")
			case "PATCH /v1/exercises/{id}":
				body = map[string]any{"name": "Caller"}
			case "PUT /v1/plans/{id}":
				body = trainPlan(id, "Caller")
			case "PUT /v1/sessions/{id}":
				body = trainSession(id, "Caller")
			case "POST /v1/behaviors":
				body = behaviorWrites()[1].body
			case "PATCH /v1/behaviors":
				body = behaviorWrites()[0].body
			case "PUT /v1/journal/{day}":
				path, body = journalSave()
			case "PUT /v1/hydration/tags/{id}", "POST /v1/hydration/tags/{id}/restore":
				body = map[string]any{"revision": 1, "name": "Caller", "volume_ml": 500, "drink_type": "water", "default_mode": "ask_half"}
			default:
				if method == "POST" || method == "PUT" || method == "PATCH" {
					body = map[string]any{}
				}
			}

			if w := r.do(uuid.Nil, method, path, body, "X-User-ID", owner.String()); w.Code != http.StatusUnauthorized {
				t.Fatalf("missing bearer: %d", w.Code)
			}
			// An old bearer cannot select the owner, even on routes whose feature
			// gates would otherwise hide the result. Account deletion permits retries.
			{
				want := http.StatusUnauthorized
				if pattern == "DELETE /v1/me" {
					want = http.StatusOK
				}
				deleted := r.account()
				if err := r.st.DeleteUser(t.Context(), deleted); err != nil {
					t.Fatal(err)
				}
				if res := r.do(deleted, method, path, body, "X-User-ID", owner.String()); res.Code != want {
					t.Fatalf("deleted caller: %d, want %d", res.Code, want)
				}
			}
			actor := r.account()
			w := r.do(actor, method, path, body, "X-User-ID", owner.String())
			if !isolationStatus(pattern, w.Code) {
				t.Errorf("unexpected authenticated response: %d", w.Code)
			}
			// Aggregate responses may contain neither identifiers nor names.
			switch pattern {
			case "GET /v1/me", "PATCH /v1/me":
				var who struct {
					ID uuid.UUID `json:"id"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &who); err != nil || who.ID != actor {
					t.Error("wrong account in profile response")
				}
			case "GET /v1/nutrition/daily", "GET /v1/hydration/daily":
				field := "meal_count"
				if pattern == "GET /v1/hydration/daily" {
					field = "total_ml"
				}
				var daily map[string]json.RawMessage
				if err := json.Unmarshal(w.Body.Bytes(), &daily); err != nil || string(daily[field]) != "0" {
					t.Error("expected empty totals for a new account")
				}
			}
			markers := []string{privateMarker, owner.String(), link.ID.String()}
			if method == "GET" {
				markers = append(markers, id.String(), food.ID.String(), meal.ID.String())
			}
			for _, marker := range markers {
				if strings.Contains(w.Body.String(), marker) {
					t.Error("response contains another account's data")
				}
			}
			if snapshot(t) != before {
				t.Fatal("request changed another account's rows")
			}
		})
	}
}

// Keep denials explicit. A fallback 404 or validation error must not silently
// replace a successful read or write. The external services are disabled here.
func isolationStatus(pattern string, status int) bool {
	switch pattern {
	case "POST /v1/me/apple-authorization", "POST /v1/app-attest/challenge", "POST /v1/app-attest/keys", "POST /v1/app-attest/token":
		return status == http.StatusNotImplemented
	case "POST /v1/me/connections/{provider}/confirm":
		return status == http.StatusBadRequest
	case "POST /v1/train/import":
		return status == http.StatusForbidden
	case "POST /v1/me/invite", "POST " + recognitionDraftPath + "/confirm":
		return status == http.StatusUnprocessableEntity
	case "POST /v1/exercises", "PUT /v1/plans/{id}", "PUT /v1/hydration/tags/{id}":
		return status == http.StatusConflict
	case "GET /v1/workouts/{id}", "PUT /v1/workouts/{id}/rpe", "DELETE /v1/workouts/{id}/rpe",
		"PATCH /v1/exercises/{id}", "DELETE /v1/exercises/{id}", "GET /v1/exercises/{id}/history",
		"GET /v1/plans/{id}", "DELETE /v1/plans/{id}", "POST /v1/plans/{id}/enroll",
		"GET /v1/sessions/{id}", "DELETE /v1/sessions/{id}", "POST /v1/sessions/{id}/complete",
		"GET /v1/nutrition/foods/{id}", "GET /v1/nutrition/foods/{id}/portions", "PUT /v1/nutrition/foods/{id}/favorite",
		"POST /v1/nutrition/foods/barcode/links",
		"POST /v1/nutrition/meals", "GET /v1/nutrition/meals/{id}", "PATCH /v1/nutrition/meals/{id}",
		"POST /v1/hydration/tags/{id}/restore", "GET /v1/hydration/tags/{id}", "PATCH /v1/hydration/logs/{id}",
		"GET /v1/recovery/checkins/{date}", "GET " + recognitionDraftPath:
		return status == http.StatusNotFound
	// Feature and policy gates in the test stack.
	case "POST /v1/me/connections/{provider}/start", "GET /v1/age", "GET /v1/me/plus/token",
		"POST /v1/me/plus/transactions", "PUT /v1/me/status", "POST /v1/me/ai-consent", "GET " + coachBriefPath,
		"POST /v1/nutrition/foods/submissions", "PUT /v1/nutrition/glucose", "GET /v1/nutrition/n2r/profile",
		"PUT /v1/nutrition/n2r/profile", "GET /v1/nutrition/guidance/current", "GET /v1/users/goal-profile",
		"PUT /v1/users/goal-profile", "PUT /v1/coaching/feedback/{date}", "GET /v1/coaching/daily-briefing", "POST " + recognitionImagePath:
		return status == http.StatusNotFound
	default:
		return status/100 == 2
	}
}

// These v1 endpoints are outside userPatterns. An app session alone cannot
// authorise a partner event or complete a provider callback.
func TestExternalRoutesDoNotTrustAppIdentity(t *testing.T) {
	r := newConnRig(t)
	actor := r.account()
	r.h.partners.secrets = map[string]string{"garmin": "fixture", "suunto": "fixture"}
	plus, _, _ := plusFixture(t)
	r.h.plusVerifier = plus.plusVerifier
	snapshot := ownerSnapshot(t, r, actor)
	before := snapshot(t)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/v1/webhooks/garmin", http.StatusUnauthorized},
		{"/v1/webhooks/suunto", http.StatusUnauthorized},
		{"/v1/webhooks/app-store", http.StatusBadRequest},
	} {
		w := r.do(actor, http.MethodPost, tc.path, "{}", "Content-Type", "application/json")
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.path, w.Code, tc.want)
		}
	}
	w := r.do(actor, http.MethodGet, "/v1/connect/garmin/callback", nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "ryft://connect/garmin?status="+model.CallbackExpired {
		t.Error("callback without state must expire without a ticket")
	}
	if snapshot(t) != before {
		t.Fatal("unverified provider request changed the app account")
	}
}
