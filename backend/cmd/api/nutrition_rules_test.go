package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// publicFood is an Open Food Facts-like product written the way the catalog import writes it: one source,
// a German name, optionally an energy value per 100 g or 100 ml, one measured portion and barcodes.
type publicFood struct {
	name, brand string
	markets     []string // nil: DE
	kcal        float64  // energy_kcal per 100 unit; 0: no nutrient
	unit        string   // "g" or "ml"
	portion     string   // the label of a one-portion measure; "" for none
	portionML   float64
	barcodes    []fixtureBarcode
}

type fixtureBarcode struct{ code, market string }

// seedPublicFood inserts f with the test's owner connection and returns the food and its portion ID
// (uuid.Nil without a portion).
func seedPublicFood(t *testing.T, pool *pgxpool.Pool, f publicFood) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	id, portion := uuid.New(), uuid.Nil
	foodType, markets := "generic", f.markets
	if f.brand != "" {
		foodType = "branded"
	}
	if markets == nil {
		markets = []string{"DE"}
	}
	exec(`INSERT INTO nutrition.foods(id,canonical_name,brand,food_type,quality,markets)
		VALUES ($1,$2,$3,$4,'source_reported',$5)`, id, f.name, f.brand, foodType, markets)
	exec(`INSERT INTO nutrition.food_sources(id,food_id,provider,external_id,dataset_version,license_identifier)
		VALUES ($1,$1,'off',$2,'c1-fixture','ODbL-1.0')`, id, id.String())
	exec(`INSERT INTO nutrition.food_names(food_id,source_id,language,label,normalized,normalized_brand)
		VALUES ($1,$1,'de',$2,$3,$4)`, id, f.name, nutrition.Normalize(f.name), nutrition.Normalize(f.brand))
	if f.kcal > 0 {
		exec(`INSERT INTO nutrition.nutrient_values(food_id,source_id,code,amount,reference_amount,reference_unit,method,quality)
			VALUES ($1,$1,'energy_kcal',$2::float8,100,$3,'label','source_reported')`, id, f.kcal, f.unit)
	}
	if f.portion != "" {
		portion = uuid.New()
		exec(`INSERT INTO nutrition.portions(id,food_id,source_id,label,quantity,unit,volume_ml)
			VALUES ($1,$2,$2,$3,1,'portion',$4::float8)`, portion, id, f.portion, f.portionML)
	}
	for _, b := range f.barcodes {
		gtin, err := nutrition.GTIN(b.code)
		if err != nil {
			t.Fatalf("fixture barcode %s: %v", b.code, err)
		}
		exec(`INSERT INTO nutrition.barcodes(food_id,source_id,original_barcode,gtin,market) VALUES ($1,$1,$2,$3,$4)`,
			id, b.code, gtin, b.market)
	}
	return id, portion
}

// fixtureEAN13 appends the check digit to twelve digits.
func fixtureEAN13(body string) string {
	sum := 0
	for i := range 12 {
		n := int(body[i] - '0')
		if i%2 == 1 {
			n *= 3
		}
		sum += n
	}
	return body + strconv.Itoa((10-sum%10)%10)
}

func enableDiary(t *testing.T, rig *nutritionRig, users ...uuid.UUID) {
	t.Helper()
	if _, _, err := rig.st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true,
		AllowUserIDs: users}); err != nil {
		t.Fatal(err)
	}
}

