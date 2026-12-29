package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// deCatalogFood is one row of the German market fixture: a curated staple (provider ryft, a group key, no
// market, as the staples import writes them), a BLS food (market DE, a BLS code; X… is a prepared dish) or an
// Open Food Facts product (branded, market DE, a brand).
type deCatalogFood struct {
	canonical, brand, provider, code, group, form string

	names []rankingName
}

// seedDECatalog writes the fixture of the German catalog rules (ticket C1): a few BLS-like staples and
// OFF-like branded products, among them a Skyr natur, a 1.5 % milk and an unsweetened oat drink. The seed's
// "Rolled oats" (with its German name Haferflocken) becomes the oats staple.
func seedDECatalog(t *testing.T, root *pgxpool.Pool) map[string]uuid.UUID {
	t.Helper()
	ctx := context.Background()
	de := func(labels ...string) []rankingName {
		out := make([]rankingName, len(labels))
		for i, l := range labels {
			out[i] = rankingName{"de", l, false}
		}
		return out
	}
	alias := func(language string, labels ...string) []rankingName {
		out := make([]rankingName, len(labels))
		for i, l := range labels {
			out[i] = rankingName{language, l, true}
		}
		return out
	}
	en := func(label string) rankingName { return rankingName{"en", label, false} }
	join := func(parts ...[]rankingName) []rankingName { return slices.Concat(parts...) }
	off := func(name, brand string) deCatalogFood {
		return deCatalogFood{canonical: name, brand: brand, provider: "off"}
	}
	staple := func(canonical, group, form string, names ...[]rankingName) deCatalogFood {
		return deCatalogFood{canonical: canonical, provider: "ryft", group: group, form: form, names: join(names...)}
	}
	bls := func(code, canonical, form, english string) deCatalogFood {
		return deCatalogFood{canonical: canonical, provider: "bls", code: code, form: form,
			names: []rankingName{{"de", canonical, false}, en(english)}}
	}
	foods := map[string]deCatalogFood{}
	foods["broccoli"] = staple("Broccoli", "broccoli", "whole_raw", de("Brokkoli"), []rankingName{en("Broccoli")}, alias("de", "Broccoli"))
	foods["bls broccoli"] = bls("G110100", "Broccoli, roh", "raw", "Broccoli, raw")
	foods["broccoli dish"] = bls("X110100", "Broccoliauflauf", "", "Broccoli casserole")
	foods["off broccoli"] = off("Brokkoli Röschen", "Marke F")
	foods["carrot"] = staple("Carrot", "carrot", "whole_raw", de("Karotte"), []rankingName{en("Carrot")},
		alias("de", "Möhre", "Möhren", "Karotten"), alias("en", "Carrots"))
	foods["bls carrot"] = bls("G620100", "Möhre, roh", "raw", "Carrot, raw")
	foods["off carrot"] = off("Möhrensaft", "Marke F")
	foods["muesli"] = staple("Muesli", "muesli", "", de("Müsli"), []rankingName{en("Muesli")}, alias("de", "Muesli"))
	foods["off muesli"] = off("Müsli", "Marke D")
	foods["off muesli knusper"] = off("Knusper Müsli Schoko", "Marke D")
	foods["off oats"] = off("Haferflocken", "Marke D")
	foods["off oats kernig"] = off("Kernige Haferflocken", "Marke D")
	foods["quark"] = staple("Low-fat quark", "quark", "", de("Magerquark"), []rankingName{en("Low-fat quark")}, alias("de", "Quark mager"))
	foods["off quark"] = off("Magerquark", "Marke E")
	foods["off quark fett"] = off("Magerquark 0,2 % Fett", "Marke E")
	foods["milk35"] = staple("Whole milk 3.5%", "milk", "liquid", de("Vollmilch 3,5 %"), []rankingName{en("Whole milk 3.5%")},
		alias("de", "Milch", "Vollmilch", "Milch 3,5 Prozent"), alias("en", "Milk", "Whole milk"))
	foods["milk15"] = staple("Low-fat milk 1.5%", "milk", "liquid", de("Fettarme Milch 1,5 %"), []rankingName{en("Low-fat milk 1.5%")},
		alias("de", "Fettarme Milch", "Milch 1,5 Prozent"), alias("en", "Low-fat milk", "Semi-skimmed milk"))
	foods["off milk15"] = off("Fettarme H-Milch 1,5 % Fett", "Marke B")
	foods["off milk35"] = off("Frische Vollmilch 3,5 % Fett", "Marke B")
	foods["bls skyr"] = bls("M130100", "Skyr", "", "Skyr")
	foods["off skyr natur"] = off("Skyr Natur", "Marke A")
	foods["off skyr vanille"] = off("Skyr Vanille", "Marke A")
	foods["off skyr erdbeere"] = off("Skyr Erdbeere", "Marke A")
	foods["bls oat drink"] = bls("N110100", "Haferdrink", "", "Oat drink")
	foods["off oat drink unsweetened"] = off("Haferdrink ungesüßt", "Marke C")
	foods["off oat drink barista"] = off("Haferdrink Barista", "Marke C")
	ids := map[string]uuid.UUID{"oats": uuid.MustParse("a7e40c6e-bfb4-47eb-ad64-aea61136db02")}
	if _, err := root.Exec(ctx, `UPDATE nutrition.foods SET is_canonical_staple=true,canonical_group_key='oats',
		food_form='flakes' WHERE id=$1`, ids["oats"]); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(foods))
	for key := range foods {
		keys = append(keys, key)
	}
	slices.Sort(keys) // stable external IDs from run to run
	for n, key := range keys {
		f := foods[key]
		id := uuid.New()
		foodType, markets := "generic", []string{"DE"}
		if f.brand != "" {
			foodType = "branded"
		}
		if f.group != "" {
			markets = []string{}
		}
		if _, err := root.Exec(ctx, `INSERT INTO nutrition.foods(id,canonical_name,brand,food_type,quality,markets,
				is_canonical_staple,canonical_group_key,food_form)
			VALUES ($1,$2,$3,$4,'source_reported',$5,$6,NULLIF($7,''),NULLIF($8,''))`,
			id, f.canonical, f.brand, foodType, markets, f.group != "", f.group, f.form); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		external, license, attribution := id.String(), "RYFT", (*string)(nil)
		switch f.provider {
		case "bls":
			external, license, attribution = f.code, "CC-BY-4.0", ptr("Max Rubner-Institut")
		case "off":
			external, license = fmt.Sprintf("40000000%05d", n), "ODbL-1.0"
		}
		if _, err := root.Exec(ctx, `INSERT INTO nutrition.food_sources(id,food_id,provider,external_id,dataset_version,
				license_identifier,attribution) VALUES ($1,$1,$2,$3,'de-fixture',$4,$5)`,
			id, f.provider, external, license, attribution); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		names := f.names
		if len(names) == 0 {
			names = de(f.canonical)
		}
		for _, name := range names {
			if _, err := root.Exec(ctx, `INSERT INTO nutrition.food_names(food_id,source_id,language,label,normalized,normalized_brand,alias)
				VALUES ($1,$1,$2,$3,$4,$5,$6)`, id, name.language, name.label, nutrition.Normalize(name.label),
				nutrition.Normalize(f.brand), name.alias); err != nil {
				t.Fatalf("%s: %v", key, err)
			}
		}
		ids[key] = id
	}
	return ids
}

