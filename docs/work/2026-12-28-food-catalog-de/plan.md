# Food catalog DE, phase 1: search quality and measuring (2026-12-28)

Brief from the head architect (inline; the root plan is outside this repo's allowed paths). Lean: no Garmin,
scoring, #497/#500/#501. No production write, no import into production. No migration and no decision number came
with the brief, so this PR adds neither.

## Environment found
- No local Postgres for this session: `docker run` needs approval, the compose ports are held by the
  `garmin-decoder` stack (another session), Homebrew Postgres is outside the allowed paths. Python scripts need
  approval too. **CI is the test bed**: the `test` job's Postgres service and its ETL step.
- BLS CSV at `scripts/etl/data/bls_4_0.csv`: 7,140 rows; groups X (1,165) and Y (885) are prepared dishes.
- `Brokkoli` 0 substring hits; BLS writes `Broccoli` (G312…: roh, gekocht, gedünstet, … are separate rows).

## Tickets
| # | Ticket | Owner | Files |
|---|---|---|---|
| T1 | Spelling variants in the query alias (`nutrition.CatalogSearchAlias`): a one-way variant table (brokkoli→broccoli, …) and the ae/oe/ue fold, before the DE↔EN translation pair. No data change, no reimport, no migration. Unit tests. | backend-engineer A | `backend/internal/nutrition/search*.go` |
| T2 | API test on the real BLS import: CI imports `--source bls --write` into a fresh database, then `TestNutritionSearchBLSVariants` (cmd/api, opt-in env) posts `/v1/nutrition/foods/search` for each variant, logs before (translation alias only = main) and after, top 5, and plain-vs-dish order; a skip fails the step. | backend-engineer A | `backend/cmd/api/nutrition_bls_search_test.go`, `.github/workflows/ci.yml` (test job, one step) |
| T3 | OFF DE dry run report + size/latency measurement: `off_de_report.py` (country of sale `en:germany`, pinned immutable revision), workflow `nutrition-de-report.yml` (runs on change of its own files and on dispatch; Postgres service; representative batch write into a throwaway DB; sizes, WAL, temp; EXPLAIN latencies). | backend-engineer B | `scripts/etl/off_de_report.py`, `scripts/etl/tests/test_off_de_report.py`, `.github/workflows/nutrition-de-report.yml`, `scripts/etl/README.md` (one section) |
| T4 | Offline sample tool for 300 packs: `sample_check.py`, CSV template, README; stdlib only; API over HTTPS with a token from env; no account IDs, no raw queries logged. | backend-engineer C | `scripts/etl/sample_check.py`, `scripts/etl/sample_check.template.csv`, `scripts/etl/SAMPLE_CHECK.md`, `scripts/etl/tests/test_sample_check.py` |
| T5 | Read-only: photo flag value, licences open items, status fragment, report. | lead | `docs/status/…`, this folder |

Plain foods before composite dishes: T2 measures the order on the real import. If dishes outrank plain foods, the
fix is a body change of `nutrition.search_foods_v2` (a migration) and needs a migration number from the head
architect: prepared as SQL in this folder, not shipped.

## Acceptance
- `brokkoli`, `moehre`, `muesli`, … find the same plain foods as their BLS spelling; counts before/after in the CI log.
- Raw, cooked, dried and prepared remain separate foods in the results.
- Gate: `make lint`, `go vet`, `go test` (CI Postgres), `make cloudrun-check`, `make smoke` (CI; local stack busy), ETL tests (CI).

## Rollback
Revert the PR: the alias is computed per request; nothing stored changes.