// call sends one request and decodes a 2xx body into out.
func (rig *nutritionRig) call(user uuid.UUID, method, path string, body any, want int, out any) {
	rig.t.Helper()
	r := rig.do(user, method, path, body)
	if r.Code != want {
		rig.t.Fatalf("%s %s: got %d, want %d: %s", method, path, r.Code, want, r.Body)
	}
	if out != nil {
		if err := json.Unmarshal(r.Body.Bytes(), out); err != nil {
			rig.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

func (rig *nutritionRig) count(query string, args ...any) int {
	rig.t.Helper()
	var n int
	if err := rig.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		rig.t.Fatal(err)
	}
	return n
}

// TestNutritionBarcodeOutcomes pins the meanings of a barcode answer: a unique match; an invalid code (422,
// the existing "invalid nutrition input" body without a code; a non-string is malformed JSON, 400); an
// unknown code (200, empty matches) after which search and a private food work at once; several foods
// (conflicted, the market's own first); more than 20 (truncated at 20).
func TestNutritionBarcodeOutcomes(t *testing.T) {
	rig := newNutritionRig(t)
	user := rig.account()
	enableDiary(t, rig, user)
	unique, unknown, shared, crowded := fixtureEAN13("400000000101"), fixtureEAN13("400000000202"),
		fixtureEAN13("400000000303"), fixtureEAN13("400000000404")
	skyr, _ := seedPublicFood(t, rig.pool, publicFood{name: "Skyr Natur", brand: "Marke A", kcal: 63, unit: "g",
		barcodes: []fixtureBarcode{{unique, "DE"}}})
	atFood, _ := seedPublicFood(t, rig.pool, publicFood{name: "Skyr Natur", brand: "Marke Ö", markets: []string{"AT"},
		barcodes: []fixtureBarcode{{shared, "AT"}}})
	deFood, _ := seedPublicFood(t, rig.pool, publicFood{name: "Skyr Natur", brand: "Marke D",
		barcodes: []fixtureBarcode{{shared, "DE"}}})
	for range 21 {
		seedPublicFood(t, rig.pool, publicFood{name: "Haferdrink", brand: "Marke C", barcodes: []fixtureBarcode{{crowded, "DE"}}})
	}
	scan := func(code string) model.FoodBarcodeResult {
		t.Helper()
		var out model.FoodBarcodeResult
		rig.call(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: code, Market: "DE"}, 200, &out)
		return out
	}

	// Unique: one match, the normalized 14-digit GTIN; the 14-digit form of the code finds the same food.
	for _, code := range []string{unique, "0" + unique} {
		got := scan(code)
		if got.GTIN != "0"+unique || len(got.Matches) != 1 || got.Matches[0].ID != skyr || got.Conflicted || got.Truncated {
			t.Fatalf("unique %s: %+v", code, got)
		}
	}

	// Invalid: a wrong check digit, letters, a wrong length, empty; nothing is looked up.
	wrong := unique[:12] + strconv.Itoa((int(unique[12]-'0')+1)%10)
	for _, code := range []string{wrong, "40000000010A", "1234567", "", "00000000"} {
		r := rig.do(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: code})
		var body model.APIError
		_ = json.Unmarshal(r.Body.Bytes(), &body)
		if r.Code != http.StatusUnprocessableEntity || body.Error != "invalid nutrition input" || body.Code != nil {
			t.Fatalf("invalid %q: %d %s", code, r.Code, r.Body)
		}
	}
	if r := rig.do(user, http.MethodPost, nutritionPrefix+"/foods/barcode", `{"barcode":4000000001019}`); r.Code != http.StatusBadRequest {
		t.Fatalf("a numeric barcode: %d %s", r.Code, r.Body)
	}
	if r := rig.do(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: unique, Market: "de"}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a lower-case market: %d %s", r.Code, r.Body)
	}

	// Unknown: a structured miss; the search and the private food path stay open right after it.
	got := scan(unknown)
	if got.GTIN != "0"+unknown || len(got.Matches) != 0 || got.Conflicted || got.Truncated {
		t.Fatalf("unknown: %+v", got)
	}
	var page model.FoodSearchPage
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/search", model.FoodSearch{Query: "Skyr", Language: "de-DE", Market: "DE"}, 200, &page)
	if len(page.Foods) == 0 {
		t.Fatal("search after an unknown barcode found nothing")
	}
	kcal := 58.
	var own model.FoodDetail
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/custom", model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Skyr vom Hofladen",
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &kcal, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}}}, 200, &own)
	var meal model.NutritionMeal
	rig.call(user, http.MethodPost, nutritionPrefix+"/meals", model.NutritionMealInput{ClientRequestID: uuid.New(),
		ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC", MealType: "snack", InputMethod: "barcode",
		Items: []model.NutritionMealItemInput{{FoodID: own.ID, Quantity: 150, Unit: "g"}}}, 201, &meal)
	if meal.Items[0].Nutrients["energy_kcal"].Amount != 87 {
		t.Fatalf("private food meal: %+v", meal.Items[0].Nutrients)
	}
	// A private food carries no barcode (no such field): the code stays unknown after it.
	if got := scan(unknown); len(got.Matches) != 0 {
		t.Fatalf("unknown after the private food: %+v", got)
	}

	// Several foods: conflicted, the caller's market first.
	got = scan(shared)
	if len(got.Matches) != 2 || !got.Conflicted || got.Truncated || got.Matches[0].ID != deFood || got.Matches[1].ID != atFood {
		t.Fatalf("shared: %+v", got)
	}
	// More than 20: the first 20, truncated.
	got = scan(crowded)
	ids := map[uuid.UUID]bool{}
	for _, m := range got.Matches {
		ids[m.ID] = true
	}
	if len(got.Matches) != 20 || len(ids) != 20 || !got.Conflicted || !got.Truncated {
		t.Fatalf("crowded: %d matches (%d distinct), conflicted %t, truncated %t", len(got.Matches), len(ids), got.Conflicted, got.Truncated)
	}
}

