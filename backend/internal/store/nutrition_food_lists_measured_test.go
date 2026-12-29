package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// Realistic personal data for the food lists (D476), written set-based as the schema owner. Every meal has its
// request row (0043's FK), a 32-byte request hash and a closed meal type; every item is a 100 g snapshot of a
// catalog food (or, for the heavy account, of one of its custom foods) saved at its eating time.
const (
	measuredCatalogSQL = `INSERT INTO nutrition.foods(id,canonical_name,food_type,quality)
		SELECT md5('ryft list food '||i)::uuid,'List fixture '||i,'generic','source_reported' FROM generate_series(1,200) i`
	measuredSourcesSQL = `INSERT INTO nutrition.food_sources(id,food_id,provider,external_id,dataset_version,license_identifier)
		SELECT id,id,'ryft',id::text,'list-measured','RYFT' FROM nutrition.foods WHERE canonical_name LIKE 'List fixture %'`
	measuredNamesSQL = `INSERT INTO nutrition.food_names(food_id,source_id,language,label,normalized)
		SELECT id,id,'en',canonical_name,lower(canonical_name) FROM nutrition.foods WHERE canonical_name LIKE 'List fixture %'
		UNION ALL
		SELECT id,id,'de','Liste '||canonical_name,lower('liste '||canonical_name) FROM nutrition.foods WHERE canonical_name LIKE 'List fixture %'`
	measuredNutrientsSQL = `INSERT INTO nutrition.nutrient_values(food_id,source_id,code,amount,reference_amount,reference_unit,method,quality)
		SELECT f.id,f.id,c.code,c.amount,100,'g','synthetic','source_reported'
		FROM nutrition.foods f CROSS JOIN (VALUES ('energy_kcal',150::numeric),('protein',5),('carbohydrates',20),('fat',4)) c(code,amount)
		WHERE f.canonical_name LIKE 'List fixture %'`
	measuredCustomSQL = `INSERT INTO nutrition.foods(id,owner_user_id,canonical_name,food_type,quality,created_at)
		SELECT md5('ryft list custom '||$1::uuid::text||'-'||i)::uuid,$1::uuid,'Custom fixture '||i,'custom','user_reported',
			now()-i*interval '1 day'
		FROM generate_series(1,60) i`
	measuredFavoritesSQL = `INSERT INTO nutrition.food_favorites(user_id,food_id,created_at)
		SELECT $1::uuid,md5('ryft list food '||i)::uuid,now()-i*interval '1 hour' FROM generate_series(1,150) i`
	// $2 days of diary, 4 or 5 meals a day (k), 3 to 5 items a meal (p).
	measuredRequestsSQL = `INSERT INTO nutrition.meal_requests(user_id,request_id)
		SELECT $1::uuid,md5('meal '||$1::uuid::text||'-'||d||'-'||k)::uuid
		FROM generate_series(0,$2::int-1) d, generate_series(0,3+(d%2)) k`
	measuredMealsSQL = `INSERT INTO nutrition.meals(id,user_id,client_request_id,request_hash,consumed_at,timezone,local_date,
			meal_type,input_method,name,notes,created_at)
		SELECT md5(v.mkey)::uuid,$1::uuid,md5(v.mkey)::uuid,sha256(convert_to(v.mkey,'UTF8')),v.eaten,'UTC',
			(v.eaten AT TIME ZONE 'UTC')::date,(ARRAY['breakfast','lunch','dinner','snack','other'])[k+1],'manual_search','','',v.eaten
		FROM generate_series(0,$2::int-1) d, generate_series(0,3+(d%2)) k,
			LATERAL (SELECT 'meal '||$1::uuid::text||'-'||d||'-'||k AS mkey,
				date_trunc('day',now())-(d+1)*interval '1 day'+(7+k*4)*interval '1 hour' AS eaten) v`
	measuredItemsSQL = `INSERT INTO nutrition.meal_items(id,meal_id,user_id,position,food_id,food_name,brand,quantity,unit,
			weight_g,nutrients,sources,calculation_version,created_at)
		SELECT md5('item '||$1::uuid::text||'-'||d||'-'||k||'-'||p)::uuid,md5('meal '||$1::uuid::text||'-'||d||'-'||k)::uuid,
			$1::uuid,p,
			CASE WHEN $3::bool AND p=0 AND k=4 THEN md5('ryft list custom '||$1::uuid::text||'-'||((d%60)+1))::uuid
				ELSE md5('ryft list food '||(((d*7+k*13+p*31)%200)+1))::uuid END,
			'Fixture','',100,'g',100,'{}','[]',1,
			date_trunc('day',now())-(d+1)*interval '1 day'+(7+k*4)*interval '1 hour'
		FROM generate_series(0,$2::int-1) d, generate_series(0,3+(d%2)) k, generate_series(0,2+((d+k)%3)) p`
)

