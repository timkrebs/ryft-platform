package db

import (
	"testing"

	"github.com/google/uuid"
)

// 0131 (D474 point 19): only the full rollout counts. An allow-list, alone or next to rollout 100, counts nobody,
// not even the listed account: a sketch of a few known accounts would pass k and protect none of them.
func TestCatalogGapCountsOnlyAtFullRollout(t *testing.T) {
	pool := freshDB(t, true)
	ctx := t.Context()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2027-01-15')`, user); err != nil {
		t.Fatal(err)
	}
	count := func() string {
		t.Helper()
		return scalar[string](t, pool, `SELECT nutrition.api_count_catalog_gap($1, '04006040197012', '\x0102030405060708'::bytea, 7, 3, '2027-01-15')`, user)
	}
	for _, tc := range []struct {
		name    string
		enabled bool
		pct     int
		allow   []uuid.UUID
		want    string
	}{
		{"allow-list only", true, 0, []uuid.UUID{user}, "off"},
		{"allow-list next to a partial rollout", true, 50, []uuid.UUID{user}, "off"},
		{"allow-list next to rollout 100", true, 100, []uuid.UUID{user}, "off"},
		{"allow-list of another account next to rollout 100", true, 100, []uuid.UUID{uuid.New()}, "off"},
		{"rollout 100, disabled", false, 100, nil, "off"},
		{"rollout 99", true, 99, nil, "off"},
		{"rollout 100, no allow-list", true, 100, nil, "counted"},
	} {
		if tc.allow == nil {
			tc.allow = []uuid.UUID{}
		}
		if _, err := pool.Exec(ctx, `INSERT INTO feature_flags (key, enabled, rollout_pct, allow_user_ids)
			VALUES ('nutrition.catalog_gaps', $1, $2, $3)
			ON CONFLICT (key) DO UPDATE SET enabled = EXCLUDED.enabled, rollout_pct = EXCLUDED.rollout_pct,
				allow_user_ids = EXCLUDED.allow_user_ids`, tc.enabled, tc.pct, tc.allow); err != nil {
			t.Fatal(err)
		}
		got := count()
		rows := scalar[int](t, pool, `SELECT count(*)::int FROM nutrition.catalog_gaps`)
		if got != tc.want || (tc.want == "off") != (rows == 0) {
			t.Errorf("%s: %s with %d rows, want %s", tc.name, got, rows, tc.want)
		}
	}
}

// 0131 (D474): the gap table has RLS and no grant to any role; the api may count and purge, the ETL role may read
// the report, and nothing else; the three functions are SECURITY DEFINER with a fixed search_path. Needs
// RYFT_TEST_POSTGRES_URL.
func TestCatalogGapsClosed(t *testing.T) {
	pool := freshDB(t, true)
	if err := Migrate(t.Context(), pool, quiet); err != nil {
		t.Fatal(err)
	}
	// The report is a GTIN and a bucket, nothing per month: one month's sketch can be below k.
	if got := scalar[string](t, pool, `SELECT pg_get_function_result('nutrition.etl_catalog_gaps(integer)'::regprocedure)`); got != "TABLE(gtin text, accounts text)" {
		t.Errorf("etl_catalog_gaps returns %s", got)
	}
	const table = "nutrition.catalog_gaps"
	if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid=$1::regclass`, table) {
		t.Fatal("missing RLS")
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM pg_policies WHERE schemaname='nutrition' AND tablename='catalog_gaps'`); n != 0 {
		t.Errorf("%d policies: only the functions reach the rows", n)
	}
	roles := []string{"anon", "authenticated", "service_role", "ryft_api", "ryft_ingest", "ryft_scoring", "ryft_notify", "ryft_nutrition_etl"}
	for _, role := range roles {
		if scalar[bool](t, pool, `SELECT has_table_privilege($1, $2, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER')
			OR has_any_column_privilege($1, $2, 'SELECT, INSERT, UPDATE, REFERENCES')`, role, table) {
			t.Errorf("%s has a privilege on %s", role, table)
		}
	}
	for fn, allowed := range map[string]string{
		"nutrition.api_count_catalog_gap(uuid, text, bytea, integer, integer, text)": "ryft_api",
		"nutrition.api_purge_catalog_gaps()":                                         "ryft_api",
		"nutrition.etl_catalog_gaps(integer)":                                        "ryft_nutrition_etl",
	} {
		for _, role := range roles {
			if got := scalar[bool](t, pool, `SELECT has_function_privilege($1, $2, 'EXECUTE')`, role, fn); got != (role == allowed) {
				t.Errorf("%s EXECUTE %s = %v", role, fn, got)
			}
		}
		if !scalar[bool](t, pool, `SELECT prosecdef AND proconfig = ARRAY['search_path=pg_catalog, pg_temp'] FROM pg_proc WHERE oid = $1::regprocedure`, fn) {
			t.Errorf("%s: want SECURITY DEFINER with search_path = pg_catalog, pg_temp", fn)
		}
	}
}
