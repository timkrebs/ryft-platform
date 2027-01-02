package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// P0 (D478): meals and drinks are written manually, each on its own, once a privacy version naming the purpose is in
// force and the account consented to it. The 2026-12-31 draft is put in force here only; config.env stays at
// 2026-12-17. Synthetic accounts only.
const (
	p0Draft     = "2026-12-31"
	p0Published = "2026-12-17"
	p0Day       = "2026-12-20"
	p0At        = p0Day + "T12:00:00Z"
)

// allowFlags enables each key for the acting pilot account (the store re-reads the purpose flags in the write tx, D478).
func allowFlags(t *testing.T, st *store.Store, user uuid.UUID, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
}

// closeFlag turns a flag off for everyone (the kill switch).
func closeFlag(t *testing.T, st *store.Store, key string) {
	t.Helper()
	if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: key}); err != nil {
		t.Fatal(err)
	}
}

// newPurposeRig is the nutrition rig with policy in force (the draft unless overridden) and the handler, so a test can
// move the policy or the consent mode between requests. The hydration naming list is the model's, not an override.
func newPurposeRig(t *testing.T, policy string) (*nutritionRig, *handler) {
	t.Helper()
	var h *handler
	rig := newNutritionRig(t, func(handler *handler) {
		h = handler
		h.beta.PrivacyPolicyVersion = policy
	})
	return rig, h
}

// withDiaryFlag runs seed with user as the only diary pilot, then puts the flag row back as it was (or removes it
// when there was none). A seed through a diary store write needs the flag (D478); the test's flag state must not move.
func withDiaryFlag(t *testing.T, st *store.Store, user uuid.UUID, seed func()) {
	t.Helper()
	ctx := context.Background()
	all, err := st.Flags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var saved *model.FeatureFlag
	for _, f := range all {
		if f.Key == model.FlagNutritionDiary {
			saved = &f
		}
	}
	open := model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true, AllowUserIDs: []uuid.UUID{user}}
	if _, _, err := st.PutFlag(ctx, open); err != nil {
		t.Fatal(err)
	}
	seed()
	if saved == nil {
		err = st.DeleteFlag(ctx, model.FlagNutritionDiary)
	} else {
		_, _, err = st.PutFlag(ctx, *saved)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// purposeFood is a private drink of 60 kcal per 100 ml; creating it needs a grant naming the diary (and, for the seed
// only, the diary flag).
func purposeFood(t *testing.T, rig *nutritionRig, user uuid.UUID) uuid.UUID {
	t.Helper()
	energy := 60.
	var food model.FoodDetail
	withDiaryFlag(t, rig.st, user, func() {
		var err error
		food, err = rig.st.CreateCustomFood(t.Context(), user, currentGrant(t, rig.st, user), model.FoodCustomInput{
			ClientRequestID: uuid.New(), Name: "P0 fixture drink",
			Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &energy, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "ml"}}})
		if err != nil {
			t.Fatal(err)
		}
	})
	return food.ID
}

func purposeMeal(request, food uuid.UUID, ml int) map[string]any {
	return map[string]any{"client_request_id": request, "consumed_at": p0At, "timezone": "UTC", "meal_type": "snack",
		"input_method": "manual_entry", "items": []map[string]any{{"food_id": food, "quantity": ml, "unit": "ml"}}}
}

func purposeDrink(id uuid.UUID, ml int) map[string]any {
	return map[string]any{"client_log_id": id, "volume_ml": ml, "drink_type": "water", "source": "manual",
		"timezone": "UTC", "logged_at": p0At}
}

func p0Count(t *testing.T, rig *nutritionRig, query string, args ...any) int {
	t.Helper()
	var n int
	if err := rig.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func p0Meals(t *testing.T, rig *nutritionRig, user uuid.UUID) int {
	t.Helper()
	return p0Count(t, rig, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`, user)
}

func p0Drinks(t *testing.T, rig *nutritionRig, user uuid.UUID) int {
	t.Helper()
	return p0Count(t, rig, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND deleted_at IS NULL`, user)
}

func p0Decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %T: %v (%d %s)", out, err, w.Code, w.Body)
	}
	return out
}

func p0Purposes(t *testing.T, rig *nutritionRig, user uuid.UUID) model.PurposeStates {
	t.Helper()
	w := rig.do(user, http.MethodGet, "/v1/config", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("config: %d %s", w.Code, w.Body)
	}
	cfg := p0Decode[model.RemoteConfig](t, w)
	if cfg.Purposes == nil {
		t.Fatal("config without purposes")
	}
	return *cfg.Purposes
}

