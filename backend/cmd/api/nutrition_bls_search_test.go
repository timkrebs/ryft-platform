package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

const (
	blsSearchPage      = 50   // the API's largest page
	blsSearchMaxOffset = 1000 // store.searchFoods and search_foods_v2 stop paging here
)

// TestNutritionSearchBLSVariants measures the spelling variants on the real BLS 4.0
// import: CI's step "Nutrition search on the BLS import, variants" migrates a database
// of its own, writes the extract with scripts/etl/run_etl.py --source bls --write and
// points RYFT_BLS_SEARCH_POSTGRES_URL at it. The data lives there, so no testdb copy.
//
// "after" is POST /v1/nutrition/foods/search, every page. "before" is main's result:
// the same function with the same arguments as store.searchFoods, but $6 from
// nutrition.CatalogTranslationAlias (the DE↔EN pairs only, as before the variants).
// Ranking is logged, not asserted: whether a dish outranks the plain food is measured
// here for a later body change of search_foods_v2.
func TestNutritionSearchBLSVariants(t *testing.T) {
	dsn := os.Getenv("RYFT_BLS_SEARCH_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set RYFT_BLS_SEARCH_POSTGRES_URL to a migrated database holding the BLS import (CI's test job)")
	}
	ctx := t.Context()
	pool, err := db.Connect(ctx, dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	// The BLS code per food, from its source rows. X and Y are prepared dishes.
	codes := map[uuid.UUID]string{}
	rows, err := pool.Query(ctx, `SELECT DISTINCT ON (food_id) food_id, external_id FROM nutrition.food_sources
		WHERE provider='bls' ORDER BY food_id, external_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id uuid.UUID
		var code string
		if err := rows.Scan(&id, &code); err != nil {
			t.Fatal(err)
		}
		codes[id] = code
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(codes) < 5000 {
		t.Fatalf("%d BLS foods: the import did not run against this database", len(codes))
	}
	foodOf := func(code string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT food_id FROM nutrition.food_sources WHERE provider='bls' AND external_id=$1`,
			code).Scan(&id); err != nil {
			t.Fatalf("BLS %s: %v", code, err)
		}
		return id
	}
	isDish := func(code string) bool { return strings.HasPrefix(code, "X") || strings.HasPrefix(code, "Y") }

	rig := newNutritionRigOnPool(t, pool)
	user := rig.account()
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true,
		AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}

	after := func(q string) (hits []model.FoodSummary, capped bool) {
		t.Helper()
		for offset := 0; ; {
			r := rig.do(user, http.MethodPost, nutritionPrefix+"/foods/search",
				model.FoodSearch{Query: q, Language: "de", Market: "DE", Limit: blsSearchPage, Offset: offset})
			if r.Code != http.StatusOK {
				t.Fatalf("search %q at %d: %d %s", q, offset, r.Code, r.Body)
			}
			var page model.FoodSearchPage
			if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			hits = append(hits, page.Foods...)
			if page.NextOffset == nil {
				// The API gives no next offset past 1000: a full last page there may hide more.
				return hits, offset >= blsSearchMaxOffset && len(page.Foods) == blsSearchPage
			}
			offset = *page.NextOffset
		}
	}
	before := func(q string) (ids []uuid.UUID, capped bool) {
		t.Helper()
		query := nutrition.Normalize(q)
		alias := nutrition.CatalogTranslationAlias(query, "de", "DE")
		for offset := 0; ; offset += blsSearchPage {
			var page []uuid.UUID
			err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
				// The RLS scope nutrition.account() reads, as setNutritionScope sets it.
				if _, err := tx.Exec(ctx, `SELECT set_config('ryft.nutrition_user', $1, true)`, user.String()); err != nil {
					return err
				}
				rows, err := tx.Query(ctx, `SELECT id FROM nutrition.search_foods_v2($1,$2,$3,$4,$5,$6)`,
					query, "de", "DE", blsSearchPage+1, offset, alias)
				if err != nil {
					return err
				}
				page, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				return err
			})
			if err != nil {
				t.Fatalf("before %q at %d: %v", q, offset, err)
			}
			more := len(page) > blsSearchPage
			ids = append(ids, page[:min(len(page), blsSearchPage)]...)
			if !more || offset+blsSearchPage > blsSearchMaxOffset {
				return ids, more
			}
		}
	}
	firstRank := func(hits []model.FoodSummary, dish bool) int {
		for i, hit := range hits {
			if code, ok := codes[hit.ID]; ok && isDish(code) == dish {
				return i + 1
			}
		}
		return 0
	}
	ids := func(hits []model.FoodSummary) map[uuid.UUID]bool {
		out := make(map[uuid.UUID]bool, len(hits))
		for _, hit := range hits {
			out[hit.ID] = true
		}
		return out
	}

	queries := []string{"brokkoli", "broccoli", "moehre", "mohre", "möhre", "karotte", "mohrrube", "mohrrübe",
		"muesli", "müsli", "skyr", "magerquark", "haferflocken", "haferdrink", "jogurt", "joghurt", "spagetti", "kaese"}
	found := map[string]map[uuid.UUID]bool{}
	capped := map[string]bool{}
	dishFirst := 0
	for _, q := range queries {
		was, wasCapped := before(q)
		hits, isCapped := after(q)
		found[q], capped[q] = ids(hits), isCapped || wasCapped
		// One row per food: a food twice across pages would count twice.
		if len(found[q]) != len(hits) {
			t.Errorf("%s: %d hits but %d foods", q, len(hits), len(found[q]))
		}
		top := make([]string, 0, 5)
		for _, hit := range hits[:min(len(hits), 5)] {
			top = append(top, hit.Name)
		}
		plain, dish := firstRank(hits, false), firstRank(hits, true)
		if dish > 0 && dish <= 10 && (plain == 0 || dish < plain) {
			dishFirst++
		}
		note := ""
		if capped[q] {
			note = " (capped at the API's paging limit)"
		}
		t.Logf("variant %s before=%d after=%d top5=%q first_plain=%d first_dish=%d%s", q, len(was), len(hits), top, plain, dish, note)
		if len(hits) < len(was) {
			t.Errorf("%s: after=%d below before=%d", q, len(hits), len(was))
		}
	}
	t.Logf("variant summary: a dish outranks the first plain food in the top 10 for %d of %d queries (0 = none ranked)",
		dishFirst, len(queries))

	// A variant reaches every generic food named in the catalog's spelling: the alias ($6)
	// matches generic names equal to or starting with it. Word matches inside a name
	// ("Romanesco broccoli", "Quiche … mit Broccoli") stay with the primary query, so the
	// catalog spelling may find more; that difference is logged.
	named := func(prefix string) map[uuid.UUID]bool {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT DISTINCT f.id FROM nutrition.foods f JOIN nutrition.food_names n ON n.food_id=f.id
			WHERE f.status='active' AND f.owner_user_id IS NULL AND f.food_type='generic' AND n.normalized LIKE $1 || '%'`, prefix)
		if err != nil {
			t.Fatal(err)
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[uuid.UUID]bool, len(list))
		for _, id := range list {
			out[id] = true
		}
		return out
	}
	for _, c := range []struct {
		variant, spelling, compare string
		required                   bool
	}{
		{"brokkoli", "broccoli", "broccoli", true},
		{"moehre", "mohre", "möhre", true},
		{"muesli", "musli", "müsli", true}, // "musli…" is the German name: the English one is "Muesli"
		{"jogurt", "joghurt", "joghurt", false},
		{"spagetti", "spaghetti", "", false},
		{"kaese", "kase", "", false},
	} {
		if alias := nutrition.CatalogSearchAlias(c.variant, "de", "DE"); alias != c.spelling {
			t.Fatalf("%s: alias %q, want %q", c.variant, alias, c.spelling)
		}
		want := named(c.spelling)
		if c.required && len(want) == 0 {
			t.Errorf("%s: no generic food named %q… in the import", c.variant, c.spelling)
		}
		missing := 0
		for id := range want {
			if !found[c.variant][id] {
				missing++
			}
		}
		switch {
		case capped[c.variant]:
			t.Errorf("%s: capped at the paging limit, the named foods cannot be checked", c.variant)
		case missing > 0:
			t.Errorf("%s: misses %d of the %d generic foods named %q…", c.variant, missing, len(want), c.spelling)
		}
		if c.compare != "" {
			onlyVariant, onlyCompare := 0, 0
			for id := range found[c.variant] {
				if !found[c.compare][id] {
					onlyVariant++
				}
			}
			for id := range found[c.compare] {
				if !found[c.variant][id] {
					onlyCompare++
				}
			}
			t.Logf("variant %s vs %s: named %q…=%d only_%s=%d only_%s=%d", c.variant, c.compare, c.spelling, len(want),
				c.variant, onlyVariant, c.compare, onlyCompare)
		}
	}

	// Raw and cooked broccoli stay two foods, and the variant finds both.
	raw, cooked := foodOf("G312100"), foodOf("G312132")
	if raw == cooked {
		t.Errorf("G312100 and G312132 are one food %s", raw)
	}
	if !found["brokkoli"][raw] || !found["brokkoli"][cooked] {
		t.Errorf("brokkoli: raw found %t, cooked found %t", found["brokkoli"][raw], found["brokkoli"][cooked])
	}
}
