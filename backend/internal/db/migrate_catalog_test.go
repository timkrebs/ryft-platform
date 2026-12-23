package db

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestCatalogClosedToAPIRoles guards the service boundary. The API connects as
// ryft_api with USING (true) policies. Supabase's Data API (anon, authenticated)
// must see nothing. A table without RLS, a grant to either role or a function
// without REVOKE ... FROM PUBLIC must fail this test.
func TestCatalogClosedToAPIRoles(t *testing.T) {
	pool := freshDB(t, true)
	if err := Migrate(t.Context(), pool, quiet); err != nil {
		t.Fatal(err)
	}
	for _, offender := range catalogOffenders(t, pool) {
		t.Errorf("%s", offender)
	}

	// Prove the same checks catch both a new table and a NULL function ACL.
	for _, probe := range []string{
		`CREATE TABLE public.catalog_probe (id int)`,
		`CREATE FUNCTION public.catalog_probe_fn() RETURNS int LANGUAGE sql AS 'SELECT 1'`,
	} {
		if _, err := pool.Exec(t.Context(), probe); err != nil {
			t.Fatal(err)
		}
	}
	got := catalogOffenders(t, pool)
	for _, want := range []string{"public.catalog_probe: missing RLS", "public.catalog_probe_fn(): PUBLIC EXECUTE"} {
		if !slices.Contains(got, want) {
			t.Errorf("catalog check missed %q, got %v", want, got)
		}
	}
}

