package db

import "testing"

// 0131 (D474): the gap table has RLS and no grant to any role; the api may count and purge, the ETL role may read
// the report, and nothing else; the three functions are SECURITY DEFINER with a fixed search_path. Needs
// RYFT_TEST_POSTGRES_URL.
func TestCatalogGapsClosed(t *testing.T) {
	pool := freshDB(t, true)
	if err := Migrate(t.Context(), pool, quiet); err != nil {
		t.Fatal(err)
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
