## Food catalog DE, phase 1: search quality and measuring (2026-12-28)

- **PR.** Branch `feat/food-catalog-de-search`.
- **Done.** Spelling variants and the ae/oe/ue fold in the search alias (Brokkoli, Jogurt, Moehre, Muesli, …), per
  request, no migration and no reimport. CI imports the BLS 4.0 extract into a fresh database and measures the
  variants through the search API (before/after, top 5, plain food against prepared dish). The OFF Germany report and
  size/latency measurement (`scripts/etl/off_de_report.py`, workflow `nutrition-de-report.yml`, full scan only on
  dispatch). The 300-pack sample check (`scripts/etl/sample_check.py`, `SAMPLE_CHECK.md`, CSV template).
- **Open.**
  - Plain foods before composite dishes: if the CI log shows dishes ahead, the fix is a body change of
    `nutrition.search_foods_v2` and needs a migration number from the head architect.
  - No decision number came with the brief; the judgement calls (one-way variant table, fold after the DE↔EN pair,
    query-side instead of curation aliases) need one.
  - The full OFF DE dry run runs only after merge: `gh workflow run nutrition-de-report.yml --ref main -f limit=20000`.
  - There is no hosted staging environment (only the synthetic local/CI staging, `docs/LOCAL_STAGING.md`).
  - Licence items for public use: see `docs/work/2026-12-28-food-catalog-de/report.md`.
- **Deploy.** The merge rolls `api` through `deploy.yml` (no migration). No ETL run, no database or infrastructure
  action. Production catalog size (read-only, owner):
  `psql "$DATABASE_URL" -c "SELECT pg_size_pretty(pg_database_size(current_database())), (SELECT pg_size_pretty(sum(pg_total_relation_size(c.oid))) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='nutrition' AND c.relkind IN ('r','m'))"`