// TestNutritionSearchGermanMarketTerms pins the product rule for market DE in a German and an English
// interface: a general term finds the staple first, a specific query (a variant, a fat level, "ungesüßt")
// finds the exact product first.
func TestNutritionSearchGermanMarketTerms(t *testing.T) {
	ctx := context.Background()
	st, root, user, _ := nutritionTestStore(t)
	ids := seedDECatalog(t, root)
	search := func(query, language string) []uuid.UUID {
		t.Helper()
		page, err := st.SearchFoods(ctx, user, model.FoodSearch{Query: query, Language: language, Market: "DE", Limit: 50})
		if err != nil {
			t.Fatalf("search %q (%s): %v", query, language, err)
		}
		out := make([]uuid.UUID, len(page.Foods))
		for i, f := range page.Foods {
			out[i] = f.ID
		}
		return out
	}
	name := func(id uuid.UUID) string {
		for key, v := range ids {
			if v == id {
				return key
			}
		}
		return id.String()
	}
	names := func(got []uuid.UUID) []string {
		out := make([]string, len(got))
		for i, id := range got {
			out[i] = name(id)
		}
		return out
	}
	for _, tc := range []struct {
		query, first string
		ahead        [][2]string // [before, after]: after, when it is a result, ranks behind before
	}{
		// General terms: the staple.
		{"Brokkoli", "broccoli", [][2]string{{"bls broccoli", "broccoli dish"}}},
		{"Broccoli", "broccoli", [][2]string{{"bls broccoli", "broccoli dish"}}},
		{"Möhre", "carrot", nil},
		{"Karotte", "carrot", nil},
		{"Müsli", "muesli", [][2]string{{"muesli", "off muesli"}}},
		{"Muesli", "muesli", nil},
		{"Haferflocken", "oats", [][2]string{{"oats", "off oats"}}},
		{"Magerquark", "quark", [][2]string{{"quark", "off quark"}}},
		// Specific queries: the exact variant.
		{"Skyr natur", "off skyr natur", [][2]string{{"off skyr natur", "bls skyr"}}},
		{"Milch 1,5 %", "milk15", [][2]string{{"off milk15", "off milk35"}, {"off milk15", "milk35"}}},
		{"Haferdrink ungesüßt", "off oat drink unsweetened", [][2]string{{"off oat drink unsweetened", "bls oat drink"}}},
	} {
		for _, language := range []string{"de-DE", "en-US"} {
			got := search(tc.query, language)
			if len(got) == 0 || got[0] != ids[tc.first] {
				t.Errorf("%q (%s): want %s first, got %q", tc.query, language, tc.first, names(got))
				continue
			}
			for _, pair := range tc.ahead {
				i, j := slices.Index(got, ids[pair[0]]), slices.Index(got, ids[pair[1]])
				if i < 0 || (j >= 0 && j < i) {
					t.Errorf("%q (%s): want %s ahead of %s, got %q", tc.query, language, pair[0], pair[1], names(got))
				}
			}
			if tc.query == "Brokkoli" || tc.query == "Broccoli" {
				// Not vacuous: the dish is a candidate, behind the plain BLS food.
				if !slices.Contains(got, ids["broccoli dish"]) {
					t.Errorf("%q (%s): the dish is no result %q", tc.query, language, names(got))
				}
			}
		}
	}
}