// purposeExpect checks one response's status and, for 403 and 409 hydration, its code.
func purposeExpect(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status || code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
		t.Fatalf("got %d %s, want %d %s", w.Code, w.Body, status, code)
	}
}

func p0Kcal(t *testing.T, rig *nutritionRig, user uuid.UUID) (meals int, kcal float64) {
	t.Helper()
	w := rig.do(user, http.MethodGet, nutritionPrefix+"/daily?date="+p0Day, nil)
	purposeExpect(t, w, http.StatusOK, "")
	day := p0Decode[model.NutritionDaily](t, w)
	return day.Meals, day.Nutrients["energy_kcal"].KnownSubtotal
}

func p0Water(t *testing.T, rig *nutritionRig, user uuid.UUID) model.HydrationDay {
	t.Helper()
	w := rig.do(user, http.MethodGet, hydrationPrefix+"/daily?date="+p0Day, nil)
	purposeExpect(t, w, http.StatusOK, "")
	return p0Decode[model.HydrationDay](t, w)
}

// The status in GET /v1/config and the write routes come from one predicate per purpose (D478). Without a database:
// the write state's table, and diaryWrite and admitHydrationWrite admit exactly when it is open.
func TestPurposeWriteStateTable(t *testing.T) {
	grant := func(v string) *model.Consent { return &model.Consent{PolicyVersion: v, ID: 1} }
	for _, tc := range []struct {
		name             string
		policy           string
		consent          *model.Consent
		mode             config.Mode
		diary, hydration string
	}{
		{"published text names neither", p0Published, grant(p0Published), config.ModeOn, model.PurposeWriteNotSupported, model.PurposeWriteNotSupported},
		{"published text, mode off", p0Published, nil, config.ModeOff, model.PurposeWriteNotSupported, model.PurposeWriteNotSupported},
		{"draft, current grant", p0Draft, grant(p0Draft), config.ModeOn, model.PurposeWriteOpen, model.PurposeWriteOpen},
		{"draft, current grant, warn", p0Draft, grant(p0Draft), config.ModeWarn, model.PurposeWriteOpen, model.PurposeWriteOpen},
		{"draft, stale grant", p0Draft, grant(p0Published), config.ModeOn, model.PurposeWriteConsentRequired, model.PurposeWriteConsentRequired},
		{"draft, stale grant, warn counts as on", p0Draft, grant(p0Published), config.ModeWarn, model.PurposeWriteConsentRequired, model.PurposeWriteConsentRequired},
		{"draft, no grant", p0Draft, nil, config.ModeOn, model.PurposeWriteConsentRequired, model.PurposeWriteConsentRequired},
		// Under CONSENT_ENFORCE=off hydration admits every account; the diary still needs a grant naming it (main).
		{"draft, no grant, mode off", p0Draft, nil, config.ModeOff, model.PurposeWriteConsentRequired, model.PurposeWriteOpen},
		{"draft, stale grant, mode off", p0Draft, grant(p0Published), config.ModeOff, model.PurposeWriteConsentRequired, model.PurposeWriteOpen},
		{"draft, older naming grant, mode off", p0Draft, grant("2026-12-08"), config.ModeOff, model.PurposeWriteOpen, model.PurposeWriteOpen},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &handler{beta: config.Beta{Consent: tc.mode, PrivacyPolicyVersion: tc.policy}}
			u := model.User{ID: uuid.New(), Consent: tc.consent}
			if got := h.diaryWriteState(u); got != tc.diary {
				t.Errorf("diary write = %s, want %s", got, tc.diary)
			}
			if got := h.hydrationWriteState(u); got != tc.hydration {
				t.Errorf("hydration write = %s, want %s", got, tc.hydration)
			}
			r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(auth.WithUser(context.Background(), u))
			w := httptest.NewRecorder()
			admitted := false
			h.diaryWrite(func(http.ResponseWriter, *http.Request) { admitted = true })(w, r)
			if admitted != (tc.diary == model.PurposeWriteOpen) || !admitted && (w.Code != 403 || !strings.Contains(w.Body.String(), model.CodeConsentRequired)) {
				t.Errorf("diary gate admitted=%t %d, state %s", admitted, w.Code, tc.diary)
			}
			w = httptest.NewRecorder()
			admitted = h.admitHydrationWrite(w, r)
			if admitted != (tc.hydration == model.PurposeWriteOpen) || !admitted && (w.Code != 403 || !strings.Contains(w.Body.String(), model.CodeConsentRequired)) {
				t.Errorf("hydration gate admitted=%t %d, state %s", admitted, w.Code, tc.hydration)
			}
		})
	}
	if s := model.PurposeStateOf(false, model.PurposeWriteOpen); s.Read || s.Write != model.PurposeWriteOff {
		t.Errorf("flag off: %+v", s)
	}
}