// TestNutritionLookupToMealSnapshot runs the diary end to end on synthetic numbers: a drink at 60 kcal per
// 100 ml, 250 ml logged, raises the day by exactly 150 kcal; a later correction of the catalog value changes
// new entries only; no lookup saves anything.
func TestNutritionLookupToMealSnapshot(t *testing.T) {
	rig := newNutritionRig(t)
	user := rig.account()
	enableDiary(t, rig, user)
	code := fixtureEAN13("400000000505")
	drink, glass := seedPublicFood(t, rig.pool, publicFood{name: "Haferdrink ungesüßt", brand: "Marke C", kcal: 60, unit: "ml",
		portion: "1 Glas", portionML: 250, barcodes: []fixtureBarcode{{code, "DE"}}})
	saved := func() int {
		t.Helper()
		return rig.count(`SELECT (SELECT count(*) FROM nutrition.meals WHERE user_id=$1)
			+ (SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1)
			+ (SELECT count(*) FROM nutrition.meal_items WHERE user_id=$1)`, user)
	}

	// The lookups: search, barcode, detail, portions.
	var page model.FoodSearchPage
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/search", model.FoodSearch{Query: "Haferdrink ungesüßt", Language: "de-DE", Market: "DE"}, 200, &page)
	if len(page.Foods) == 0 || page.Foods[0].ID != drink {
		t.Fatalf("search: %+v", page)
	}
	if ref := page.Foods[0].ReferencePortion; ref == nil || ref.Quantity != 100 || ref.Unit != "ml" || ref.Kcal == nil || *ref.Kcal != 60 {
		t.Fatalf("a per-100-ml food's reference portion: %+v", ref)
	}
	var scan model.FoodBarcodeResult
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: code, Market: "DE"}, 200, &scan)
	if len(scan.Matches) != 1 || scan.Matches[0].ID != drink {
		t.Fatalf("barcode: %+v", scan)
	}
	detail := func(id uuid.UUID) model.FoodDetail {
		t.Helper()
		var out model.FoodDetail
		rig.call(user, http.MethodGet, nutritionPrefix+"/foods/"+id.String()+"?language=de-DE", nil, 200, &out)
		return out
	}
	d := detail(drink)
	if len(d.Nutrients) != 1 || d.Nutrients[0].Amount != 60 || d.Nutrients[0].ReferenceAmount != 100 || d.Nutrients[0].ReferenceUnit != "ml" {
		t.Fatalf("detail nutrients: %+v", d.Nutrients)
	}
	var portions []model.FoodPortion
	rig.call(user, http.MethodGet, nutritionPrefix+"/foods/"+drink.String()+"/portions", nil, 200, &portions)
	if len(portions) != 1 || portions[0].ID != glass || portions[0].VolumeML == nil || *portions[0].VolumeML != 250 {
		t.Fatalf("portions: %+v", portions)
	}
	if n := saved(); n != 0 {
		t.Fatalf("a lookup saved %d diary rows", n)
	}

	const day = "2026-12-28"
	at := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	total := func() float64 {
		t.Helper()
		var daily model.NutritionDaily
		rig.call(user, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil, 200, &daily)
		return daily.Nutrients["energy_kcal"].KnownSubtotal
	}
	meal := func(item model.NutritionMealItemInput) model.NutritionMeal {
		t.Helper()
		var out model.NutritionMeal
		rig.call(user, http.MethodPost, nutritionPrefix+"/meals", model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: at,
			Timezone: "UTC", MealType: "breakfast", InputMethod: "barcode", Items: []model.NutritionMealItemInput{item}}, 201, &out)
		if len(out.Items) != 1 {
			t.Fatalf("meal items: %+v", out.Items)
		}
		return out
	}
	kcalOf := func(m model.NutritionMeal) float64 { return m.Items[0].Nutrients["energy_kcal"].Amount }
	if got := total(); got != 0 {
		t.Fatalf("empty day: %g kcal", got)
	}

	// 250 ml at 60 kcal per 100 ml: exactly 150 kcal, in the item and in the day.
	first := meal(model.NutritionMealItemInput{FoodID: drink, Quantity: 250, Unit: "ml"})
	if kcalOf(first) != 150 || first.Items[0].VolumeML == nil || *first.Items[0].VolumeML != 250 {
		t.Fatalf("250 ml: %+v", first.Items[0])
	}
	if got := total(); got != 150 {
		t.Fatalf("day after 250 ml: %g kcal, want 150", got)
	}
	// The measured portion (1 glass = 250 ml) gives the same 150.
	second := meal(model.NutritionMealItemInput{FoodID: drink, Quantity: 1, Unit: "portion", Portion: &glass})
	if kcalOf(second) != 150 {
		t.Fatalf("one glass: %g kcal", kcalOf(second))
	}
	if got := total(); got != 300 {
		t.Fatalf("day after the glass: %g kcal, want 300", got)
	}

	// The catalog corrects the value, the name and the glass (now 300 ml). Saved entries and the day keep theirs;
	// a new entry uses the new value and name.
	const corrected = "Haferdrink ohne Zucker"
	for _, stmt := range []string{
		`UPDATE nutrition.nutrient_values SET amount=90 WHERE food_id=$1 AND code='energy_kcal' AND $2::text<>''`,
		`UPDATE nutrition.foods SET canonical_name=$2 WHERE id=$1`,
		`UPDATE nutrition.food_names SET label=$2 WHERE food_id=$1`,
		`UPDATE nutrition.portions SET label='1 großes Glas', volume_ml=300 WHERE food_id=$1 AND $2::text<>''`,
	} {
		if _, err := rig.pool.Exec(context.Background(), stmt, drink, corrected); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	label := func(s *string) string {
		if s == nil {
			return "<nil>"
		}
		return *s
	}
	volume := func(v *float64) float64 {
		if v == nil {
			return -1
		}
		return *v
	}
	if first.Items[0].FoodName == corrected || label(second.Items[0].PortionLabel) != "1 Glas" {
		t.Fatalf("saved before the correction: %q, %q", first.Items[0].FoodName, label(second.Items[0].PortionLabel))
	}
	for _, m := range []model.NutritionMeal{first, second} {
		var again model.NutritionMeal
		rig.call(user, http.MethodGet, nutritionPrefix+"/meals/"+m.ID.String(), nil, 200, &again)
		if kcalOf(again) != 150 {
			t.Fatalf("saved meal after the correction: %g kcal", kcalOf(again))
		}
		was, is := m.Items[0], again.Items[0]
		if is.FoodName != was.FoodName || label(is.PortionLabel) != label(was.PortionLabel) || volume(is.VolumeML) != 250 {
			t.Fatalf("saved item after the correction: %q, %q, %g ml; saved as %q, %q, 250 ml",
				is.FoodName, label(is.PortionLabel), volume(is.VolumeML), was.FoodName, label(was.PortionLabel))
		}
	}
	if got := total(); got != 300 {
		t.Fatalf("day after the correction: %g kcal, want 300", got)
	}
	var export model.NutritionMealExportPage
	rig.call(user, http.MethodGet, nutritionDiaryExportPath, nil, 200, &export)
	if len(export.Meals) != 2 || kcalOf(export.Meals[0]) != 150 || kcalOf(export.Meals[1]) != 150 ||
		export.Meals[0].Items[0].FoodName == corrected || export.Meals[1].Items[0].FoodName == corrected {
		t.Fatalf("export after the correction: %+v", export.Meals)
	}
	if d := detail(drink); d.Nutrients[0].Amount != 90 {
		t.Fatalf("detail after the correction: %+v", d.Nutrients)
	}
	if third := meal(model.NutritionMealItemInput{FoodID: drink, Quantity: 250, Unit: "ml"}); kcalOf(third) != 225 || third.Items[0].FoodName != corrected {
		t.Fatalf("new entry after the correction: %g kcal %q, want 225 kcal %q", kcalOf(third), third.Items[0].FoodName, corrected)
	}
	if got := total(); got != 525 {
		t.Fatalf("day after the new entry: %g kcal, want 525", got)
	}

	// A private food: create, detail, portions, a meal by its portion.
	kcal, cup := 45., 200.
	var own model.FoodDetail
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/custom", model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Hafermilch selbstgemacht",
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &kcal, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "ml"}},
		Portions:  []model.FoodPortionInput{{Label: "1 Becher", Quantity: 1, Unit: "portion", VolumeML: &cup}}}, 200, &own)
	if d := detail(own.ID); d.Type != "custom" || len(d.Portions) != 1 {
		t.Fatalf("private detail: %+v", d)
	}
	var ownPortions []model.FoodPortion
	rig.call(user, http.MethodGet, nutritionPrefix+"/foods/"+own.ID.String()+"/portions", nil, 200, &ownPortions)
	if len(ownPortions) != 1 {
		t.Fatalf("private portions: %+v", ownPortions)
	}
	if m := meal(model.NutritionMealItemInput{FoodID: own.ID, Quantity: 1, Unit: "portion", Portion: &ownPortions[0].ID}); kcalOf(m) != 90 {
		t.Fatalf("private cup: %g kcal, want 90", kcalOf(m))
	}
	if got := total(); got != 615 {
		t.Fatalf("day after the private food: %g kcal, want 615", got)
	}
}

