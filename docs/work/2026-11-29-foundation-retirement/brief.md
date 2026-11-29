# Brief: retiring superseded USDA Foundation foods (deferred from #272, D323)

Status: not started. Owner when picked up: platform-lead; platform-architect first (it adds a privileged database
operation and touches saved meals). Nothing here ships until both parts below are reviewed together.

## The problem
The ETL merges by `(provider, external_id)`. When USDA gives a Foundation food a new FDC ID in a later release, the
old food stays `active` and searchable beside its successor. #272 first carried a retirement mechanism (D318), and
Codex's second pass found two blocking problems, so D323 took it out before merge:
1. **The privilege was too broad.** Migration 0074 granted `ryft_nutrition_etl` `UPDATE (status)` on
   `nutrition.foods`. RLS `etl_foods` (0045) only checks `owner_user_id IS NULL`, so the ETL credential could
   deactivate or reactivate any catalog food (OFF, BLS, curated), and the Python checks put no limit on the database.
2. **Saved meals break.** An inactive food keeps its meal snapshots readable, but changing an item's quantity or
   re-logging it goes through `makeNutritionItems` (`backend/internal/store/nutrition_meals.go`, ~158–175), and
   `nutritionFood` (`nutrition_catalog.go`, ~155–161) rejects inactive IDs. Nothing resolves the old ID.

## Part 1: a restricted database operation (database-engineer)
- No table grant. A `SECURITY DEFINER` function (owned by the migration role, `search_path` pinned, `EXECUTE` granted
  to `ryft_nutrition_etl` only) that deactivates one food given `(predecessor_fdc_id, successor_fdc_id, release)` and
  refuses unless **all** hold, checked inside the function:
  - the predecessor's food has no owner, is `active`, and **every** attached source (all providers, including the
    `ryft`/`user` sources the ETL role cannot see) is a USDA Foundation source (`dataset_version LIKE '%:foundation:%'`)
    for a listed predecessor ID;
  - the successor's food exists, is unowned, active and a different food;
  - the pair is in a reviewed table (for example `nutrition.food_supersessions`, written by a migration, not by the
    ETL), so the list is reviewed in a PR and the function cannot be pointed at other IDs.
- No reactivation path for the ETL. Reactivation is a migration.
- Tests (Postgres): an OFF, BLS or curated food is refused; a food with a second source is refused; an SR Legacy ID is
  refused; an owned food is refused; an unlisted pair is refused; a rerun retires 0.

## Part 2: saved meal items (backend-engineer, api-contract-owner if the contract moves)
Pick one, with the architect:
- (a) Allow `makeNutritionItems` to resolve an **inactive** food that is already referenced by the item being edited
  (quantity edits keep working; new logs still need an active food), or
- (b) a successor mapping: an edit or re-log of an item whose food is superseded returns a typed error naming the
  successor, and the app asks the user to confirm the replacement portion (portions differ between releases).
Either way, tests for: quantity edit of an existing item, re-log by food ID, `item_id`-only edit, export.

## Part 3: the reviewed list
Compare `foundation_food.csv` of 2026-04-30 and 2026-10-29 by NDB number (needs network), one row per
`{fdc_id, successor_fdc_id, release, ndb_number}`. A reviewer checks each pair by name and nutrients, and confirms in
the Supabase SQL editor that the predecessor's food has no `ryft`/`user` source. The list lands in a migration that
fills the supersession table.

## Acceptance
- The ETL role has no `UPDATE` on `nutrition.foods`; `\dp nutrition.foods` shows none.
- Only listed pairs can be retired; every refusal case above has a test.
- A user with a meal holding a retired food can still edit its quantity (or is offered the successor), with a test.
- `docs/DECISIONS.md` entry, `docs/API.md` changelog if (b), PR body with the migration and the operator steps.

## History
- D318 (the withdrawn mechanism), D323 (why it was withdrawn).
- Codex round 2: `../docs/work/2026-11-29-codex-reviews/` at the RYFT root; local log
  `docs/work/2026-11-27-etl-followups/review.md`.