// Every combination of flag × policy × consent × consent mode, through the real routes: the config's write is open
// iff the route writes (201), consent_required or not_supported iff it answers 403 consent_required, off iff 404.
func TestPurposeStatusMatchesWriteRoutes(t *testing.T) {
	rig, h := newPurposeRig(t, p0Draft)

	for _, policy := range []string{p0Draft, p0Published} {
		for _, mode := range []config.Mode{config.ModeOff, config.ModeWarn, config.ModeOn} {
			for _, consent := range []string{"none", "withdrawn", "old", "current"} {
				for _, flagOn := range []bool{false, true} {
					for _, diary := range []bool{true, false} {
						name := fmt.Sprintf("%s/%s/%s/flag=%t/diary=%t", policy, mode, consent, flagOn, diary)
						h.beta.PrivacyPolicyVersion, h.beta.Consent, h.st.PrivacyPolicyVersion = policy, mode, policy
						user := rig.account(true)
						old := "2026-12-08"
						if policy == p0Draft {
							old = p0Published
						}
						version := "" // the account's current consent
						switch consent {
						case "withdrawn":
							if err := rig.st.GrantConsent(t.Context(), user, policy, nil); err != nil {
								t.Fatal(err)
							}
							if err := rig.st.RevokeConsent(t.Context(), user); err != nil {
								t.Fatal(err)
							}
						case "old":
							version = old
						case "current":
							version = policy
						}
						food := uuid.New() // refused writes never reach the food
						if version != "" {
							if err := rig.st.GrantConsent(t.Context(), user, version, nil); err != nil {
								t.Fatal(err)
							}
							if version == p0Draft {
								food = purposeFood(t, rig, user)
							}
						}
						key, path, body, names := model.FlagHydration, hydrationPrefix+"/logs", purposeDrink(uuid.New(), 250), model.NamesHydration
						if diary {
							key, path, body, names = model.FlagNutritionDiary, nutritionPrefix+"/meals", purposeMeal(uuid.New(), food, 250), model.NamesFoodDiary
						}
						if flagOn {
							allowFlags(t, rig.st, user, key)
						}
						// The rule written out once more, independently of the handler.
						want := model.PurposeWriteOpen
						switch {
						case !flagOn:
							want = model.PurposeWriteOff
						case !names(policy):
							want = model.PurposeWriteNotSupported
						case diary && (version == "" || !model.NamesFoodDiary(version) || mode != config.ModeOff && version != policy):
							want = model.PurposeWriteConsentRequired
						case !diary && mode != config.ModeOff && version != policy:
							want = model.PurposeWriteConsentRequired
						}
						states := p0Purposes(t, rig, user)
						state := states.Hydration
						if diary {
							state = states.FoodDiary
						}
						if state.Read != flagOn || state.Write != want {
							t.Errorf("%s: config %+v, want read=%t write=%s", name, state, flagOn, want)
						}
						w := rig.do(user, http.MethodPost, path, body)
						var status int
						switch state.Write {
						case model.PurposeWriteOpen:
							status = http.StatusCreated
						case model.PurposeWriteConsentRequired, model.PurposeWriteNotSupported:
							status = http.StatusForbidden
						case model.PurposeWriteOff:
							status = http.StatusNotFound
						}
						if w.Code != status || status == http.StatusForbidden && !strings.Contains(w.Body.String(), `"code":"consent_required"`) {
							t.Errorf("%s: route %d %s, config says %s", name, w.Code, w.Body, state.Write)
						}
						stored := p0Meals(t, rig, user) + p0Drinks(t, rig, user)
						if stored != 0 != (w.Code == http.StatusCreated) {
							t.Errorf("%s: %d rows after %d", name, stored, w.Code)
						}
					}
				}
			}
		}
	}
}