func catalogOffenders(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	collect := func(query string) []string {
		t.Helper()
		rows, err := pool.Query(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return lines
	}

	offenders := collect(catalogObjectsSQL)
	schemaUsage := map[string]string{
		"public": "Postgres 15+ gives PUBLIC USAGE and Supabase grants it to the API roles for PostgREST. The objects inside are closed.",
	}
	wantGrants := make(map[string]string)
	for schema, reason := range schemaUsage {
		for _, role := range []string{"anon", "authenticated", "PUBLIC"} {
			wantGrants[schema+": "+role+" USAGE"] = reason
		}
	}
	offenders = append(offenders, catalogDifferences("schema grant", collect(catalogSchemasSQL), wantGrants)...)

	extensions := scalar[[]string](t, pool, `
		SELECT ARRAY(SELECT extname::text FROM pg_extension WHERE extname <> 'plpgsql' ORDER BY extname)`)
	return append(offenders, catalogDifferences("extension", extensions, map[string]string{
		"pg_trgm": "0043 uses trigram search on the food catalog. Its functions are pure and read no table.",
	})...)
}

func catalogDifferences(kind string, got []string, want map[string]string) []string {
	var offenders []string
	for _, name := range got {
		if _, ok := want[name]; !ok {
			offenders = append(offenders, fmt.Sprintf("unexpected %s %s", kind, name))
		}
	}
	for name, reason := range want {
		if !slices.Contains(got, name) {
			offenders = append(offenders, fmt.Sprintf("missing %s %s (%s)", kind, name, reason))
		}
	}
	return offenders
}

const catalogScopeSQL = `
	WITH api(rolname) AS (VALUES ('anon'::name), ('authenticated'::name)),
	schemas AS (
		SELECT oid, nspname, nspacl, nspowner FROM pg_namespace
		WHERE nspname NOT IN ('pg_catalog', 'information_schema', 'auth')
		  AND NOT starts_with(nspname, 'pg_toast')
	)`

const catalogSchemasSQL = catalogScopeSQL + `
	SELECT format('%I: %s %s', nspname, rolname, priv)
	FROM schemas CROSS JOIN api CROSS JOIN (VALUES ('USAGE'), ('CREATE')) AS rights(priv)
	WHERE has_schema_privilege(rolname, oid, 'USAGE, CREATE')
	  AND has_schema_privilege(rolname, oid, priv)
	UNION
	SELECT format('%I: PUBLIC %s', nspname, privilege_type)
	FROM schemas CROSS JOIN LATERAL aclexplode(COALESCE(nspacl, acldefault('n', nspowner)))
	WHERE grantee = 0
	ORDER BY 1`

// Match extension membership by catalog as well as OID. Keep sequences separate
// because has_sequence_privilege rejects other relation kinds.
const catalogObjectsSQL = catalogScopeSQL + `,
	members AS (
		SELECT classid, objid FROM pg_depend
		WHERE refclassid = 'pg_extension'::regclass AND deptype = 'e' AND objsubid = 0
	),
	relations AS (
		SELECT c.oid, format('%I.%I', nspname, relname) AS obj, relkind, relrowsecurity, relacl, relowner
		FROM pg_class c JOIN schemas s ON s.oid = c.relnamespace
		WHERE relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
		  AND NOT EXISTS (SELECT FROM members WHERE classid = 'pg_class'::regclass AND objid = c.oid)
	),
	tables AS (
		SELECT * FROM relations WHERE relkind <> 'S'
	),
	sequences AS MATERIALIZED (
		SELECT * FROM relations WHERE relkind = 'S'
	),
	cols AS (
		SELECT t.oid, format('%s.%I', obj, attname) AS obj, attnum, attacl
		FROM tables t JOIN pg_attribute a ON a.attrelid = t.oid
		WHERE attnum > 0 AND NOT attisdropped AND attacl IS NOT NULL
	),
	routines AS (
		SELECT p.oid, format('%I.%I(%s)', nspname, proname, pg_get_function_identity_arguments(p.oid)) AS obj,
		       proacl, proowner
		FROM pg_proc p JOIN schemas s ON s.oid = p.pronamespace
		WHERE NOT EXISTS (SELECT FROM members WHERE classid = 'pg_proc'::regclass AND objid = p.oid)
	)
	SELECT obj || ': missing RLS' FROM tables WHERE relkind IN ('r', 'p') AND NOT relrowsecurity
	UNION ALL
	SELECT format('%s: %s %s', obj, rolname, priv)
	FROM tables CROSS JOIN api CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('DELETE'),
		('TRUNCATE'), ('REFERENCES'), ('TRIGGER'), ('MAINTAIN')) AS rights(priv)
	WHERE has_table_privilege(rolname, oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN')
	  AND has_table_privilege(rolname, oid, priv)
	UNION ALL
	SELECT format('%s: %s %s', obj, rolname, priv)
	FROM cols CROSS JOIN api CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS rights(priv)
	WHERE has_any_column_privilege(rolname, oid, 'SELECT, INSERT, UPDATE, REFERENCES')
	  AND has_column_privilege(rolname, oid, attnum, priv)
	  AND NOT has_table_privilege(rolname, oid, priv)
	UNION ALL
	SELECT format('%s: %s %s', obj, rolname, priv)
	FROM sequences CROSS JOIN api CROSS JOIN (VALUES ('USAGE'), ('SELECT'), ('UPDATE')) AS rights(priv)
	WHERE has_sequence_privilege(rolname, oid, 'USAGE, SELECT, UPDATE')
	  AND has_sequence_privilege(rolname, oid, priv)
	UNION ALL
	SELECT format('%s: %s EXECUTE', obj, rolname)
	FROM routines CROSS JOIN api WHERE has_function_privilege(rolname, oid, 'EXECUTE')
	UNION ALL
	SELECT format('%s: PUBLIC %s', obj, privilege_type)
	FROM tables CROSS JOIN LATERAL aclexplode(COALESCE(relacl, acldefault('r', relowner)))
	WHERE grantee = 0
	UNION ALL
	SELECT format('%s: PUBLIC %s', obj, privilege_type)
	FROM cols CROSS JOIN LATERAL aclexplode(attacl)
	WHERE grantee = 0
	UNION ALL
	SELECT format('%s: PUBLIC %s', obj, privilege_type)
	FROM sequences CROSS JOIN LATERAL aclexplode(COALESCE(relacl, acldefault('s', relowner)))
	WHERE grantee = 0
	UNION ALL
	SELECT format('%s: PUBLIC %s', obj, privilege_type)
	FROM routines CROSS JOIN LATERAL aclexplode(COALESCE(proacl, acldefault('f', proowner)))
	WHERE grantee = 0
	ORDER BY 1`
