package store

import (
	"bytes"
	"encoding/base64"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

var fixtureChicken = uuid.MustParse("a7e40c6e-bfb4-47eb-ad64-aea61136db03")

var foodListKindNames = []string{model.FoodListRecent, model.FoodListFavorites, model.FoodListCustom}

// The cursor round-trips only for the account and the kind it was issued for (no Postgres needed).
func TestFoodListCursor(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	recent := foodListKinds[model.FoodListRecent].tag
	favorites := foodListKinds[model.FoodListFavorites].tag
	cursor := encodeFoodListCursor(a, recent, 40)
	offset, ok := decodeFoodListCursor(a, recent, cursor)
	if !ok || offset != 40 {
		t.Fatalf("round trip: %d %v", offset, ok)
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(raw) != foodListCursorLen {
		t.Fatalf("cursor bytes: %d %v", len(raw), err)
	}
	flip := func(i int) string {
		b := bytes.Clone(raw)
		b[i] ^= 1
		return base64.RawURLEncoding.EncodeToString(b)
	}
	for name, tc := range map[string]struct {
		user   uuid.UUID
		kind   byte
		cursor string
	}{
		"another account":   {b, recent, cursor},
		"another kind":      {a, favorites, cursor},
		"empty":             {a, recent, ""},
		"garbage":           {a, recent, "not a cursor"},
		"padded":            {a, recent, base64.URLEncoding.EncodeToString(raw)},
		"standard alphabet": {a, recent, strings.NewReplacer("-", "+", "_", "/").Replace(cursor) + "+"},
		"truncated":         {a, recent, cursor[:len(cursor)-2]},
		"extended":          {a, recent, cursor + "AA"},
		"long":              {a, recent, strings.Repeat("A", 4096)},
		"version":           {a, recent, flip(0)},
		"kind byte":         {a, recent, flip(1)},
		"offset":            {a, recent, flip(5)},
		"tag":               {a, recent, flip(13)},
	} {
		if _, ok := decodeFoodListCursor(tc.user, tc.kind, tc.cursor); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	// A cursor with a valid tag but an offset beyond the bound, or zero, is refused before SQL.
	for _, offset := range []int{0, foodListMaxOffset + 1} {
		if _, ok := decodeFoodListCursor(a, recent, encodeFoodListCursor(a, recent, offset)); ok {
			t.Fatalf("offset %d accepted", offset)
		}
	}
	if _, ok := decodeFoodListCursor(a, recent, encodeFoodListCursor(a, recent, foodListMaxOffset)); !ok {
		t.Fatal("the deepest offset refused")
	}
	// The cursor holds nothing of the diary: 14 bytes, version, kind, offset and tag.
	if len(raw) != 14 || raw[0] != foodListCursorVersion || raw[1] != recent {
		t.Fatalf("cursor layout: %x", raw)
	}
	// Non-canonical trailing bits decode to the same bytes but are not the issued string.
	last := cursor[len(cursor)-1]
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	pos := strings.IndexByte(alphabet, last)
	if alt := cursor[:len(cursor)-1] + string(alphabet[pos^1]); alt != cursor {
		if _, ok := decodeFoodListCursor(a, recent, alt); ok {
			t.Fatal("non-canonical encoding accepted")
		}
	}
}

func foodListPage(t *testing.T, st *Store, user uuid.UUID, q model.FoodListQuery) model.FoodListPage {
	t.Helper()
	page, err := st.FoodList(t.Context(), user, q)
	if err != nil {
		t.Fatalf("%+v: %v", q, err)
	}
	if page.Kind != q.Kind || page.Foods == nil {
		t.Fatalf("%+v: kind %q foods %v", q, page.Kind, page.Foods)
	}
	return page
}

// walkFoodList reads every page of a list and checks the page contract on the way.
func walkFoodList(t *testing.T, st *Store, user uuid.UUID, kind string, limit int) []uuid.UUID {
	t.Helper()
	ids := []uuid.UUID{}
	q := model.FoodListQuery{Kind: kind, Limit: limit}
	for range 200 {
		page := foodListPage(t, st, user, q)
		for _, f := range page.Foods {
			ids = append(ids, f.ID)
		}
		if page.NextCursor == nil {
			return ids
		}
		if len(page.Foods) != limit {
			t.Fatalf("%s: a page with a next cursor holds %d of %d", kind, len(page.Foods), limit)
		}
		q.Cursor = *page.NextCursor
	}
	t.Fatalf("%s: the cursor never ended", kind)
	return nil
}

func foodListByID(t *testing.T, st *Store, user uuid.UUID, kind, language string) map[uuid.UUID]model.FoodSummary {
	t.Helper()
	out := map[uuid.UUID]model.FoodSummary{}
	for _, f := range foodListPage(t, st, user, model.FoodListQuery{Kind: kind, Language: language, Limit: 50}).Foods {
		out[f.ID] = f
	}
	return out
}

func listCatalogFood(t *testing.T, root *pgxpool.Pool, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO nutrition.foods(id,canonical_name,food_type,quality) VALUES ($1,$2,'generic','source_reported')`, []any{id, name}},
		{`INSERT INTO nutrition.food_sources(id,food_id,provider,external_id,dataset_version,license_identifier)
			VALUES ($1,$1,'ryft',$2,'list-test','RYFT')`, []any{id, id.String()}},
		{`INSERT INTO nutrition.food_names(food_id,source_id,language,label,normalized) VALUES ($1,$1,'en',$2,$3)`,
			[]any{id, name, nutrition.Normalize(name)}},
	} {
		if _, err := root.Exec(t.Context(), s.sql, s.args...); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func listCustomFood(t *testing.T, st *Store, user uuid.UUID, grant *model.Consent, name string) uuid.UUID {
	t.Helper()
	kcal := 120.
	food, err := st.CreateCustomFood(t.Context(), user, grant, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: name,
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &kcal, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}}})
	if err != nil {
		t.Fatal(err)
	}
	return food.ID
}

func listMeal(t *testing.T, st *Store, user uuid.UUID, at time.Time, foods ...uuid.UUID) model.NutritionMeal {
	t.Helper()
	items := make([]model.NutritionMealItemInput, len(foods))
	for i, id := range foods {
		items[i] = model.NutritionMealItemInput{FoodID: id, Quantity: 100, Unit: "g"}
	}
	meal, _, err := st.CreateNutritionMeal(t.Context(), user, diaryGrant(t, st, user), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: "UTC", MealType: "snack", InputMethod: "manual_search", Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return meal
}

func listFavorite(t *testing.T, st *Store, user uuid.UUID, foods ...uuid.UUID) {
	t.Helper()
	for _, id := range foods {
		if err := st.PutFoodFavorite(t.Context(), user, id, diaryGrant(t, st, user)); err != nil {
			t.Fatal(err)
		}
	}
}

// byKeyDesc sorts food IDs by their keyset time, newest first, then by ID descending (Postgres uuid order is bytewise).
func byKeyDesc(at map[uuid.UUID]time.Time) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(at))
	for id := range at {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y uuid.UUID) int {
		if c := at[y].Compare(at[x]); c != 0 {
			return c
		}
		return bytes.Compare(y[:], x[:])
	})
	return ids
}

func TestFoodListsAccountsCursorsAndSecondDevice(t *testing.T) {
	ctx := t.Context()
	st, root, a, b := nutritionTestStore(t)
	for _, user := range []uuid.UUID{a, b} {
		for _, kind := range foodListKindNames {
			page := foodListPage(t, st, user, model.FoodListQuery{Kind: kind})
			if len(page.Foods) != 0 || page.NextCursor != nil {
				t.Fatalf("empty %s: %+v", kind, page)
			}
		}
	}
	private := listCustomFood(t, st, a, diaryGrant(t, st, a), "Private list müsli")
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	listMeal(t, st, a, at, fixtureApple, private)
	listFavorite(t, st, a, fixtureOats, private)
	bMeal := listMeal(t, st, b, at, fixtureChicken)
	listFavorite(t, st, b, fixtureApple)
	// An item of b that references a's private food (written around the API) never shows a's food to b.
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.meal_items(id,meal_id,user_id,position,food_id,food_name,brand,quantity,unit,
		weight_g,nutrients,sources,calculation_version,created_at)
		VALUES ($1,$2,$3,1,$4,'Injected','',100,'g',100,'{}','[]',1,now())`, uuid.New(), bMeal.ID, b, private); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.food_favorites(user_id,food_id) VALUES ($1,$2)`, b, private); err != nil {
		t.Fatal(err)
	}
	ids := func(user uuid.UUID, kind string) []uuid.UUID { return walkFoodList(t, st, user, kind, 50) }
	newestFirst := byKeyDesc(map[uuid.UUID]time.Time{fixtureApple: at, private: at})
	if got := ids(a, model.FoodListRecent); !slices.Equal(got, newestFirst) {
		t.Fatalf("a recent %v, want %v", got, newestFirst)
	}
	if got := ids(a, model.FoodListCustom); !slices.Equal(got, []uuid.UUID{private}) {
		t.Fatalf("a custom %v", got)
	}
	if got := ids(a, model.FoodListFavorites); len(got) != 2 || !slices.Contains(got, fixtureOats) || !slices.Contains(got, private) {
		t.Fatalf("a favourites %v", got)
	}
	if got := ids(b, model.FoodListRecent); !slices.Equal(got, []uuid.UUID{fixtureChicken}) {
		t.Fatalf("b recent %v", got)
	}
	if got := ids(b, model.FoodListFavorites); !slices.Equal(got, []uuid.UUID{fixtureApple}) {
		t.Fatalf("b favourites %v", got)
	}
	if got := ids(b, model.FoodListCustom); len(got) != 0 {
		t.Fatalf("b custom %v", got)
	}

	// The name follows detail: exact language, base language, canonical name.
	for language, want := range map[string]string{"": "Apple", "en": "Apple", "de": "Apfel", "de-at": "Apfel", "DE-DE": "Apfel", "fr": "Apple"} {
		recent := foodListByID(t, st, a, model.FoodListRecent, language)
		if got := recent[fixtureApple].Name; got != want {
			t.Errorf("language %q: name %q, want %q", language, got, want)
		}
		if detail, err := st.FoodForLanguage(ctx, a, fixtureApple, language); err != nil || detail.Name != recent[fixtureApple].Name {
			t.Errorf("language %q: detail %q, list %q: %v", language, detail.Name, recent[fixtureApple].Name, err)
		}
	}
	recent := foodListByID(t, st, a, model.FoodListRecent, "en")
	if f := recent[private]; f.Name != "Private list müsli" || f.Type != "custom" || !isFavorite(f) {
		t.Fatalf("private row %+v", f)
	}
	if f := recent[fixtureApple]; f.Favorited == nil || *f.Favorited || f.Type != "generic" || f.Quality != "source_reported" {
		t.Fatalf("apple row %+v", f)
	}

	// Cursors: a's cursor is refused for b, for another kind, and garbage is refused.
	first := foodListPage(t, st, a, model.FoodListQuery{Kind: model.FoodListRecent, Limit: 1})
	if len(first.Foods) != 1 || first.NextCursor == nil {
		t.Fatalf("first page %+v", first)
	}
	cursor := *first.NextCursor
	second := foodListPage(t, st, a, model.FoodListQuery{Kind: model.FoodListRecent, Limit: 1, Cursor: cursor})
	if len(second.Foods) != 1 || second.NextCursor != nil || second.Foods[0].ID == first.Foods[0].ID {
		t.Fatalf("second page %+v", second)
	}
	for _, tc := range []struct {
		user uuid.UUID
		q    model.FoodListQuery
		want error
	}{
		{b, model.FoodListQuery{Kind: model.FoodListRecent, Cursor: cursor}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListFavorites, Cursor: cursor}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListCustom, Cursor: cursor}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Cursor: "garbage"}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Cursor: cursor + "A"}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Limit: 51}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Limit: -1}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Language: "x"}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Language: "de_DE"}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: model.FoodListRecent, Market: "DEU"}, nutrition.ErrInvalid},
		{a, model.FoodListQuery{Kind: "recents"}, ErrNotFound},
		{a, model.FoodListQuery{Kind: ""}, ErrNotFound},
		{uuid.Nil, model.FoodListQuery{Kind: model.FoodListRecent}, nutrition.ErrInvalid},
	} {
		page, err := st.FoodList(ctx, tc.user, tc.q)
		if !errors.Is(err, tc.want) || len(page.Foods) != 0 || page.NextCursor != nil {
			t.Errorf("%+v: %+v %v, want %v", tc.q, page, err, tc.want)
		}
	}
	// A valid market is accepted, lower-cased too, and changes neither content nor order.
	for _, market := range []string{"DE", "ch"} {
		page := foodListPage(t, st, a, model.FoodListQuery{Kind: model.FoodListRecent, Market: market})
		got := []uuid.UUID{}
		for _, f := range page.Foods {
			got = append(got, f.ID)
		}
		if !slices.Equal(got, newestFirst) {
			t.Errorf("market %s reordered: %v", market, got)
		}
	}

	// A second device (a fresh pool, nothing cached) reads the same lists straight after a write.
	listFavorite(t, st, a, fixtureChicken)
	listMeal(t, st, a, at.Add(time.Hour), fixtureChicken)
	pool, err := pgxpool.NewWithConfig(ctx, st.pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	device := New(pool)
	for _, kind := range foodListKindNames {
		q := model.FoodListQuery{Kind: kind, Language: "de"}
		mine, theirs := foodListPage(t, st, a, q), foodListPage(t, device, a, q)
		if !reflect.DeepEqual(mine, theirs) {
			t.Errorf("%s differs between devices:\n%+v\n%+v", kind, mine, theirs)
		}
	}
	if got := walkFoodList(t, device, a, model.FoodListRecent, 1); len(got) != 3 || got[0] != fixtureChicken {
		t.Fatalf("second device recent %v", got)
	}
	if got := walkFoodList(t, device, a, model.FoodListFavorites, 1); !slices.Contains(got, fixtureChicken) {
		t.Fatalf("second device favourites %v", got)
	}
}

// Paging walks every food exactly once in the documented order, also when foods share a timestamp.
func TestFoodListsPagingWithEqualTimestamps(t *testing.T) {
	ctx := t.Context()
	st, root, a, _ := nutritionTestStore(t)
	foods := make([]uuid.UUID, 15)
	for i := range foods {
		foods[i] = listCatalogFood(t, root, "List paging food "+string(rune('a'+i)))
	}
	base := time.Now().UTC().Add(-6 * time.Hour).Truncate(time.Second)
	tA, tB, tC := base, base.Add(-time.Hour), base.Add(-2*time.Hour)
	listMeal(t, st, a, tA, foods[0:5]...)
	listMeal(t, st, a, tB, foods[5:8]...)
	listMeal(t, st, a, tB, foods[8:10]...)
	listMeal(t, st, a, tC, foods[10:15]...)
	// Repeats: older entries and a food twice in one meal do not add rows or move a food.
	listMeal(t, st, a, tC.Add(-time.Hour), foods[0], foods[1], foods[5])
	listMeal(t, st, a, tC.Add(-2*time.Hour), foods[2], foods[2], foods[12])
	latest := map[uuid.UUID]time.Time{}
	for i, id := range foods {
		latest[id] = []time.Time{tA, tB, tC}[i/5]
	}
	want := byKeyDesc(latest)
	for _, limit := range []int{1, 2, 3, 7, 15, 50} {
		if got := walkFoodList(t, st, a, model.FoodListRecent, limit); !slices.Equal(got, want) {
			t.Fatalf("recent limit %d:\n%v\nwant\n%v", limit, got, want)
		}
	}
	page := foodListPage(t, st, a, model.FoodListQuery{Kind: model.FoodListRecent, Limit: 12})
	got := []uuid.UUID{}
	for _, f := range page.Foods {
		got = append(got, f.ID)
	}
	if !slices.Equal(got, want[:12]) || page.NextCursor == nil {
		t.Fatalf("first page of 12: %v, next %v", got, page.NextCursor)
	}
	rest := foodListPage(t, st, a, model.FoodListQuery{Kind: model.FoodListRecent, Limit: 12, Cursor: *page.NextCursor})
	if len(rest.Foods) != 3 || rest.NextCursor != nil || rest.Foods[0].ID != want[12] {
		t.Fatalf("second page of 12: %+v", rest)
	}
	// The default page is 20: all 15 on one page.
	if page := foodListPage(t, st, a, model.FoodListQuery{Kind: model.FoodListRecent}); len(page.Foods) != 15 || page.NextCursor != nil {
		t.Fatalf("default page: %d %v", len(page.Foods), page.NextCursor)
	}

	listFavorite(t, st, a, foods...)
	same := base.Add(-48 * time.Hour)
	newer := same.Add(time.Minute)
	if _, err := root.Exec(ctx, `UPDATE nutrition.food_favorites SET created_at=$2 WHERE user_id=$1`, a, same); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.food_favorites SET created_at=$2 WHERE user_id=$1 AND food_id=ANY($3::text[]::uuid[])`,
		a, newer, []string{foods[3].String(), foods[11].String()}); err != nil {
		t.Fatal(err)
	}
	favoriteAt := map[uuid.UUID]time.Time{}
	for _, id := range foods {
		favoriteAt[id] = same
	}
	favoriteAt[foods[3]], favoriteAt[foods[11]] = newer, newer
	want = byKeyDesc(favoriteAt)
	for _, limit := range []int{1, 2, 4, 15} {
		if got := walkFoodList(t, st, a, model.FoodListFavorites, limit); !slices.Equal(got, want) {
			t.Fatalf("favourites limit %d:\n%v\nwant\n%v", limit, got, want)
		}
	}

	customAt := map[uuid.UUID]time.Time{}
	for i := range 5 {
		customAt[listCustomFood(t, st, a, diaryGrant(t, st, a), "List paging custom "+string(rune('a'+i)))] = same
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.foods SET created_at=$2 WHERE owner_user_id=$1`, a, same); err != nil {
		t.Fatal(err)
	}
	want = byKeyDesc(customAt)
	for _, limit := range []int{1, 2, 5} {
		if got := walkFoodList(t, st, a, model.FoodListCustom, limit); !slices.Equal(got, want) {
			t.Fatalf("custom limit %d:\n%v\nwant\n%v", limit, got, want)
		}
	}
}

// Recent holds one row per food at its latest saved entry; deleting, patching and the 90-day item window move it.
func TestFoodListsRecentEntries(t *testing.T) {
	ctx := t.Context()
	st, root, a, _ := nutritionTestStore(t)
	recent := func() []uuid.UUID { return walkFoodList(t, st, a, model.FoodListRecent, 2) }
	base := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	listMeal(t, st, a, base, fixtureApple)
	both := listMeal(t, st, a, base.Add(time.Hour), fixtureOats, fixtureChicken)
	latest := listMeal(t, st, a, base.Add(2*time.Hour), fixtureApple)
	// chicken (…db03) sorts above oats (…db02) at the same eating time.
	if got, want := recent(), []uuid.UUID{fixtureApple, fixtureChicken, fixtureOats}; !slices.Equal(got, want) {
		t.Fatalf("latest entry: %v, want %v", got, want)
	}
	if err := st.DeleteNutritionMeal(ctx, a, latest.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := recent(), []uuid.UUID{fixtureChicken, fixtureOats, fixtureApple}; !slices.Equal(got, want) {
		t.Fatalf("after deleting the latest meal: %v, want %v", got, want)
	}
	var chickenItem uuid.UUID
	for _, item := range both.Items {
		if item.FoodID != nil && *item.FoodID == fixtureChicken {
			chickenItem = item.ID
		}
	}
	keep := []model.NutritionMealItemInput{{ItemID: &chickenItem}}
	if _, err := st.PatchNutritionMeal(ctx, a, both.ID, diaryGrant(t, st, a), model.NutritionMealPatch{Revision: both.Revision, Items: &keep}); err != nil {
		t.Fatal(err)
	}
	if got, want := recent(), []uuid.UUID{fixtureChicken, fixtureApple}; !slices.Equal(got, want) {
		t.Fatalf("after the PATCH removed oats: %v, want %v", got, want)
	}
	// A meal eaten long ago but saved now counts (the window is on saving), at its eating time.
	backdated := listCatalogFood(t, root, "List backdated food")
	listMeal(t, st, a, time.Now().UTC().AddDate(0, 0, -200), backdated)
	if got, want := recent(), []uuid.UUID{fixtureChicken, fixtureApple, backdated}; !slices.Equal(got, want) {
		t.Fatalf("backdated meal: %v, want %v", got, want)
	}
	// An item saved 91 days ago is outside the window.
	if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET created_at=now()-interval '91 days' WHERE user_id=$1 AND food_id=$2`,
		a, fixtureApple); err != nil {
		t.Fatal(err)
	}
	if got, want := recent(), []uuid.UUID{fixtureChicken, backdated}; !slices.Equal(got, want) {
		t.Fatalf("91-day-old item: %v, want %v", got, want)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.meal_items SET created_at=now()-interval '89 days' WHERE user_id=$1 AND food_id=$2`,
		a, fixtureApple); err != nil {
		t.Fatal(err)
	}
	if got := recent(); !slices.Contains(got, fixtureApple) {
		t.Fatalf("89-day-old item: %v", got)
	}
}

// Unfavouring, delisting and food types: what the lists keep and drop.
func TestFoodListsVisibility(t *testing.T) {
	ctx := t.Context()
	st, root, a, _ := nutritionTestStore(t)
	grant := diaryGrant(t, st, a)
	used := listCustomFood(t, st, a, grant, "List custom used")
	unused := listCustomFood(t, st, a, grant, "List custom unused")
	recipe := uuid.New()
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.foods(id,owner_user_id,canonical_name,food_type,quality)
		VALUES ($1,$2,'List recipe','recipe','user_reported')`, recipe, a); err != nil {
		t.Fatal(err)
	}
	// A custom food is listed before any use; a recipe is not a custom food.
	if got := walkFoodList(t, st, a, model.FoodListCustom, 50); len(got) != 2 || !slices.Contains(got, used) || !slices.Contains(got, unused) {
		t.Fatalf("custom %v", got)
	}
	listMeal(t, st, a, time.Now().UTC().Add(-time.Hour), fixtureApple, fixtureOats, used)
	listFavorite(t, st, a, fixtureApple, fixtureOats, used)
	if f := foodListByID(t, st, a, model.FoodListRecent, "en")[fixtureApple]; !isFavorite(f) {
		t.Fatalf("recent apple not favourite: %+v", f)
	}
	if err := st.DeleteFoodFavorite(ctx, a, fixtureApple); err != nil {
		t.Fatal(err)
	}
	if got := walkFoodList(t, st, a, model.FoodListFavorites, 50); slices.Contains(got, fixtureApple) || len(got) != 2 {
		t.Fatalf("favourites after unfavouring: %v", got)
	}
	if f, ok := foodListByID(t, st, a, model.FoodListRecent, "en")[fixtureApple]; !ok || f.Favorited == nil || *f.Favorited {
		t.Fatalf("recent apple after unfavouring: %+v %v", f, ok)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.foods SET status='inactive' WHERE id=ANY($1::text[]::uuid[])`,
		[]string{fixtureOats.String(), used.String()}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range foodListKindNames {
		got := walkFoodList(t, st, a, kind, 1)
		if slices.Contains(got, fixtureOats) || slices.Contains(got, used) || slices.Contains(got, recipe) {
			t.Errorf("%s keeps an inactive food or a recipe: %v", kind, got)
		}
	}
	if got := walkFoodList(t, st, a, model.FoodListCustom, 50); !slices.Equal(got, []uuid.UUID{unused}) {
		t.Fatalf("custom after delisting: %v", got)
	}
	if got := walkFoodList(t, st, a, model.FoodListRecent, 50); !slices.Equal(got, []uuid.UUID{fixtureApple}) {
		t.Fatalf("recent after delisting: %v", got)
	}
}

// The selection fields come from search's calculator: a list row equals the same food's search hit.
func TestFoodListsSelectionsMatchSearch(t *testing.T) {
	ctx := t.Context()
	st, root, a, _ := nutritionTestStore(t)
	medium := uuid.MustParse("a7e40c6e-bfb4-47eb-ad64-aea61136db04")
	meal := model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: time.Now().UTC().Add(-time.Hour), Timezone: "UTC",
		MealType: "lunch", InputMethod: "manual_search", Items: []model.NutritionMealItemInput{
			{FoodID: fixtureApple, Quantity: 1, Unit: "portion", Portion: &medium, Language: "en"},
			{FoodID: fixtureOats, Quantity: 40, Unit: "g"},
		}}
	if _, _, err := st.CreateNutritionMeal(ctx, a, diaryGrant(t, st, a), meal); err != nil {
		t.Fatal(err)
	}
	listFavorite(t, st, a, fixtureOats)
	strip := func(f model.FoodSummary) model.FoodSummary { f.Name = ""; return f }
	compare := func(food uuid.UUID, query string) model.FoodSummary {
		t.Helper()
		row, ok := foodListByID(t, st, a, model.FoodListRecent, "en")[food]
		if !ok {
			t.Fatalf("%s not in recent", query)
		}
		hits, err := st.SearchFoods(ctx, a, model.FoodSearch{Query: query, Language: "en"})
		if err != nil || len(hits.Foods) == 0 || hits.Foods[0].ID != food {
			t.Fatalf("search %q: %+v %v", query, hits.Foods, err)
		}
		if !reflect.DeepEqual(strip(row), strip(hits.Foods[0])) {
			t.Fatalf("%s list row differs from search:\n%+v\n%+v", query, row, hits.Foods[0])
		}
		return row
	}
	apple := compare(fixtureApple, "Apple")
	if apple.LastUsedPortion == nil || apple.LastUsedPortion.PortionID == nil || *apple.LastUsedPortion.PortionID != medium {
		t.Fatalf("apple last used %+v", apple.LastUsedPortion)
	}
	// A changed measure falls back to the saved grams, as search does.
	if _, err := root.Exec(ctx, "UPDATE nutrition.portions SET weight_g=190 WHERE id=$1", medium); err != nil {
		t.Fatal(err)
	}
	apple = compare(fixtureApple, "Apple")
	if p := apple.LastUsedPortion; p == nil || p.PortionID != nil || p.Unit != "g" || p.Quantity != 150 {
		t.Fatalf("apple fallback %+v", p)
	}
	// Oats have no nutrient values: no selection invents energy or a macro.
	oats := compare(fixtureOats, "Rolled oats")
	if !isFavorite(oats) || oats.LastUsedPortion == nil {
		t.Fatalf("oats row %+v", oats)
	}
	for _, p := range []*model.FoodPortionSelection{oats.DefaultPortion, oats.LastUsedPortion, oats.ReferencePortion} {
		if p != nil && (p.Kcal != nil || p.ProteinG != nil || p.CarbsG != nil || p.FatG != nil) {
			t.Fatalf("invented nutrient on %+v", p)
		}
	}
}

// A withdrawal refuses list writes admitted by the old grant; reads and DELETE favourite keep working, and a
// regrant replays nothing.
func TestFoodListsConsentWithdrawal(t *testing.T) {
	ctx := t.Context()
	st, _, a, _ := nutritionTestStore(t)
	old := diaryGrant(t, st, a)
	custom := listCustomFood(t, st, a, old, "List consent custom")
	listMeal(t, st, a, time.Now().UTC().Add(-time.Hour), fixtureApple, custom)
	listFavorite(t, st, a, fixtureApple)
	read := func() map[string]model.FoodListPage {
		out := map[string]model.FoodListPage{}
		for _, kind := range foodListKindNames {
			out[kind] = foodListPage(t, st, a, model.FoodListQuery{Kind: kind, Language: "de"})
		}
		return out
	}
	before := read()
	if err := st.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	refused := model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "List refused custom"}
	writes := func() {
		t.Helper()
		if err := st.PutFoodFavorite(ctx, a, fixtureOats, old); !errors.Is(err, ErrConsentRequired) {
			t.Fatalf("favourite with the withdrawn grant: %v", err)
		}
		if _, err := st.CreateCustomFood(ctx, a, old, refused); !errors.Is(err, ErrConsentRequired) {
			t.Fatalf("custom food with the withdrawn grant: %v", err)
		}
	}
	writes()
	if after := read(); !reflect.DeepEqual(before, after) {
		t.Fatalf("lists changed by refused writes:\n%+v\n%+v", before, after)
	}
	// The owner can still remove a favourite without consent.
	if err := st.DeleteFoodFavorite(ctx, a, fixtureApple); err != nil {
		t.Fatal(err)
	}
	if got := walkFoodList(t, st, a, model.FoodListFavorites, 50); len(got) != 0 {
		t.Fatalf("favourites after DELETE: %v", got)
	}
	if err := st.GrantConsent(ctx, a, "2026-11-26", nil); err != nil {
		t.Fatal(err)
	}
	if regrant := currentGrant(t, st, a); regrant == nil || regrant.ID == old.ID {
		t.Fatalf("regrant %+v", regrant)
	}
	writes() // the old grant stays refused after a regrant
	if got := walkFoodList(t, st, a, model.FoodListFavorites, 50); len(got) != 0 {
		t.Fatalf("favourites after regrant: %v", got)
	}
	if got := walkFoodList(t, st, a, model.FoodListCustom, 50); !slices.Equal(got, []uuid.UUID{custom}) {
		t.Fatalf("custom after regrant: %v", got)
	}
	if got := walkFoodList(t, st, a, model.FoodListRecent, 50); len(got) != 2 {
		t.Fatalf("recent after regrant: %v", got)
	}
}