// With 2026-12-17 in force and the flags on, both writes are 403 and nothing is stored; config says not_supported.
func TestP0PublishedPolicyRefusesBothWrites(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Published)
	user := rig.account()
	allowFlags(t, rig.st, user, model.FlagNutritionDiary, model.FlagHydration)
	for _, s := range []model.PurposeState{p0Purposes(t, rig, user).FoodDiary, p0Purposes(t, rig, user).Hydration} {
		if !s.Read || s.Write != model.PurposeWriteNotSupported {
			t.Fatalf("config: %+v", s)
		}
	}
	purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), uuid.New(), 250)), 403, model.CodeConsentRequired)
	purposeExpect(t, rig.do(user, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(uuid.New(), 250)), 403, model.CodeConsentRequired)
	if meals, kcal := p0Kcal(t, rig, user); meals != 0 || kcal != 0 || p0Meals(t, rig, user) != 0 {
		t.Fatal("a refused meal moved the day")
	}
	if day := p0Water(t, rig, user); day.TotalML != 0 || day.LogCount != 0 || p0Drinks(t, rig, user) != 0 {
		t.Fatal("a refused drink moved the day")
	}
}

// Each route opens and closes on its own flag: no flags, water only, meals only (cohort or pilot), both.
func TestP0PurposesOpenIndependently(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	type account struct {
		name         string
		meals, water bool
		mealFlag     string
	}
	accounts := []account{{"neither", false, false, ""}, {"water only", false, true, ""},
		{"meals only", true, false, model.FlagNutritionDiary}, {"meals by the pilot", true, false, model.FlagNutrition},
		{"both", true, true, model.FlagNutritionDiary}}
	for _, a := range accounts {
		t.Run(a.name, func(t *testing.T) {
			user := rig.account()
			if a.meals {
				allowFlags(t, rig.st, user, a.mealFlag)
			}
			if a.water {
				allowFlags(t, rig.st, user, model.FlagHydration)
			}
			states := p0Purposes(t, rig, user)
			for _, c := range []struct {
				open  bool
				state model.PurposeState
				path  string
				body  map[string]any
			}{
				{a.meals, states.FoodDiary, nutritionPrefix + "/meals", purposeMeal(uuid.New(), purposeFood(t, rig, user), 250)},
				{a.water, states.Hydration, hydrationPrefix + "/logs", purposeDrink(uuid.New(), 250)},
			} {
				want, status := model.PurposeState{Write: model.PurposeWriteOff}, http.StatusNotFound
				if c.open {
					want, status = model.PurposeState{Read: true, Write: model.PurposeWriteOpen}, http.StatusCreated
				}
				if c.state != want {
					t.Errorf("%s: config %+v, want %+v", c.path, c.state, want)
				}
				purposeExpect(t, rig.do(user, http.MethodPost, c.path, c.body), status, "")
			}
			if got, want := p0Meals(t, rig, user), map[bool]int{true: 1}[a.meals]; got != want {
				t.Errorf("meals %d, want %d", got, want)
			}
			if got, want := p0Drinks(t, rig, user), map[bool]int{true: 1}[a.water]; got != want {
				t.Errorf("drinks %d, want %d", got, want)
			}
		})
	}
}

// Missing and stale consent refuse both writes; a later grant does not replay them (nothing was stored).
func TestP0ConsentMissingStaleAndLaterGrant(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	missing, stale := rig.account(true), rig.account(true)
	if err := rig.st.GrantConsent(t.Context(), stale, p0Published, nil); err != nil {
		t.Fatal(err)
	}
	for _, user := range []uuid.UUID{missing, stale} {
		allowFlags(t, rig.st, user, model.FlagNutritionDiary, model.FlagHydration)
		states := p0Purposes(t, rig, user)
		if states.FoodDiary.Write != model.PurposeWriteConsentRequired || states.Hydration.Write != model.PurposeWriteConsentRequired {
			t.Fatalf("config: %+v", states)
		}
		meal, drink := uuid.New(), uuid.New()
		purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(meal, uuid.New(), 250)), 403, model.CodeConsentRequired)
		purposeExpect(t, rig.do(user, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(drink, 250)), 403, model.CodeConsentRequired)
		if err := rig.st.GrantConsent(t.Context(), user, p0Draft, nil); err != nil {
			t.Fatal(err)
		}
		if p0Meals(t, rig, user) != 0 || p0Drinks(t, rig, user) != 0 ||
			p0Count(t, rig, `SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1`, user) != 0 {
			t.Fatal("the grant replayed a refused write")
		}
		if meals, _ := p0Kcal(t, rig, user); meals != 0 || p0Water(t, rig, user).LogCount != 0 {
			t.Fatal("the grant moved the day")
		}
		// The same ids are new to the server: the app sends them again itself.
		purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(meal, purposeFood(t, rig, user), 250)), 201, "")
		purposeExpect(t, rig.do(user, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(drink, 250)), 201, "")
	}
}

