# Codex task: one catalog-wide migration test (RYFT platform)

Work ONLY in `/Users/tim.krebs/Development/Projects/ryft/plattform/.claude/worktrees/sec-account-scope` (a git
worktree on `main` c7d795fd). Touch exactly one new file: `backend/internal/db/migrate_catalog_test.go`. No other
file, no migration, no commit.

## Traps (read first)
1. `make smoke` before the push finds 500s; this Mac has no container runtime, so neither smoke nor a Postgres runs
   here. Your sandbox has no network and no loopback either: the test SKIPS locally without `RYFT_TEST_POSTGRES_URL`.
   CI's `test` job is the proof, so desk-check every SQL statement against the Postgres 17 catalog by hand.
2. A migration number, a decision number and a model version come from the head architect, never the next free one.
   You add no migration and no decision.

## What the test proves
After `Migrate` on `freshDB(t, true)` (see `migrate_test.go`: the fake Supabase roles `anon`, `authenticated`,
`service_role`, the `auth` schema with `auth.uid()`, and Supabase's default grants on `public`), over the whole
catalog (not a list of tables):

1. Every ordinary or partitioned table (`relkind IN ('r','p')`) in every schema except `pg_catalog`,
   `information_schema`, `pg_toast*` and `auth` (the fake's own; on Supabase it is Supabase's) has
   `relrowsecurity = true`.
2. `anon`, `authenticated` and `PUBLIC` hold no privilege on any table, view, materialized view, foreign table or
   partitioned table (`relkind IN ('r','p','v','m','f')`), no column privilege on any of them, no privilege on any
   sequence (`relkind='S'`) and no EXECUTE on any function or procedure (`pg_proc`), in those schemas.
   - Check the effective privilege of `anon` and `authenticated` with `has_table_privilege(role, oid, 'SELECT,
     INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER')` (comma list = any), `has_any_column_privilege(role,
     oid, 'SELECT, INSERT, UPDATE, REFERENCES')`, `has_sequence_privilege(role, oid, 'USAGE, SELECT, UPDATE')` and
     `has_function_privilege(role, oid, 'EXECUTE')`. They include what PUBLIC grants.
   - Check PUBLIC directly from the ACLs: `aclexplode(COALESCE(relacl, acldefault('r' or 's', relowner)))` and
     `aclexplode(COALESCE(proacl, acldefault('f', proowner)))` with `grantee = 0`. The COALESCE matters: a NULL
     proacl means the default, and the default for functions is EXECUTE to PUBLIC. Use `acldefault('s', …)` for
     sequences and `'r'` for the other relkinds. Column ACLs: `pg_attribute.attacl` (attnum > 0, NOT attisdropped),
     no default.
3. No `USAGE` (or `CREATE`) on any schema in `pg_namespace` (same exclusions) for `anon`, `authenticated` or PUBLIC,
   except what the test lists by name with a reason. Use `has_schema_privilege(role, oid, 'USAGE, CREATE')` for the
   two roles and `aclexplode(COALESCE(nspacl, acldefault('n', nspowner)))` with `grantee = 0` for PUBLIC. The list
   (a Go map from schema to reason, asserted exact for the grantee set):
   - `public`: `USAGE` for `anon`, `authenticated` and PUBLIC. Reason: Postgres 15+ gives PUBLIC USAGE on `public`
     and Supabase grants it to the API roles (PostgREST needs it); every object inside is closed, which points 1 and
     2 check. `CREATE` on `public` must NOT be held by any of the three.
   - nothing else. (`nutrition` and `ryft_waitlist` revoke PUBLIC in their migrations, 0043 and the waitlist one.)
4. Extension members: objects that belong to an extension (`pg_depend` with `deptype='e'` on `pg_extension`) are
   excluded from points 1–2, and the test asserts the set of installed extensions (other than `plpgsql`) equals a
   named list with a reason: `pg_trgm` (0043, trigram search on the food catalog; its functions are pure and read no
   table). A new extension then turns the test red until someone names it.

A failure lists every offender in one run (`t.Errorf` per row, schema-qualified name and the privilege), so one CI
round shows them all. Name the test `TestCatalogClosedToAPIRoles`. Add a short doc comment that says what it guards
(the API connects as `ryft_api` with `USING (true)` policies; Supabase's Data API as `anon`/`authenticated` must see
nothing) and that a new table without RLS, a grant to the API roles or a function without `REVOKE … FROM PUBLIC`
turns it red.

Also add a self-check in the same test, after the main assertions, that the test can see a gap: in the migrated
database run `CREATE TABLE public.catalog_probe (id int)` and `CREATE FUNCTION public.catalog_probe_fn() RETURNS int
LANGUAGE sql AS 'SELECT 1'`, rerun the same collector functions, and assert that the probe table is reported for
missing RLS and the function for PUBLIC EXECUTE (so the queries are not vacuous). Structure the code so the
collectors are functions returning `[]string` offenders, called twice.

## Style
Package `db`, reuse `freshDB`, `scalar`, `quiet` from `migrate_test.go`; `pgx` rows via `pool.Query` +
`pgx.CollectRows(rows, pgx.RowTo[string])`. gofmt clean, `go vet` clean. No new dependency.

## Before you finish
`cd backend && go vet ./internal/db/ && go test ./internal/db/ -run TestCatalogClosedToAPIRoles` (it will skip; it
must compile). Then read your own diff against these review classes and say for each whether it applies:
7 (flags/config: an absent value is closed), 8 (no secret or DSN in the repo), 9 (no number invented). Report the
file, the SQL of each collector, and what you could not verify.
