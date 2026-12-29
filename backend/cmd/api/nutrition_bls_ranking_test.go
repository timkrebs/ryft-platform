package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

const (
	rankingPage      = 50   // the API's largest page
	rankingMaxOffset = 1000 // store.searchFoods and search_foods_v2 stop paging here
)

// The body 0128 replaced, for the rolled-back "before" measurement.
const rankingBody0061 = "../../internal/db/migrations/0061_rank_staples_before_bls_ties.sql"

// The queries of the BLS variant measurement (#505), in its order.
var rankingQueries = []string{"brokkoli", "broccoli", "moehre", "mohre", "möhre", "karotte", "mohrrube", "mohrrübe",
	"muesli", "müsli", "skyr", "magerquark", "haferflocken", "haferdrink", "jogurt", "joghurt", "spagetti", "kaese"}

// #505's query-side spelling variants, which main's CatalogSearchAlias does not have yet: passed as $6.
var rankingAliases505 = []struct{ query, alias string }{
	{"brokkoli", "broccoli"}, {"moehre", "mohre"}, {"muesli", "musli"},
	{"jogurt", "joghurt"}, {"kaese", "kase"}, {"spagetti", "spaghetti"},
}

type rankingHit struct {
	id    uuid.UUID
	label string
}

// rankingFirst is the 1-based rank of the first dish (or the first plain food), 0 = none.
// dishes is 0128's rule: a food with a BLS source coded X or Y; plain is every other food.
func rankingFirst(hits []rankingHit, dishes map[uuid.UUID]bool, dish bool) int {
	for i, hit := range hits {
		if dishes[hit.id] == dish {
			return i + 1
		}
	}
	return 0
}

func rankingTop5(hits []rankingHit) []string {
	out := make([]string, 0, 5)
	for _, hit := range hits[:min(len(hits), 5)] {
		out = append(out, hit.label)
	}
	return out
}

func rankingScope(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	// The RLS scope nutrition.account() reads, as the store's setNutritionScope sets it.
	_, err := tx.Exec(ctx, `SELECT set_config('ryft.nutrition_user', $1, true)`, user.String())
	return err
}

// rankingSQLSearch pages through search_foods_v2 in tx (scope already set), as store.searchFoods
// calls it, with $6 given explicitly.
func rankingSQLSearch(ctx context.Context, tx pgx.Tx, query, alias string) ([]rankingHit, error) {
	var hits []rankingHit
	for offset := 0; ; offset += rankingPage {
		rows, err := tx.Query(ctx, `SELECT id, label FROM nutrition.search_foods_v2($1,$2,$3,$4,$5,$6)`,
			query, "de", "DE", rankingPage+1, offset, alias)
		if err != nil {
			return nil, err
		}
		page, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (rankingHit, error) {
			var hit rankingHit
			err := row.Scan(&hit.id, &hit.label)
			return hit, err
		})
		if err != nil {
			return nil, err
		}
		more := len(page) > rankingPage
		hits = append(hits, page[:min(len(page), rankingPage)]...)
		if !more || offset+rankingPage > rankingMaxOffset {
			return hits, nil
		}
	}
}

// rankingInnerQuery is the function's inner query: EXPLAIN shows only a Function Scan to the
// caller, so the owner explains the query itself with the same scope and parameters.
func rankingInnerQuery(ctx context.Context, tx pgx.Tx) (string, error) {
	var sql string
	err := tx.QueryRow(ctx, `SELECT split_part(prosrc, '$query$', 2) FROM pg_proc
		WHERE oid='nutrition.search_foods_v2(text,text,text,integer,integer,text)'::regprocedure`).Scan(&sql)
	if err == nil && strings.TrimSpace(sql) == "" {
		err = fmt.Errorf("search_foods_v2 has no $query$ body")
	}
	return sql, err
}