// p0DuringBody runs hook while the handler reads the request body: after the route's gates admitted the write and
// before the store's transaction.
func p0DuringBody(t *testing.T, rig *nutritionRig, user uuid.UUID, method, path string, body any, hook func()) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	payload := strings.NewReader(string(raw))
	r := httptest.NewRequest(method, path, nil)
	r.ContentLength = int64(payload.Len())
	done := false
	r.Body = io.NopCloser(hydrationReadFunc(func(p []byte) (int, error) {
		if !done {
			done = true
			hook()
		}
		return payload.Read(p)
	}))
	r.Header.Set("Authorization", "Bearer "+user.String())
	w := httptest.NewRecorder()
	rig.srv.ServeHTTP(w, r)
	return w
}

// A withdrawal after admission refuses the write in the store (403, nothing stored); a flag switched off after
// admission is caught by the re-read in the write transaction (404, nothing stored).
func TestP0ChangesDuringTheWrite(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	for _, tc := range []struct {
		name   string
		key    string
		path   string
		status int
		code   string
		change func(uuid.UUID)
	}{
		{"meal, consent withdrawn", model.FlagNutritionDiary, nutritionPrefix + "/meals", 403, model.CodeConsentRequired,
			func(u uuid.UUID) {
				if err := rig.st.RevokeConsent(context.Background(), u); err != nil {
					t.Error(err)
				}
			}},
		{"drink, consent withdrawn", model.FlagHydration, hydrationPrefix + "/logs", 403, model.CodeConsentRequired,
			func(u uuid.UUID) {
				if err := rig.st.RevokeConsent(context.Background(), u); err != nil {
					t.Error(err)
				}
			}},
		{"meal, flag off", model.FlagNutritionDiary, nutritionPrefix + "/meals", 404, "", nil},
		{"drink, flag off", model.FlagHydration, hydrationPrefix + "/logs", 404, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := rig.account()
			allowFlags(t, rig.st, user, tc.key)
			body := purposeDrink(uuid.New(), 250)
			if tc.key == model.FlagNutritionDiary {
				body = purposeMeal(uuid.New(), purposeFood(t, rig, user), 250)
			}
			change := tc.change
			if change == nil {
				change = func(uuid.UUID) {
					if _, _, err := rig.st.PutFlag(context.Background(), model.FeatureFlag{Key: tc.key}); err != nil {
						t.Error(err)
					}
				}
			}
			w := p0DuringBody(t, rig, user, http.MethodPost, tc.path, body, func() { change(user) })
			purposeExpect(t, w, tc.status, tc.code)
			if p0Meals(t, rig, user) != 0 || p0Drinks(t, rig, user) != 0 ||
				p0Count(t, rig, `SELECT count(*) FROM hydration_sync_state WHERE user_id=$1`, user) != 0 {
				t.Fatal("a refused write left a row")
			}
		})
	}
	// A patch whose flag closes during the write keeps the stored revision.
	user := rig.account()
	allowFlags(t, rig.st, user, model.FlagNutritionDiary, model.FlagHydration)
	meal := p0Decode[model.NutritionMeal](t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), purposeFood(t, rig, user), 250)))
	drink := uuid.New()
	purposeExpect(t, rig.do(user, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(drink, 250)), 201, "")
	for _, c := range []struct {
		key, path string
		body      map[string]any
	}{
		{model.FlagNutritionDiary, nutritionPrefix + "/meals/" + meal.ID.String(), map[string]any{"revision": 1, "notes": "late"}},
		{model.FlagHydration, hydrationPrefix + "/logs/" + drink.String(), map[string]any{"revision": 1, "volume_ml": 300}},
	} {
		w := p0DuringBody(t, rig, user, http.MethodPatch, c.path, c.body, func() {
			if _, _, err := rig.st.PutFlag(context.Background(), model.FeatureFlag{Key: c.key}); err != nil {
				t.Error(err)
			}
		})
		purposeExpect(t, w, 404, "")
	}
	if p0Count(t, rig, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1 AND revision=1 AND coalesce(notes,'')=''`, user) != 1 ||
		p0Count(t, rig, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND revision=1 AND volume_ml=250`, user) != 1 {
		t.Fatal("a refused patch overwrote the stored record")
	}
}