// TestNutritionPrivateFoodStaysWithItsOwner pins, through the routes, that account A's private food, even with
// the name, brand and GTIN of a public product, never reaches account B by search, barcode, detail, portions,
// favourites, a meal or the export, and that B's view of the public product is unaffected. The API cannot give
// a private food a GTIN (FoodCustomInput has no such field, the API role no INSERT on nutrition.barcodes); the
// test writes one with the owner connection as defence in depth.
func TestNutritionPrivateFoodStaysWithItsOwner(t *testing.T) {
	rig := newNutritionRig(t)
	a, b := rig.account(), rig.account()
	enableDiary(t, rig, a, b)
	code := fixtureEAN13("400000000606")
	public, _ := seedPublicFood(t, rig.pool, publicFood{name: "Skyr Natur", brand: "Marke A", kcal: 63, unit: "g",
		barcodes: []fixtureBarcode{{code, "DE"}}})
	path := nutritionPrefix + "/foods/custom"
	for _, field := range []string{`"barcodes":["` + code + `"]`, `"gtin":"0` + code + `"`, `"barcode":"` + code + `"`} {
		raw := `{"client_request_id":"` + uuid.NewString() + `","name":"Skyr Natur",` + field + `}`
		rig.call(a, http.MethodPost, path, raw, http.StatusBadRequest, nil)
	}
	kcal, cup := 70., 150.
	var twin model.FoodDetail
	rig.call(a, http.MethodPost, path, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Skyr Natur", Brand: "Marke A",
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &kcal, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}},
		Portions:  []model.FoodPortionInput{{Label: "1 Becher", Quantity: 1, Unit: "portion", WeightG: &cup}}}, 200, &twin)
	if _, err := rig.pool.Exec(context.Background(), `INSERT INTO nutrition.barcodes(food_id,source_id,original_barcode,gtin,market)
		VALUES ($1,$1,$2,$3,'DE')`, twin.ID, code, "0"+code); err != nil {
		t.Fatal(err)
	}
	favorite := nutritionPrefix + "/foods/" + twin.ID.String() + "/favorite"
	rig.call(a, http.MethodPut, favorite, nil, 204, nil)

	search := func(user uuid.UUID) []uuid.UUID {
		t.Helper()
		var page model.FoodSearchPage
		rig.call(user, http.MethodPost, nutritionPrefix+"/foods/search", model.FoodSearch{Query: "Skyr Natur", Language: "de-DE", Market: "DE"}, 200, &page)
		out := []uuid.UUID{}
		for _, f := range page.Foods {
			out = append(out, f.ID)
		}
		return out
	}
	scan := func(user uuid.UUID) model.FoodBarcodeResult {
		t.Helper()
		var out model.FoodBarcodeResult
		rig.call(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: code, Market: "DE"}, 200, &out)
		return out
	}
	export := func(user uuid.UUID) model.NutritionMealExportPage {
		t.Helper()
		var out model.NutritionMealExportPage
		rig.call(user, http.MethodGet, nutritionDiaryExportPath, nil, 200, &out)
		return out
	}
	if got := search(a); !slices.Contains(got, twin.ID) || !slices.Contains(got, public) {
		t.Fatalf("owner search: %v", got)
	}
	if got := scan(a); len(got.Matches) != 2 || !got.Conflicted {
		t.Fatalf("owner barcode: %+v", got)
	}

	// B: nothing of A's food.
	before := scan(b)
	if got := search(b); slices.Contains(got, twin.ID) || len(got) == 0 || got[0] != public {
		t.Fatalf("other account's search: %v", got)
	}
	if len(before.Matches) != 1 || before.Matches[0].ID != public || before.Conflicted || before.Truncated {
		t.Fatalf("other account's barcode: %+v", before)
	}
	rig.call(b, http.MethodGet, nutritionPrefix+"/foods/"+twin.ID.String(), nil, 404, nil)
	rig.call(b, http.MethodGet, nutritionPrefix+"/foods/"+twin.ID.String()+"/portions", nil, 404, nil)
	rig.call(b, http.MethodPut, favorite, nil, 404, nil)
	rig.call(b, http.MethodDelete, favorite, nil, 204, nil) // idempotent, and it erases only B's own rows
	rig.call(b, http.MethodPost, nutritionPrefix+"/meals", model.NutritionMealInput{ClientRequestID: uuid.New(),
		ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC", MealType: "snack", InputMethod: "barcode",
		Items: []model.NutritionMealItemInput{{FoodID: twin.ID, Quantity: 100, Unit: "g"}}}, 404, nil)
	if page := export(b); len(page.Favorites) != 0 || len(page.Meals) != 0 {
		t.Fatalf("other account's export: %+v", page)
	}
	if page := export(a); len(page.Favorites) != 1 || page.Favorites[0].FoodID != twin.ID || page.Favorites[0].FoodName != "Skyr Natur" {
		t.Fatalf("owner export after the other account's DELETE: %+v", page.Favorites)
	}

	// B's public product: unchanged answers, and B's own favourite and meal work.
	var d model.FoodDetail
	rig.call(b, http.MethodGet, nutritionPrefix+"/foods/"+public.String(), nil, 200, &d)
	if d.ID != public || len(d.Nutrients) != 1 || d.Nutrients[0].Amount != 63 {
		t.Fatalf("public detail: %+v", d)
	}
	rig.call(b, http.MethodPut, nutritionPrefix+"/foods/"+public.String()+"/favorite", nil, 204, nil)
	if page := export(b); len(page.Favorites) != 1 || page.Favorites[0].FoodID != public {
		t.Fatalf("other account's favourite: %+v", page.Favorites)
	}
	if after := scan(b); len(after.Matches) != 1 || after.Matches[0].ID != public || after.Conflicted {
		t.Fatalf("other account's barcode after its favourite: %+v", after)
	}
	if n := rig.count("SELECT count(*) FROM nutrition.meal_items WHERE food_id=$1 AND user_id=$2", twin.ID, b); n != 0 {
		t.Fatalf("%d meal items of the other account reference the private food", n)
	}
}

