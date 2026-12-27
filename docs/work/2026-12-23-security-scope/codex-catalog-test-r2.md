# Codex task, round 2: review fixes for the catalog test

Same worktree, same file as round 1 (`docs/work/2026-12-23-security-scope/codex-catalog-test.md`, read its traps
again: no Postgres and no network here, the test skips; CI is the proof; no migration and no number). Touch only
`backend/internal/db/migrate_catalog_test.go`. No commit. The lead already split the probe into one `Exec` per
statement: keep that.

Fix these three review findings:

1. **The probe proves only 2 of the 9 branches.** After the existing probe table and function, also run (each its
   own `Exec`):
   - `GRANT SELECT (id) ON public.catalog_probe TO anon`
   - `GRANT SELECT ON public.catalog_probe TO PUBLIC`
   - `CREATE SEQUENCE public.catalog_probe_seq`
   - `GRANT USAGE ON SEQUENCE public.catalog_probe_seq TO PUBLIC`
   - `GRANT CREATE ON SCHEMA public TO authenticated`
   and assert, with the existing `slices.Contains` loop, every line the collectors must then print, at least:
   `public.catalog_probe: missing RLS`, `public.catalog_probe_fn(): PUBLIC EXECUTE`,
   `public.catalog_probe_fn(): anon EXECUTE`, `public.catalog_probe: PUBLIC SELECT`, `public.catalog_probe: anon
   SELECT` (anon gets it through PUBLIC), `public.catalog_probe_seq: PUBLIC USAGE`, `public.catalog_probe_seq: anon
   USAGE`, and for the schema the line `catalogDifferences` prints for an unexpected grant
   (`unexpected schema grant public: authenticated CREATE`). Derive each expected string from the code's own
   `format` calls; the column branch skips a column whose privilege the role also holds on the whole table
   (`AND NOT has_table_privilege`), so the column grant to anon is hidden by the PUBLIC table grant: either drop
   the PUBLIC table grant into a second probe table `public.catalog_probe_cols (id int)` (RLS on: `ALTER TABLE …
   ENABLE ROW LEVEL SECURITY`) that only gets the column grant, and assert `public.catalog_probe_cols.id: anon
   SELECT`, or explain why not. Prefer the second table.
2. **Temp schemas.** Replace `AND NOT starts_with(nspname, 'pg_toast')` with `AND NOT starts_with(nspname, 'pg_')`
   (users cannot create `pg_` schemas; this drops `pg_temp_N`/`pg_toast_temp_N`, which would make the test flaky),
   and say so in a one-line comment. Keep `auth` excluded, with a comment that it is Supabase's schema (the fake
   creates only `auth.uid()` there).
3. **Doc comment:** say the test needs Postgres 17+ (the `MAINTAIN` privilege).

Then `cd backend && go vet ./internal/db/ && go test ./internal/db/ -run TestCatalogClosedToAPIRoles` (skips,
must compile), gofmt clean. Read your diff against review classes 7, 8, 9 and report the final list of expected
probe strings and how each maps to a `format` call.