// The custom-food and goals writes re-read the diary flag in their transaction too: closed after admission, the
// store's ErrPurposeOff is answered 404 (not 500) and nothing is stored.
func TestP0DiaryCatalogWritesFlagClosedDuringWrite(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	for _, tc := range []struct {
		name, method, path, rows string
		body                     map[string]any
	}{
		{"custom food", http.MethodPost, nutritionPrefix + "/foods/custom", `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`,
			map[string]any{"client_request_id": uuid.New(), "name": "P0 refused food"}},
		{"goals", http.MethodPut, nutritionPrefix + "/goals", `SELECT count(*) FROM nutrition.goal_revisions WHERE user_id=$1`,
			map[string]any{"revision": 0, "targets": map[string]float64{"energy_kcal": 2000}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := rig.account()
			allowFlags(t, rig.st, user, model.FlagNutritionDiary)
			w := p0DuringBody(t, rig, user, tc.method, tc.path, tc.body, func() {
				if _, _, err := rig.st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagNutritionDiary}); err != nil {
					t.Error(err)
				}
			})
			purposeExpect(t, w, http.StatusNotFound, "")
			if n := p0Count(t, rig, tc.rows, user); n != 0 {
				t.Fatalf("%d rows after a refused write", n)
			}
		})
	}
}

// Repeats are stored once; the same id with another payload is 409; a stale revision is 409 and overwrites nothing;
// a delete twice is two 204s; a late repeat after the delete does not bring the record back.
func TestP0RepeatsConflictsAndDeletes(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	user := rig.account()
	allowFlags(t, rig.st, user, model.FlagNutritionDiary, model.FlagHydration)
	food := purposeFood(t, rig, user)

	// Meals: 250 ml at 60 kcal per 100 ml is 150 kcal, counted once.
	request := uuid.New()
	first := rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(request, food, 250))
	purposeExpect(t, first, 201, "")
	purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(request, food, 250)), 200, "")
	meal := p0Decode[model.NutritionMeal](t, first)
	if meals, kcal := p0Kcal(t, rig, user); meals != 1 || kcal != 150 || p0Meals(t, rig, user) != 1 {
		t.Fatalf("after the repeat: %d meals, %g kcal", meals, kcal)
	}
	purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(request, food, 300)), 409, "")
	mealPath := nutritionPrefix + "/meals/" + meal.ID.String()
	purposeExpect(t, rig.do(user, http.MethodPatch, mealPath, `{"revision":1,"notes":"first"}`), 200, "")
	purposeExpect(t, rig.do(user, http.MethodPatch, mealPath, `{"revision":1,"notes":"stale"}`), 409, "")
	if got := p0Decode[model.NutritionMeal](t, rig.do(user, http.MethodGet, mealPath, nil)); got.Revision != 2 || got.Notes != "first" {
		t.Fatalf("stale patch overwrote: revision %d", got.Revision)
	}
	if meals, kcal := p0Kcal(t, rig, user); meals != 1 || kcal != 150 {
		t.Fatalf("after the conflicts: %d meals, %g kcal", meals, kcal)
	}
	purposeExpect(t, rig.do(user, http.MethodDelete, mealPath, nil), 204, "")
	purposeExpect(t, rig.do(user, http.MethodDelete, mealPath, nil), 204, "")
	// main keeps the request key after the delete (DeleteNutritionMeal), so a late repeat is 409, not a new meal.
	purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(request, food, 250)), 409, "")
	if meals, kcal := p0Kcal(t, rig, user); meals != 0 || kcal != 0 || p0Meals(t, rig, user) != 0 {
		t.Fatal("a late repeat brought the meal back")
	}

	// Water: the same client_log_id twice is 250 ml once.
	drink := uuid.New()
	logs, logPath := hydrationPrefix+"/logs", hydrationPrefix+"/logs/"+drink.String()
	purposeExpect(t, rig.do(user, http.MethodPost, logs, purposeDrink(drink, 250)), 201, "")
	purposeExpect(t, rig.do(user, http.MethodPost, logs, purposeDrink(drink, 250)), 200, "")
	if day := p0Water(t, rig, user); day.VolumeML != 250 || day.TotalML != 250 || day.LogCount != 1 || p0Drinks(t, rig, user) != 1 {
		t.Fatalf("after the repeat: %+v", day)
	}
	purposeExpect(t, rig.do(user, http.MethodPost, logs, purposeDrink(drink, 300)), 409, model.CodeHydrationConflict)
	purposeExpect(t, rig.do(user, http.MethodPatch, logPath, `{"revision":1,"volume_ml":300}`), 200, "")
	purposeExpect(t, rig.do(user, http.MethodPatch, logPath, `{"revision":1,"volume_ml":999}`), 409, model.CodeRevisionConflict)
	if day := p0Water(t, rig, user); day.VolumeML != 300 || day.LogCount != 1 {
		t.Fatalf("stale patch overwrote: %+v", day)
	}
	purposeExpect(t, rig.do(user, http.MethodDelete, logPath, nil), 204, "")
	purposeExpect(t, rig.do(user, http.MethodDelete, logPath, nil), 204, "")
	purposeExpect(t, rig.do(user, http.MethodPost, logs, purposeDrink(drink, 250)), 409, model.CodeHydrationConflict)
	if day := p0Water(t, rig, user); day.TotalML != 0 || day.LogCount != 0 || p0Drinks(t, rig, user) != 0 {
		t.Fatalf("a late repeat brought the drink back: %+v", day)
	}
}

