# Food catalog DE, phase 2: ready for production (2026-12-28)

Brief from the head architect (inline; the root plan is outside this repo's allowed paths). Numbers from the brief
only: migrations **0129–0131**, decision **D474**. 0122 stays reserved, 0128/D473 are #507's.

Base: `feat/food-catalog-de-prod` = `origin/main` + merge of #505 (`feat/food-catalog-de-search`) + merge of #507
(`feat/food-search-ranking`; the API.md changelog conflict kept both rows). No rebase, no force push. Stack:
PR A (`feat/food-catalog-de-prod`, base main) ← PR B (`feat/food-catalog-de-ops`, base A) ← PR C
(`feat/food-catalog-de-api`, base B). Each green on its own.

Draft #243 (ci/production-readiness): its nutrition part (ETL tests against Postgres in the CI test job, path filter
`scripts/etl/**`) is already on main (ci.yml:86, :311-318). **Replaced by main**; this work extends that step. Its
Garmin scripts and web dependency bumps are out of scope here.

## Environment
- Compose ports held by another session's `garmin-decoder` stack; `/tmp/ryft-compose.lock`, `docker run` and
  `pip install` need approval. **CI is the Postgres, smoke and ETL test bed.** Locally: `go vet`, `go test` (Postgres
  tests skip), `make lint`, `make cloudrun-check`, stdlib-only Python tests.

## Tickets
| # | Ticket | Owner | Files (one writer each) |
|---|---|---|---|
| A1 | Data and identity: BLS pre-check verified (7,140/7,104/20/16), OFF DE by `en:germany` at a pinned revision with column projection, quality rules and review queue with reasons, market-scoped retirement (a DE run never touches other markets; a partial run retires nothing), GTIN 8/12/13/14 shared Python/Go test table, deterministic IDs, same-GTIN different products flagged not merged, provenance (revision, licence, attribution, our modifications), export path doc. Migration **0129**. | backend-engineer (A) | `scripts/etl/{transform,extract,download,run_etl,import_pg}.py`, `merge_catalog.sql`, `scripts/etl/tests/*` except sample, `scripts/etl/README.md`, `backend/internal/db/migrations/0129_*`, `backend/internal/nutrition/catalog*.go` (+test), `scripts/etl/tests/gtin_cases.json` |
| A2 | Sample tool to the order: 6 chains × (25 private labels + 25 brands), label fields, duplicate GTINs separate, targets apart from measurements. | backend-engineer (S) | `scripts/etl/sample_check.py`, `SAMPLE_CHECK.md`, `sample_check.template.csv`, `tests/test_sample_check.py` |
| B1 | Operations: catalog releases (staged → validated → active, atomic swap, previous kept, rollback command), run lock, resume, broken file / abort / replay simulations, optional storage path (Supabase Storage, private bucket, versioned objects, manifest SHA-256 + counts, filesystem backend for local), runbook in OPERATIONS. Migration **0130**. | backend-engineer (B), after A1 | `scripts/etl/*` (release/storage modules), `backend/internal/db/migrations/0130_*`, `docs/OPERATIONS.md` (one section), `infra/gcp/nutrition.tf` (secret only, prepared) |
| C1 | API: search terms DE/EN, barcode cases, end-to-end synthetic (250 ml × 60 kcal/100 ml = 150 kcal), correction never changes earlier entries, gating matrix (no Plus / Plus / no age / withdrawal; `nutrition.photo` = Plus only), RLS with two accounts incl. same GTIN private/public, API.md additive + note for Codex. | backend-engineer (C) | `backend/cmd/api/*nutrition*_test.go`, `backend/internal/store/nutrition*_test.go`, handlers only if a test finds a gap, `docs/API.md` |
| C2 | Measurement at ~54k (BLS + OFF DE): p50/p95 cold/warm search+barcode, D473 point 3 decided, cache only if justified; storage: tables, indexes, import peak, growth. Migration **0131** only if the seqscan setting changes. | lead + backend-engineer (C) | `.github/workflows/nutrition-de-report.yml`, `backend/internal/db/migrations/0131_*` |
| R | code-reviewer each PR; security-privacy-reviewer (RLS, export path, storage secret, logs); sre (import runbook, rollouts). | reviewers | read-only; findings → `review-phase2.md` |

## Risks / rollback
- 0129/0130 are additive (columns, tables, functions); rollback = new migration, never edit. The catalog swap's own
  rollback is the tested `--rollback` to the kept previous release.
- Nothing runs in production on merge except the migrate job; no ETL execution, no bucket, no flag change.

## Needs the owner (not done here)
Production migration on merge, the first OFF DE write, bucket creation, the storage secret's value, licence
questions (report.md), ranking/variant decisions D473, D474 approval.
