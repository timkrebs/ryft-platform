package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestNutritionFoodListsRoute(t *testing.T) {
	rig := newNutritionRig(t)
	ctx := t.Context()
	a, b := rig.account(), rig.account()
	lists := nutritionPrefix + "/food-lists/"
	get := func(user uuid.UUID, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := rig.do(user, http.MethodGet, path, nil)
		if r.Code != want {
			t.Fatalf("GET %s: %d, want %d: %s", path, r.Code, want, r.Body)
		}
		return r
	}
	get(uuid.Nil, lists+"recent", http.StatusUnauthorized)
	// Flags off: the route is hidden, as on an older server.
	for _, kind := range []string{"recent", "favorites", "custom"} {
		get(a, lists+kind, http.StatusNotFound)
	}
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true, AllowUserIDs: []uuid.UUID{a, b}}); err != nil {
		t.Fatal(err)
	}
	decode := func(r *httptest.ResponseRecorder) model.FoodListPage {
		t.Helper()
		if cc := r.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("Cache-Control %q", cc)
		}
		var shape map[string]json.RawMessage
		if err := json.Unmarshal(r.Body.Bytes(), &shape); err != nil || len(shape) != 3 ||
			shape["kind"] == nil || shape["foods"] == nil || shape["next_cursor"] == nil {
			t.Fatalf("shape %s: %v", r.Body, err)
		}
		var page model.FoodListPage
		if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	for _, kind := range []string{"recent", "favorites", "custom"} {
		r := get(a, lists+kind, http.StatusOK)
		decode(r)
		if body := strings.TrimSpace(r.Body.String()); body != `{"kind":"`+kind+`","foods":[],"next_cursor":null}` {
			t.Fatalf("empty %s: %s", kind, body)
		}
	}
	for _, path := range []string{"Recent", "recents", "favourites", "other", "custom/extra"} {
		get(a, lists+path, http.StatusNotFound)
	}
	for _, query := range []string{"limit=0", "limit=51", "limit=-1", "limit=abc", "limit=", "limit=1.5", "language=x",
		"language=de_DE", "market=DEU", "market=1", "cursor=garbage", "cursor=" + strings.Repeat("A", 46)} {
		r := get(a, lists+"recent?"+query, http.StatusUnprocessableEntity)
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: no Cache-Control", query)
		}
	}
	// An unknown kind is 404 before the query is validated.
	get(a, lists+"other?limit=0", http.StatusNotFound)

	const marker = "private list marker 3317"
	ids := []uuid.UUID{}
	for i := range 2 {
		var food model.FoodDetail
		r := rig.do(a, http.MethodPost, nutritionPrefix+"/foods/custom", model.FoodCustomInput{ClientRequestID: uuid.New(), Name: marker + string(rune('a'+i))})
		if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &food) != nil {
			t.Fatalf("custom food: %d %s", r.Code, r.Body)
		}
		ids = append(ids, food.ID)
	}
	if r := rig.do(a, http.MethodPut, nutritionPrefix+"/foods/"+ids[0].String()+"/favorite", nil); r.Code != http.StatusNoContent {
		t.Fatalf("favourite: %d", r.Code)
	}
	first := decode(get(a, lists+"custom?limit=1&language=de-DE&market=de", http.StatusOK))
	if first.Kind != "custom" || len(first.Foods) != 1 || first.NextCursor == nil {
		t.Fatalf("first page %+v", first)
	}
	cursor := url.QueryEscape(*first.NextCursor)
	second := decode(get(a, lists+"custom?limit=1&cursor="+cursor, http.StatusOK))
	if len(second.Foods) != 1 || second.NextCursor != nil || second.Foods[0].ID == first.Foods[0].ID {
		t.Fatalf("second page %+v", second)
	}
	got := []uuid.UUID{first.Foods[0].ID, second.Foods[0].ID}
	if !slices.Contains(got, ids[0]) || !slices.Contains(got, ids[1]) {
		t.Fatalf("custom pages %v, want %v", got, ids)
	}
	// The cursor belongs to its account and kind.
	get(b, lists+"custom?limit=1&cursor="+cursor, http.StatusUnprocessableEntity)
	get(a, lists+"favorites?limit=1&cursor="+cursor, http.StatusUnprocessableEntity)
	favorites := decode(get(a, lists+"favorites", http.StatusOK))
	if len(favorites.Foods) != 1 || favorites.Foods[0].ID != ids[0] || favorites.Foods[0].Favorited == nil || !*favorites.Foods[0].Favorited ||
		favorites.Foods[0].Type != "custom" {
		t.Fatalf("favourites %+v", favorites)
	}
	for _, kind := range []string{"recent", "favorites", "custom"} {
		r := get(b, lists+kind, http.StatusOK)
		if page := decode(r); len(page.Foods) != 0 || strings.Contains(r.Body.String(), marker) {
			t.Fatalf("b %s leaked: %s", kind, r.Body)
		}
	}
	logs := rig.logs.String()
	// The access line logs the route pattern (…/food-lists/{kind}), never the path, the query or a value.
	for _, private := range []string{marker, ids[0].String(), ids[1].String(), *first.NextCursor, "food-lists/custom", "food-lists/other", "limit="} {
		if strings.Contains(logs, private) {
			t.Fatalf("API logs contain %q", private)
		}
	}
}