// Account B never sees A's meal or drink; B's own export and DELETE work; deletes and exports work with the flag off.
func TestP0AccountSwitch(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	a, b := rig.account(), rig.account()
	allowFlags(t, rig.st, a, model.FlagNutritionDiary, model.FlagHydration)
	meal := p0Decode[model.NutritionMeal](t, rig.do(a, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), purposeFood(t, rig, a), 250)))
	drink := uuid.New()
	purposeExpect(t, rig.do(a, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(drink, 250)), 201, "")
	mealPath, logPath := nutritionPrefix+"/meals/"+meal.ID.String(), hydrationPrefix+"/logs/"+drink.String()

	allowFlags(t, rig.st, b, model.FlagNutritionDiary, model.FlagHydration)
	previous := p0Purposes(t, rig, a)
	if previous.FoodDiary.Write != model.PurposeWriteOff || previous.Hydration.Write != model.PurposeWriteOff {
		t.Fatal("previous pilot still admitted after reassignment")
	}
	purposeExpect(t, rig.do(a, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(uuid.New(), 250)), 404, "")
	purposeExpect(t, rig.do(a, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), uuid.New(), 250)), 404, "")
	purposeExpect(t, rig.do(b, http.MethodGet, mealPath, nil), 404, "")
	purposeExpect(t, rig.do(b, http.MethodPatch, mealPath, `{"revision":1,"notes":"b"}`), 404, "")
	purposeExpect(t, rig.do(b, http.MethodPatch, logPath, `{"revision":1,"volume_ml":300}`), 404, "")
	list := rig.do(b, http.MethodGet, nutritionPrefix+"/meals?from="+p0Day+"&to="+p0Day, nil)
	purposeExpect(t, list, 200, "")
	if page := p0Decode[model.NutritionMealPage](t, list); len(page.Meals) != 0 {
		t.Fatal("B lists A's meal")
	}
	changes := rig.do(b, http.MethodGet, hydrationPrefix+"/changes", nil)
	purposeExpect(t, changes, 200, "")
	if page := p0Decode[model.HydrationChanges](t, changes); len(page.Logs) != 0 {
		t.Fatal("B lists A's drink")
	}
	if meals, _ := p0Kcal(t, rig, b); meals != 0 || p0Water(t, rig, b).LogCount != 0 {
		t.Fatal("A's records count in B's day")
	}
	// B's deletes of A's ids are no-ops for A.
	purposeExpect(t, rig.do(b, http.MethodDelete, mealPath, nil), 204, "")
	purposeExpect(t, rig.do(b, http.MethodDelete, logPath, nil), 204, "")
	if p0Meals(t, rig, a) != 1 || p0Drinks(t, rig, a) != 1 {
		t.Fatal("B's delete reached A's records")
	}
	// B's own record, export and delete.
	own := p0Decode[model.NutritionMeal](t, rig.do(b, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), purposeFood(t, rig, b), 250)))
	export := rig.do(b, http.MethodGet, nutritionDiaryExportPath, nil)
	purposeExpect(t, export, 200, "")
	if page := p0Decode[model.NutritionMealExportPage](t, export); len(page.Meals) != 1 || page.Meals[0].ID != own.ID {
		t.Fatal("B's export is not B's own")
	}
	water := rig.do(b, http.MethodGet, hydrationExportPath, nil)
	purposeExpect(t, water, 200, "")
	for _, l := range p0Decode[model.HydrationExportPage](t, water).Logs {
		if l.ClientLogID == drink && l.VolumeML != nil {
			t.Fatal("B's hydration export holds A's drink")
		}
	}
	purposeExpect(t, rig.do(b, http.MethodDelete, nutritionPrefix+"/meals/"+own.ID.String(), nil), 204, "")

	// With both flags off for everyone, A still exports and erases.
	closeFlag(t, rig.st, model.FlagNutritionDiary)
	closeFlag(t, rig.st, model.FlagHydration)
	purposeExpect(t, rig.do(a, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), uuid.New(), 250)), 404, "")
	purposeExpect(t, rig.do(a, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(uuid.New(), 250)), 404, "")
	for _, path := range []string{nutritionDiaryExportPath, hydrationExportPath} {
		purposeExpect(t, rig.do(a, http.MethodGet, path, nil), 200, "")
	}
	purposeExpect(t, rig.do(a, http.MethodDelete, mealPath, nil), 204, "")
	purposeExpect(t, rig.do(a, http.MethodDelete, logPath, nil), 204, "")
	if p0Meals(t, rig, a) != 0 || p0Drinks(t, rig, a) != 0 {
		t.Fatal("erasure with the flags off left a record")
	}
}

