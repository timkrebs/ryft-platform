# 2026-12-28 — Food catalog DE, phase 2: ready for production (D474 proposed)

Plan: `docs/work/2026-12-28-food-catalog-de/plan-phase2.md`; report `report-phase2.md`; reviews `review-phase2.md`.
Stack: PR A (data and identity, migration 0129) ← PR B (operations and storage, 0130) ← PR C (API, cache,
contract). #505 and #507 are merged in (not rebased). Draft #243's nutrition CI step is already on main (replaced).

**Done (PR A):** OFF DE by country of sale at a pinned revision; market-scoped retirement (a DE run never touches
other markets, a partial run retires nothing); review queue with reasons; GTIN table shared by Python and Go;
conflicts flagged, never merged; provenance (revision, modifications); export view `nutrition.public_catalog_export`;
BLS pre-check 7,140 / 7,104 / 20 / 16 confirmed; sample tool to the order (6 chains × 25 + 25).

**Open:** owner decisions in D474/D473; licence questions (report.md); diary age rule; invalid barcode is 422.

**On merge:** `deploy.yml`'s migrate job applies 0129 (additive, metadata-only ALTERs, NOT VALID checks, new
empty tables). No ETL run, no import, no Terraform, no bucket. Read-only check afterwards:
`psql "$DATABASE_URL" -c "SELECT to_regclass('nutrition.import_review'), to_regclass('nutrition.public_catalog_export')"`