// TestNutritionLookupsKeepQueriesAndBarcodesOutOfLogs pins that a search text and a barcode, valid, unknown
// or invalid, appear in no API log line and in no metric label of these routes.
func TestNutritionLookupsKeepQueriesAndBarcodesOutOfLogs(t *testing.T) {
	rig := newNutritionRig(t, withCatalogGaps)
	user := rig.account()
	enableDiary(t, rig, user)
	enableCatalogGaps(t, rig)
	known, unknown := fixtureEAN13("291734500101"), fixtureEAN13("291734500202")
	// D474: an unknown code that the gap list counts (29… above is a restricted number it skips).
	counted := fixtureEAN13("400917345002")
	invalid := known[:12] + strconv.Itoa((int(known[12]-'0')+1)%10)
	seedPublicFood(t, rig.pool, publicFood{name: "Logmarker Skyr", brand: "Marke L", barcodes: []fixtureBarcode{{known, "DE"}}})
	const query = "Logmarker Skyr Natur"
	for _, language := range []string{"de-DE", "en-US"} {
		rig.call(user, http.MethodPost, nutritionPrefix+"/foods/search", model.FoodSearch{Query: query, Language: language, Market: "DE"}, 200, nil)
	}
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/search", model.FoodSearch{Query: query, Language: "nope!"}, 422, nil)
	before := gapMetric("counted")
	for _, code := range []string{known, "0" + known, unknown, counted} {
		rig.call(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: code, Market: "DE"}, 200, nil)
	}
	if d := gapMetric("counted") - before; d != 1 {
		t.Fatalf("the gap list counted %v lookups, want 1: the counting path below would be checked vacuously", d)
	}
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: invalid}, 422, nil)
	rig.call(user, http.MethodPost, nutritionPrefix+"/foods/barcode", `{"barcode":"`+known+`","extra":"`+query+`"}`, 400, nil)

	logs := rig.logs.String()
	if !strings.Contains(logs, nutritionPrefix) {
		t.Fatal("no access line for the nutrition routes: the check below would pass vacuously")
	}
	w := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	exposition := w.Body.String()
	for _, secret := range []string{query, nutrition.Normalize(query), "Logmarker", "logmarker", known, "0" + known, unknown, "0" + unknown, invalid,
		counted, "0" + counted} {
		if strings.Contains(logs, secret) {
			t.Errorf("API logs hold %q", secret)
		}
		if strings.Contains(exposition, secret) {
			t.Errorf("metrics hold %q", secret)
		}
	}
	// The barcode counter's only label is the closed outcome, and the lookups above reached it (not vacuous).
	matched := 0
	for _, line := range strings.Split(exposition, "\n") {
		if !strings.HasPrefix(line, "ryft_nutrition_barcode_lookups_total{") {
			continue
		}
		matched++
		if !slices.ContainsFunc([]string{`{result="hit"}`, `{result="miss"}`, `{result="conflict"}`}, func(l string) bool {
			return strings.Contains(line, l)
		}) {
			t.Errorf("barcode metric label: %s", line)
		}
	}
	if matched == 0 {
		t.Error("no ryft_nutrition_barcode_lookups_total line in /metrics: the label check above ran on nothing")
	}
	// The gap counter's only label is its closed outcome (D474).
	gapLines := 0
	for _, line := range strings.Split(exposition, "\n") {
		if !strings.HasPrefix(line, "ryft_nutrition_catalog_gap_total{") {
			continue
		}
		gapLines++
		if !slices.ContainsFunc([]string{`{result="counted"}`, `{result="off"}`, `{result="no_consent"}`, `{result="restricted"}`, `{result="error"}`},
			func(l string) bool { return strings.Contains(line, l) }) {
			t.Errorf("catalog gap metric label: %s", line)
		}
	}
	if gapLines == 0 {
		t.Error("no ryft_nutrition_catalog_gap_total line in /metrics")
	}
}