// No Plus anywhere: an account without Plus, with plus.enabled off and without any AI consent writes both.
func TestP0WritesNeedNoPlusAndNoAI(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	user := rig.account()
	closeFlag(t, rig.st, model.FlagPlusEnabled)
	allowFlags(t, rig.st, user, model.FlagNutritionDiary, model.FlagHydration)
	// A new account may carry an undecided AI row (choice NULL); what must be absent is a grant of either.
	ai := p0Count(t, rig, `SELECT count(*) FROM ai_consents WHERE user_id=$1 AND choice = 'granted'`, user)
	plus := p0Count(t, rig, `SELECT count(*) FROM plus_grants WHERE user_id=$1 AND ended_at IS NULL`, user)
	if ai != 0 || plus != 0 {
		t.Fatalf("fixture account has %d AI grants and %d current Plus grants, want none", ai, plus)
	}
	states := p0Purposes(t, rig, user)
	if states.FoodDiary.Write != model.PurposeWriteOpen || states.Hydration.Write != model.PurposeWriteOpen {
		t.Fatalf("config: %+v", states)
	}
	purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), purposeFood(t, rig, user), 250)), 201, "")
	purposeExpect(t, rig.do(user, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(uuid.New(), 250)), 201, "")
}

// Stored rows from before D483 must not open either purpose when the draft is served.
func TestP0InvalidPilotRowsKeepBothPurposesClosed(t *testing.T) {
	rig, _ := newPurposeRig(t, p0Draft)
	a, b := rig.account(), rig.account()
	for _, row := range []model.FeatureFlag{
		{Enabled: true, RolloutPct: 100},
		{Enabled: true, AllowUserIDs: []uuid.UUID{a, b}},
		{Enabled: true, AllowUserIDs: []uuid.UUID{a, a}},
	} {
		for _, key := range []string{model.FlagNutritionDiary, model.FlagHydration} {
			row.Key = key
			if _, _, err := rig.st.PutFlag(t.Context(), row); err != nil {
				t.Fatal(err)
			}
		}
		for _, user := range []uuid.UUID{a, b} {
			states := p0Purposes(t, rig, user)
			off := model.PurposeState{Write: model.PurposeWriteOff}
			if states.FoodDiary != off || states.Hydration != off {
				t.Fatal("invalid pilot row admitted an account")
			}
			purposeExpect(t, rig.do(user, http.MethodPost, nutritionPrefix+"/meals", purposeMeal(uuid.New(), uuid.New(), 250)), 404, "")
			purposeExpect(t, rig.do(user, http.MethodPost, hydrationPrefix+"/logs", purposeDrink(uuid.New(), 250)), 404, "")
			if p0Meals(t, rig, user) != 0 || p0Drinks(t, rig, user) != 0 {
				t.Fatal("invalid pilot row allowed a write")
			}
		}
	}
}