// TestFoodListsMeasured seeds one heavy account (2 years, ~13k items over 200 foods, 150 favourites, 60 custom
// foods) beside 50 accounts with ~1k items each, then measures each list's page SQL (EXPLAIN ANALYZE as the api
// role under RLS) and the full FoodList call, first page and second page. It logs p50/p95 and the plan's indexes
// and fails when Recent does not use nutrition_items_user_recent or any plan scans meal_items sequentially. No
// latency threshold: CI machines vary.
func TestFoodListsMeasured(t *testing.T) {
	ctx := t.Context()
	st, root, heavy, _ := nutritionTestStore(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := root.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	seeded := time.Now()
	for _, sql := range []string{measuredCatalogSQL, measuredSourcesSQL, measuredNamesSQL, measuredNutrientsSQL} {
		exec(sql)
	}
	exec(measuredCustomSQL, heavy)
	exec(measuredFavoritesSQL, heavy)
	diary := func(user uuid.UUID, days int, custom bool) {
		exec(measuredRequestsSQL, user, days)
		exec(measuredMealsSQL, user, days)
		exec(measuredItemsSQL, user, days, custom)
	}
	diary(heavy, 730, true)
	for range 50 {
		other := uuid.New()
		if _, err := st.EnsureUser(ctx, Identity{ID: other}); err != nil {
			t.Fatal(err)
		}
		diary(other, 60, false)
	}
	exec(`VACUUM (ANALYZE) nutrition.meal_items, nutrition.meals, nutrition.foods, nutrition.food_favorites,
		nutrition.food_names, nutrition.nutrient_values, nutrition.portions`)
	var mine, all, window int
	if err := root.QueryRow(ctx, `SELECT count(*) FILTER (WHERE user_id=$1), count(*),
		count(*) FILTER (WHERE user_id=$1 AND created_at>=now()-interval '90 days') FROM nutrition.meal_items`, heavy).
		Scan(&mine, &all, &window); err != nil {
		t.Fatal(err)
	}
	var version string
	if err := root.QueryRow(ctx, "SHOW server_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Logf("PostgreSQL %s: heavy account %d items (%d in 90 days), %d items in all, seeded in %s",
		version, mine, window, all, time.Since(seeded).Round(time.Millisecond))

	for _, kind := range foodListKindNames {
		q := model.FoodListQuery{Kind: kind, Language: "de-DE", Market: "DE"}
		first := foodListPage(t, st, heavy, q)
		if len(first.Foods) != foodListLimit || first.NextCursor == nil {
			t.Fatalf("%s first page: %d foods, next %v", kind, len(first.Foods), first.NextCursor)
		}
		second := foodListPage(t, st, heavy, model.FoodListQuery{Kind: kind, Language: "de-DE", Market: "DE", Cursor: *first.NextCursor})
		if len(second.Foods) == 0 || slices.ContainsFunc(second.Foods, func(f model.FoodSummary) bool {
			return slices.ContainsFunc(first.Foods, func(g model.FoodSummary) bool { return g.ID == f.ID })
		}) {
			t.Fatalf("%s second page repeats or is empty: %d foods", kind, len(second.Foods))
		}
		after, ok := decodeFoodListCursor(heavy, foodListKinds[kind].tag, *first.NextCursor)
		if !ok {
			t.Fatal("own cursor refused")
		}
		err := st.nutritionTx(ctx, heavy, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			for _, page := range []struct {
				name   string
				offset int
			}{{"page 1", 0}, {"page 2", after}} {
				indexes := probeFoodListSQL(t, ctx, tx, kind+" "+page.name, foodListKinds[kind].sql,
					heavy, "de-de", "de", page.offset, foodListLimit+1)
				if kind == model.FoodListRecent && !slices.Contains(indexes, "nutrition_items_user_recent") {
					t.Errorf("%s %s does not use nutrition_items_user_recent: %v", kind, page.name, indexes)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, page := range []struct {
			name   string
			cursor string
		}{{"page 1", ""}, {"page 2", *first.NextCursor}} {
			var durations []time.Duration
			for range 41 {
				start := time.Now()
				foodListPage(t, st, heavy, model.FoodListQuery{Kind: kind, Language: "de-DE", Market: "DE", Cursor: page.cursor})
				durations = append(durations, time.Since(start))
			}
			samples := durations[1:]
			slices.Sort(samples)
			t.Logf("%s %s FoodList wall clock p50 %s p95 %s", kind, page.name,
				samples[19].Round(time.Microsecond), samples[37].Round(time.Microsecond))
		}
	}
	t.Fatal("TEMPORARY: fail so CI prints the measurement above (reverted in the next commit)")
}

// probeFoodListSQL runs EXPLAIN ANALYZE 41 times, logs p50/p95 of the execution time (the first run warms the
// cache and is dropped) and returns the indexes the plan uses. A sequential scan of meal_items fails the test.
func probeFoodListSQL(t *testing.T, ctx context.Context, tx pgx.Tx, name, sql string, args ...any) []string {
	t.Helper()
	var durations []float64
	var indexes []string
	for i := range 41 {
		var raw []byte
		if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var plan []struct {
			Plan     map[string]any `json:"Plan"`
			Duration float64        `json:"Execution Time"`
		}
		if err := json.Unmarshal(raw, &plan); err != nil || len(plan) != 1 {
			t.Fatalf("%s plan: %v", name, err)
		}
		var seen []string
		walkPlan(plan[0].Plan, func(node map[string]any) {
			if i == 0 && node["Node Type"] == "Seq Scan" && node["Relation Name"] == "meal_items" {
				t.Errorf("%s scans meal_items sequentially", name)
			}
			if index, ok := node["Index Name"].(string); ok && !slices.Contains(seen, index) {
				seen = append(seen, index)
			}
		})
		if i == 0 {
			slices.Sort(seen)
			indexes = seen
		}
		durations = append(durations, plan[0].Duration)
	}
	samples := durations[1:]
	slices.Sort(samples)
	t.Logf("%s PostgreSQL execution p50 %.3f ms p95 %.3f ms, indexes %v", name, samples[19], samples[37], indexes)
	return indexes
}

func walkPlan(node map[string]any, visit func(map[string]any)) {
	visit(node)
	children, _ := node["Plans"].([]any)
	for _, child := range children {
		if c, ok := child.(map[string]any); ok {
			walkPlan(c, visit)
		}
	}
}