// withCatalogGaps counts unknown barcodes in the rig (D474): the test key, the rig's policy as the naming version.
func withCatalogGaps(h *handler) {
	g, err := newCatalogGaps(config.NutritionGaps{Key: testGapSecret, MinPolicyVersion: h.beta.PrivacyPolicyVersion},
		h.beta.PrivacyPolicyVersion, h.st.CountCatalogGap)
	if err != nil {
		panic(err)
	}
	h.gaps = g
}

func enableCatalogGaps(t *testing.T, rig *nutritionRig) {
	t.Helper()
	if _, _, err := rig.st.PutFlag(context.Background(), model.FeatureFlag{Key: "nutrition.catalog_gaps", Enabled: true, RolloutPct: 100}); err != nil {
		t.Fatal(err)
	}
}

// D474: the barcode answer is the same byte for byte whether the miss is counted, skipped by the switch, skipped
// for want of consent, or never offered (no counter); a hit is never counted. Custom foods are untouched. Needs
// RYFT_TEST_POSTGRES_URL.
func TestBarcodeAnswerIsTheSameWhetherTheGapIsCounted(t *testing.T) {
	rig := newNutritionRig(t, withCatalogGaps)
	plain := newNutritionRigOnPool(t, rig.pool) // the same database, no counter
	named, older := rig.account(), rig.account()
	if err := rig.st.GrantConsent(context.Background(), older, "2026-10-26", nil); err != nil {
		t.Fatal(err)
	}
	enableDiary(t, rig, named, older)
	known, unknown := fixtureEAN13("400917345101"), fixtureEAN13("400917345202")
	seedPublicFood(t, rig.pool, publicFood{name: "Gapmarker Quark", brand: "Marke G", barcodes: []fixtureBarcode{{known, "DE"}}})
	lookup := func(r *nutritionRig, user uuid.UUID, code string) (int, string) {
		t.Helper()
		resp := r.do(user, http.MethodPost, nutritionPrefix+"/foods/barcode", model.FoodBarcodeQuery{Barcode: code, Market: "DE"})
		return resp.Code, resp.Body.String()
	}
	sketch := func() []byte {
		t.Helper()
		var regs []byte
		_ = rig.pool.QueryRow(context.Background(), `SELECT registers FROM nutrition.catalog_gaps WHERE gtin=$1`, "0"+unknown).Scan(&regs)
		return regs
	}

	offCode, offBody := lookup(rig, named, unknown) // the switch is absent
	if sketch() != nil {
		t.Fatal("counted with the switch absent")
	}
	enableCatalogGaps(t, rig)
	counted := gapMetric("counted")
	onCode, onBody := lookup(rig, named, unknown)
	if gapMetric("counted")-counted != 1 || sketch() == nil {
		t.Fatal("the miss was not counted with the switch on")
	}
	noConsentCode, noConsentBody := lookup(rig, older, unknown)
	plainCode, plainBody := lookup(plain, named, unknown)
	for name, got := range map[string][2]any{"counted": {onCode, onBody}, "no consent": {noConsentCode, noConsentBody},
		"no counter": {plainCode, plainBody}} {
		if got[0] != offCode || got[1] != offBody {
			t.Errorf("%s: %v %v, the uncounted answer is %d %s", name, got[0], got[1], offCode, offBody)
		}
	}
	if offCode != http.StatusOK || !strings.Contains(offBody, `"matches":[]`) {
		t.Fatalf("the miss answered %d %s", offCode, offBody)
	}

	before := gapMetric("counted")
	if code, _ := lookup(rig, named, known); code != http.StatusOK {
		t.Fatalf("hit: %d", code)
	}
	if gapMetric("counted") != before {
		t.Error("a hit was counted")
	}
	var rows int
	if err := rig.pool.QueryRow(context.Background(), `SELECT count(*) FROM nutrition.catalog_gaps`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d gap rows (%v), want the one miss", rows, err)
	}
}