// rankingFunctionSettings applies the function's SET clauses (proconfig) to tx, so that the inner
// query, explained outside the function, is planned as the function plans it (0128: enable_seqscan).
func rankingFunctionSettings(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config(split_part(c,'=',1), substr(c,strpos(c,'=')+1), true)
		FROM pg_proc, unnest(proconfig) c
		WHERE pg_proc.oid='nutrition.search_foods_v2(text,text,text,integer,integer,text)'::regprocedure`)
	return err
}

// rankingIndexNodes lists, in every node of a JSON plan (its children, CTEs and subplans all sit
// under "Plans"), each index read as "<Node Type> on <Index Name>" and each sequential scan as
// "Seq Scan on <Relation Name>".
func rankingIndexNodes(node any, into *[]string) {
	switch v := node.(type) {
	case map[string]any:
		kind, _ := v["Node Type"].(string)
		if name, ok := v["Index Name"].(string); ok {
			*into = append(*into, kind+" on "+name)
		} else if relation, ok := v["Relation Name"].(string); ok && kind == "Seq Scan" {
			*into = append(*into, kind+" on "+relation)
		}
		for _, value := range v {
			rankingIndexNodes(value, into)
		}
	case []any:
		for _, value := range v {
			rankingIndexNodes(value, into)
		}
	}
}

// rankingNamesIndex reports whether a node reads one of food_names' search indexes (nutrition_names_*).
func rankingNamesIndex(nodes []string) bool {
	return slices.ContainsFunc(nodes, func(node string) bool { return strings.Contains(node, " on nutrition_names_") })
}

// rankingProbe runs EXPLAIN (ANALYZE, FORMAT JSON) 41 times: the p95 of the last 40 executions
// and the index nodes of the median run's plan.
func rankingProbe(ctx context.Context, tx pgx.Tx, sql string, args ...any) (float64, []string, error) {
	type run struct {
		duration float64
		nodes    []string
	}
	runs := make([]run, 0, 41)
	for range 41 {
		var raw []byte
		if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
			return 0, nil, err
		}
		var plan []struct {
			Duration float64 `json:"Execution Time"`
			Plan     any     `json:"Plan"`
		}
		if err := json.Unmarshal(raw, &plan); err != nil {
			return 0, nil, err
		}
		if len(plan) != 1 {
			return 0, nil, fmt.Errorf("EXPLAIN returned %d plans", len(plan))
		}
		r := run{duration: plan[0].Duration}
		rankingIndexNodes(plan[0].Plan, &r.nodes)
		slices.Sort(r.nodes)
		runs = append(runs, r)
	}
	samples := runs[1:] // the first run warms the cache
	slices.SortFunc(samples, func(a, b run) int {
		switch {
		case a.duration < b.duration:
			return -1
		case a.duration > b.duration:
			return 1
		}
		return 0
	})
	return samples[37].duration, samples[20].nodes, nil // the 38th of 40; the median run's plan
}

// TestNutritionSearchBLSRanking measures 0128 (D473) on the real BLS 4.0 import: CI's step
// "Nutrition ranking on the BLS import" migrates a database of its own, writes the extract with
// scripts/etl/run_etl.py --source bls --write and points RYFT_BLS_SEARCH_POSTGRES_URL at it.
//
// Asserted: through POST /v1/nutrition/foods/search, whenever a query finds both, the first plain
// food ranks before the first dish (a query with no plain food passes as no_plain); the same with
// #505's aliases passed as $6; haferflocken's top 5 holds the plain oats; at least 1,000 dishes are
// imported. Against 0061's body without the compact index (in a transaction that is rolled back):
// fewer queries rank plain first there than on 0128, and the narrow search's median plan reads no
// nutrition_names_* index there but does on 0128. Logged only: the p95s, narrow and broad.
func TestNutritionSearchBLSRanking(t *testing.T) {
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

	// Per BLS food: dish as the migration decides it (any bls source coded X or Y), and its codes.
	dishes := map[uuid.UUID]bool{}
	foodOf := map[string]uuid.UUID{}
	rows, err := pool.Query(ctx, `SELECT food_id, bool_or(left(external_id,1) IN ('X','Y')), array_agg(external_id)
		FROM nutrition.food_sources WHERE provider='bls' GROUP BY food_id`)
	if err != nil {
		t.Fatal(err)
	}
	foods, dishCount := 0, 0
	for rows.Next() {
		var id uuid.UUID
		var dish bool
		var codes []string
		if err := rows.Scan(&id, &dish, &codes); err != nil {
			t.Fatal(err)
		}
		foods++
		if dish {
			dishes[id] = true
			dishCount++
		}
		for _, code := range codes {
			foodOf[code] = id
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// Not vacuous: the import holds the BLS foods and among them the prepared dishes (2,050 in BLS 4.0).
	if foods < 5000 || dishCount < 1000 {
		t.Fatalf("%d BLS foods, %d dishes: the import did not run against this database", foods, dishCount)
	}
	t.Logf("ranking import: %d BLS foods, %d dishes", foods, dishCount)
	// The import does not analyze; the plans below should see the statistics production has.
	if _, err := pool.Exec(ctx, `ANALYZE nutrition.foods, nutrition.food_sources, nutrition.food_names`); err != nil {
		t.Fatal(err)
	}

	rig := newNutritionRigOnPool(t, pool)
	user := rig.account()
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true,
		AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}

	apiSearch := func(q string) []rankingHit {
		t.Helper()
		var hits []rankingHit
		for offset := 0; ; {
			r := rig.do(user, http.MethodPost, nutritionPrefix+"/foods/search",
				model.FoodSearch{Query: q, Language: "de", Market: "DE", Limit: rankingPage, Offset: offset})
			if r.Code != http.StatusOK {
				t.Fatalf("search %q at %d: %d %s", q, offset, r.Code, r.Body)
			}
			var page model.FoodSearchPage
			if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, food := range page.Foods {
				hits = append(hits, rankingHit{id: food.ID, label: food.Name})
			}
			if page.NextOffset == nil {
				return hits
			}
			offset = *page.NextOffset
		}
	}
	// evaluate logs one query and reports whether plain came first or no plain food was found.
	evaluate := func(tag, q string, hits []rankingHit, assert bool) (plainFirst, noPlain bool) {
		t.Helper()
		ids := make(map[uuid.UUID]bool, len(hits))
		for _, hit := range hits {
			ids[hit.id] = true
		}
		if len(ids) != len(hits) {
			t.Errorf("%s %s: %d hits but %d foods", tag, q, len(hits), len(ids))
		}
		plain, dish := rankingFirst(hits, dishes, false), rankingFirst(hits, dishes, true)
		note := ""
		switch {
		case plain == 0:
			noPlain, note = true, " no_plain"
		case dish == 0 || plain < dish:
			plainFirst = true
		case assert:
			t.Errorf("%s %s: the first dish (rank %d) is ahead of the first plain food (rank %d)", tag, q, dish, plain)
		}
		t.Logf("%s %s hits=%d first_plain=%d first_dish=%d top5=%q%s", tag, q, len(hits), plain, dish, rankingTop5(hits), note)
		return plainFirst, noPlain
	}

	// After: the API on 0128.
	plainFirst, noPlain := 0, 0
	for _, q := range rankingQueries {
		hits := apiSearch(q)
		first, none := evaluate("ranking", q, hits, true)
		if first {
			plainFirst++
		}
		if none {
			noPlain++
		}
		if q != "haferflocken" {
			continue
		}
		// Plain oats. C133000 "Hafer Flocken" is a curated twin of the USDA rolled-oats staple
		// (scripts/etl/bls_curation.v1.json), so --source bls alone skips it; "Hafer Flocken,
		// gekocht" (C133032) is then the plain oats food. Whichever is imported must be in the top 5.
		want := ""
		for _, code := range []string{"C133000", "C133032"} {
			if _, ok := foodOf[code]; want == "" && ok {
				want = code
			}
		}
		if want == "" {
			t.Errorf("haferflocken: neither C133000 nor C133032 is imported")
			continue
		}
		inTop := false
		for _, hit := range hits[:min(len(hits), 5)] {
			inTop = inTop || hit.id == foodOf[want]
		}
		t.Logf("ranking haferflocken plain oats %s in top5=%t", want, inTop)
		if !inTop {
			t.Errorf("haferflocken: plain oats %s not in the top 5 %q", want, rankingTop5(hits))
		}
	}
	t.Logf("ranking summary: plain before dish in %d of %d (no_plain %d)", plainFirst, len(rankingQueries), noPlain)

	// #505's aliases at the SQL level, on 0128's body.
	err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := rankingScope(ctx, tx, user); err != nil {
			return err
		}
		for _, a := range rankingAliases505 {
			hits, err := rankingSQLSearch(ctx, tx, nutrition.Normalize(a.query), a.alias)
			if err != nil {
				return fmt.Errorf("%s with %s: %w", a.query, a.alias, err)
			}
			evaluate("ranking-with-505-alias", a.query+"->"+a.alias, hits, true)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The narrow probe: a normalized multi-word BLS name of at least 24 characters that one food carries.
	var probe string
	if err := pool.QueryRow(ctx, `SELECT n.normalized FROM nutrition.food_names n
		JOIN nutrition.food_sources s ON s.id=n.source_id AND s.provider='bls'
		WHERE length(n.normalized)>=24 AND strpos(n.normalized,' ')>0
		GROUP BY n.normalized HAVING count(DISTINCT n.food_id)=1
		ORDER BY n.normalized LIMIT 1`).Scan(&probe); err != nil {
		t.Fatalf("narrow probe: %v", err)
	}
	probeQuery := nutrition.Normalize(probe)
	probeArgs := []any{probeQuery, "de", "DE", 21, 0, nutrition.CatalogSearchAlias(probeQuery, "de", "DE")}
	// A broad one-word query, logged before and after: the cost of the dish key on many candidates.
	broadArgs := []any{"milch", "de", "DE", 21, 0, nutrition.CatalogSearchAlias("milch", "de", "DE")}

	// Before: 0061's body and no compact index, in a transaction that is rolled back. It holds an
	// ACCESS EXCLUSIVE lock on food_names until then, so nothing else runs meanwhile.
	body0061, err := os.ReadFile(rankingBody0061)
	if err != nil {
		t.Fatal(err)
	}
	var beforeP95, beforeBroadP95, afterBroadP95 float64
	var beforeIndexes, beforeBroadIndexes, afterBroadIndexes []string
	beforeFirst, beforeNoPlain := 0, 0
	func() {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) // the point: 0061's body and the dropped index never commit
		if err := rankingScope(ctx, tx, user); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(body0061)); err != nil {
			t.Fatalf("re-create 0061's body: %v", err)
		}
		if _, err := tx.Exec(ctx, `DROP INDEX nutrition.nutrition_names_compact`); err != nil {
			t.Fatal(err)
		}
		for _, q := range rankingQueries {
			query := nutrition.Normalize(q)
			hits, err := rankingSQLSearch(ctx, tx, query, nutrition.CatalogSearchAlias(query, "de", "DE"))
			if err != nil {
				t.Fatalf("before %s: %v", q, err)
			}
			first, none := evaluate("ranking-before", q, hits, false)
			if first {
				beforeFirst++
			}
			if none {
				beforeNoPlain++
			}
		}
		sql, err := rankingInnerQuery(ctx, tx)
		if err != nil {
			t.Fatal(err)
		}
		if err := rankingFunctionSettings(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if beforeP95, beforeIndexes, err = rankingProbe(ctx, tx, sql, probeArgs...); err != nil {
			t.Fatalf("narrow before: %v", err)
		}
		if beforeBroadP95, beforeBroadIndexes, err = rankingProbe(ctx, tx, sql, broadArgs...); err != nil {
			t.Fatalf("broad before: %v", err)
		}
	}()
	t.Logf("ranking-before summary: plain before dish in %d of %d (no_plain %d)", beforeFirst, len(rankingQueries), beforeNoPlain)
	// 0128 is the fix: on 0061 a dish led somewhere (jogurt, joghurt and kaese in #505's run).
	if beforeFirst >= plainFirst {
		t.Errorf("plain before dish in %d of %d on 0061 and %d on 0128: 0128 changes nothing measured here",
			beforeFirst, len(rankingQueries), plainFirst)
	}

	// After: the same probe on 0128's body.
	var afterP95 float64
	var afterIndexes, afterPlan []string
	err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := rankingScope(ctx, tx, user); err != nil {
			return err
		}
		sql, err := rankingInnerQuery(ctx, tx)
		if err != nil {
			return err
		}
		if err := rankingFunctionSettings(ctx, tx); err != nil {
			return err
		}
		if afterP95, afterIndexes, err = rankingProbe(ctx, tx, sql, probeArgs...); err != nil {
			return err
		}
		if afterBroadP95, afterBroadIndexes, err = rankingProbe(ctx, tx, sql, broadArgs...); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+sql, probeArgs...)
		if err != nil {
			return err
		}
		if afterPlan, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		// The same 0128 body with sequential scans allowed (the function's SET clause undone for this
		// transaction only): logged, so D473 can say what enable_seqscan=off itself buys.
		if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = on"); err != nil {
			return err
		}
		narrowP95, narrowNodes, err := rankingProbe(ctx, tx, sql, probeArgs...)
		if err != nil {
			return err
		}
		broadP95, broadNodes, err := rankingProbe(ctx, tx, sql, broadArgs...)
		if err != nil {
			return err
		}
		t.Logf("seqscan-on narrow p95=%.3fms indexes=%q broad p95=%.3fms indexes=%q", narrowP95, narrowNodes, broadP95, broadNodes)
		return nil
	})
	if err != nil {
		t.Fatalf("narrow after: %v", err)
	}
	t.Logf("narrow probe %q (%d chars)", probeQuery, len(probeQuery))
	t.Logf("narrow before p95=%.3fms indexes=%q after p95=%.3fms indexes=%q", beforeP95, beforeIndexes, afterP95, afterIndexes)
	t.Logf("broad milch before p95=%.3fms indexes=%q after p95=%.3fms indexes=%q",
		beforeBroadP95, beforeBroadIndexes, afterBroadP95, afterBroadIndexes)
	t.Logf("narrow after plan:\n%s", strings.Join(afterPlan, "\n"))
	// The median run's plan on 0128 reads food_names through a search index. The 0061 plan is only logged: on
	// the OFF batch it read none (26 ms), but on this smaller BLS-only table the planner's choice may differ.
	if !rankingNamesIndex(afterIndexes) {
		t.Errorf("the narrow search on 0128 reads no nutrition_names_* index: %q", afterIndexes)
	}
	if slices.Contains(afterIndexes, "Seq Scan on food_names") {
		t.Errorf("the narrow search on 0128 still scans food_names: %q", afterIndexes)
	}
	// Same run, same data, same connection: 0061 took ~110 ms here (CI, PR #507 round 1), the
	// indexed branches a fraction of it, so this margin is wide; the plan checks above are the
	// deterministic part.
	if afterP95 >= beforeP95 {
		t.Errorf("the narrow search is not faster on 0128: p95 %.3f ms against %.3f ms on 0061", afterP95, beforeP95)
	}
}