// TestNutritionSearchPersonalOrderAndPaging pins that favourites and recent use order the results inside a
// rank (never across one, never ahead of an exact variant), and that paging with next_offset neither repeats
// nor skips a food.
func TestNutritionSearchPersonalOrderAndPaging(t *testing.T) {
	ctx := context.Background()
	st, root, user, _ := nutritionTestStore(t)
	ids := seedDECatalog(t, root)
	search := func(query string, limit, offset int) model.FoodSearchPage {
		t.Helper()
		page, err := st.SearchFoods(ctx, user, model.FoodSearch{Query: query, Language: "de-DE", Market: "DE", Limit: limit, Offset: offset})
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		return page
	}
	order := func(query string) []uuid.UUID {
		t.Helper()
		page := search(query, 50, 0)
		out := make([]uuid.UUID, len(page.Foods))
		for i, f := range page.Foods {
			out[i] = f.ID
		}
		return out
	}
	favorite := func(keys ...string) {
		t.Helper()
		if _, err := root.Exec(ctx, "DELETE FROM nutrition.food_favorites WHERE user_id=$1", user); err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if err := st.PutFoodFavorite(ctx, user, ids[key], diaryGrant(t, st, user)); err != nil {
				t.Fatal(err)
			}
		}
	}
	prefix := func(query string, keys ...string) {
		t.Helper()
		got := order(query)
		if len(got) < len(keys) {
			t.Fatalf("%q: %d results, want at least %d", query, len(got), len(keys))
		}
		for i, key := range keys {
			if got[i] != ids[key] {
				t.Errorf("%q: position %d is %s, want %s", query, i, got[i], key)
			}
		}
	}

	// "Skyr": the exact BLS name (match 7, tier 7) leads; the three branded Skyr share a prefix rank (match 6,
	// tier 4) and, with nothing personal, follow the trigram similarity to "skyr": natur 5/11, vanille 5/13,
	// erdbeere 5/14 (same quality, completeness and ts_rank).
	favorite()
	prefix("Skyr", "bls skyr", "off skyr natur", "off skyr vanille", "off skyr erdbeere")
	favorite("off skyr vanille")
	prefix("Skyr", "bls skyr", "off skyr vanille")
	// The last of the rank, favourited, moves to its top, ahead of natur and vanille, but a favourite does not
	// lift it across a rank: the BLS Skyr stays first.
	favorite("off skyr erdbeere")
	prefix("Skyr", "bls skyr", "off skyr erdbeere", "off skyr natur", "off skyr vanille")
	favorite("bls skyr") // nor does it beat an exact variant
	prefix("Skyr natur", "off skyr natur")

	// Recent use (the last 90 days of diary items) orders the rank after favourites.
	favorite()
	if _, _, err := st.CreateNutritionMeal(ctx, user, diaryGrant(t, st, user), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: time.Now().UTC().Add(-time.Hour), Timezone: "UTC", MealType: "snack",
		InputMethod: "manual_search", Items: []model.NutritionMealItemInput{{FoodID: ids["off skyr erdbeere"], Quantity: 150, Unit: "g"}},
	}); err != nil {
		t.Fatal(err)
	}
	prefix("Skyr", "bls skyr", "off skyr erdbeere")
	favorite("off skyr vanille")
	prefix("Skyr", "bls skyr", "off skyr vanille", "off skyr erdbeere", "off skyr natur")

	// Paging: every branded product matches the brand prefix "Marke"; pages of 4 rebuild the full list.
	all := order("Marke")
	if len(all) < 15 {
		t.Fatalf("brand query found %d foods, want the 15 branded fixtures", len(all))
	}
	var paged []uuid.UUID
	for offset := 0; ; {
		page := search("Marke", 4, offset)
		for _, f := range page.Foods {
			paged = append(paged, f.ID)
		}
		if page.NextOffset == nil {
			if len(page.Foods) > 4 {
				t.Fatalf("last page holds %d foods", len(page.Foods))
			}
			break
		}
		if len(page.Foods) != 4 || *page.NextOffset != offset+4 {
			t.Fatalf("page at %d: %d foods, next_offset %d", offset, len(page.Foods), *page.NextOffset)
		}
		offset = *page.NextOffset
	}
	if !slices.Equal(paged, all) {
		t.Fatalf("paged order differs from one page:\n%v\n%v", paged, all)
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range paged {
		if seen[id] {
			t.Fatalf("food %s on two pages", id)
		}
		seen[id] = true
	}
}

// TestNutritionPrivateTwinOfPublicProduct runs as the API role with RLS on: account A's private food with the
// name, brand and GTIN of a public product is never visible to account B, and B's view of the public product
// is unchanged. Neither the API role (no INSERT grant) nor the ETL role (its policies see public sources only)
// can attach a barcode to a private food; the database owner writes it here as defence in depth.
func TestNutritionPrivateTwinOfPublicProduct(t *testing.T) {
	ctx := context.Background()
	st, root, a, b := nutritionTestStore(t)
	ids := seedDECatalog(t, root)
	public := ids["off skyr natur"]
	const code, gtin = "4000000000006", "04000000000006"
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.barcodes(food_id,source_id,original_barcode,gtin,market)
		VALUES ($1,$1,$2,$3,'DE')`, public, code, gtin); err != nil {
		t.Fatal(err)
	}
	weight := 150.
	twin, err := st.CreateCustomFood(ctx, a, diaryGrant(t, st, a), model.FoodCustomInput{ClientRequestID: uuid.New(),
		Name: "Skyr Natur", Brand: "Marke A", Portions: []model.FoodPortionInput{{Label: "1 Becher", Quantity: 1, Unit: "portion", WeightG: &weight}}})
	if err != nil {
		t.Fatal(err)
	}
	// The API role cannot give a private food a barcode: no grant and no policy on nutrition.barcodes, so the
	// INSERT fails with insufficient_privilege (42501), not with any other error.
	var denied *pgconn.PgError
	if err := st.nutritionTx(ctx, a, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO nutrition.barcodes(food_id,source_id,original_barcode,gtin,market)
			VALUES ($1,$1,$2,$3,'DE')`, twin.ID, code, gtin)
		return err
	}); !errors.As(err, &denied) || denied.Code != "42501" {
		t.Fatalf("the API role's barcode INSERT for a private food: %v, want SQLSTATE 42501", err)
	}
	// Defence in depth: the twin carries the public GTIN anyway.
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.barcodes(food_id,source_id,original_barcode,gtin,market)
		VALUES ($1,$1,$2,$3,'DE')`, twin.ID, code, gtin); err != nil {
		t.Fatal(err)
	}
	if err := st.PutFoodFavorite(ctx, a, twin.ID, diaryGrant(t, st, a)); err != nil {
		t.Fatal(err)
	}
	found := func(user uuid.UUID) []uuid.UUID {
		t.Helper()
		page, err := st.SearchFoods(ctx, user, model.FoodSearch{Query: "Skyr Natur", Language: "de-DE", Market: "DE"})
		if err != nil {
			t.Fatal(err)
		}
		out := []uuid.UUID{}
		for _, f := range page.Foods {
			out = append(out, f.ID)
		}
		return out
	}
	if got := found(a); !slices.Contains(got, twin.ID) || !slices.Contains(got, public) {
		t.Fatalf("owner search: %v", got)
	}
	if got := found(b); slices.Contains(got, twin.ID) || len(got) == 0 || got[0] != public {
		t.Fatalf("other account's search: %v", got)
	}
	scan := func(user uuid.UUID) model.FoodBarcodeResult {
		t.Helper()
		out, err := st.LookupFoodBarcode(ctx, user, model.FoodBarcodeQuery{Barcode: code, Market: "DE"})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := scan(a); len(got.Matches) != 2 || !got.Conflicted {
		t.Fatalf("owner barcode: %+v", got)
	}
	if got := scan(b); len(got.Matches) != 1 || got.Matches[0].ID != public || got.Conflicted || got.Truncated || got.GTIN != gtin {
		t.Fatalf("other account's barcode: %+v", got)
	}
	if _, err := st.Food(ctx, b, twin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("detail: %v", err)
	}
	if _, err := st.FoodPortions(ctx, b, twin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("portions: %v", err)
	}
	if err := st.PutFoodFavorite(ctx, b, twin.ID, diaryGrant(t, st, b)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("favourite: %v", err)
	}
	if _, _, err := st.CreateNutritionMeal(ctx, b, diaryGrant(t, st, b), model.NutritionMealInput{ClientRequestID: uuid.New(),
		ConsumedAt: time.Now().UTC(), Timezone: "UTC", MealType: "snack", InputMethod: "barcode",
		Items: []model.NutritionMealItemInput{{FoodID: twin.ID, Quantity: 100, Unit: "g"}}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("meal with another account's food: %v", err)
	}
	// Under B's scope the rows themselves are hidden; under A's they are there (not vacuous).
	rows := func(user uuid.UUID) int {
		t.Helper()
		var n int
		if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM nutrition.foods WHERE id=$1)
				+ (SELECT count(*) FROM nutrition.barcodes WHERE food_id=$1)
				+ (SELECT count(*) FROM nutrition.food_names WHERE food_id=$1)
				+ (SELECT count(*) FROM nutrition.portions WHERE food_id=$1)
				+ (SELECT count(*) FROM nutrition.food_sources WHERE food_id=$1)`, twin.ID).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := rows(b); n != 0 {
		t.Fatalf("%d rows of the private food visible to another account", n)
	}
	if n := rows(a); n < 5 {
		t.Fatalf("owner sees %d rows of the private food", n)
	}
	export := func(user uuid.UUID) model.NutritionMealExportPage {
		t.Helper()
		page, err := st.ExportNutritionMeals(ctx, user, uuid.Nil, 20)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	if page := export(b); len(page.Favorites) != 0 || len(page.Meals) != 0 {
		t.Fatalf("other account's export: %+v", page)
	}
	if page := export(a); len(page.Favorites) != 1 || page.Favorites[0].FoodID != twin.ID || page.Favorites[0].FoodName != "Skyr Natur" {
		t.Fatalf("owner export: %+v", page.Favorites)
	}
	// B's public product: detail and favourite work as before.
	if f, err := st.Food(ctx, b, public); err != nil || f.ID != public || f.Brand != "Marke A" {
		t.Fatalf("public detail: %+v %v", f, err)
	}
	if err := st.PutFoodFavorite(ctx, b, public, diaryGrant(t, st, b)); err != nil {
		t.Fatal(err)
	}
	if page := export(b); len(page.Favorites) != 1 || page.Favorites[0].FoodID != public {
		t.Fatalf("other account's favourite of the public product: %+v", page.Favorites)
	}
}
