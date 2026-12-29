# Account food lists for the food picker (2026-12-29, D476, migration 0133)

Brief: the owner's order of 2026-12-29, section 2. App request: "Food picker shortcuts" in ryft-app
`docs/API_REQUESTS.md` at `a61536b4` (copy: `.app-request.md` here). Branch `feat/food-lists` from `origin/main`
(87ce6569). The phase-2 catalog PRs (#505/#507/#509/#512/#513) are not needed: they keep the visibility rule
(`status='active'` and public or own) and make a delisted food `inactive` (0129), which this reads as is. Not merged in.

## Contract (final)

`GET /v1/nutrition/food-lists/{kind}` with `kind` = `recent` | `favorites` | `custom`
(names fit v1: `favorite` routes, `foods/custom`, food type `custom`). A path under `/foods/` was rejected: it would
collide with `GET /foods/{id}/portions` in the mux.

Query: `language` (optional, same validation as search/detail, 422), `market` (optional, two capitals, 422; validated
for parity with search, it neither filters nor reorders: list order is the account's own), `limit` 1–50 (default 20,
anything else 422), `cursor` (opaque, from `next_cursor`).

Answer `200` `model.FoodListPage` `{"kind": "...", "foods": [FoodSummary...], "next_cursor": "..."|null}`,
`Cache-Control: no-store`. `foods[]` are search hits with the same fields and calculator: localized `name`
(as detail: language, base language, canonical), `brand`, `type`, `quality`, `subtitle`, `default_portion`,
`last_used_portion`, `reference_portion`, `favorited` (always present). No meal ID, no eating time, no quantity
history: no diary or export through the lists.

- `recent`: foods of the caller's diary items saved in the last 90 days (item `created_at`, the same window as
  `last_used_portion`), one row per food ID, positioned by its latest entry's eating time (`meals.consumed_at`).
  Order `consumed_at DESC, food_id DESC`. Only saved meal items count (a search, a barcode lookup, a photo draft never
  create one). A deleted meal's or removed item's entry no longer exists, so the food falls back to its next entry or
  drops out. Items whose food is now invisible (inactive/delisted, another account's) drop out.
- `favorites`: every favourite whose food is still visible, with or without a meal. Order
  `food_favorites.created_at DESC, food_id DESC`.
- `custom`: the caller's own active `food_type='custom'` foods (recipes stay out), with or without use. Order
  `foods.created_at DESC, id DESC`.

Cursor: keyset on (timestamp µs, food ID) plus a tag binding it to the account and the kind. Malformed, another
kind's, another account's cursor → `422` (existing body, no `code`); the app drops the cursor and reloads page 1.
Pages read the current state: a food used again while paging moves to page 1 (may be missed by later pages), so the
app refreshes from page 1 after any change. Empty list → `{"foods": [], "next_cursor": null}`.

Gates: the read route uses `register` (diary gate: `nutrition.diary_enabled` or `nutrition.enabled`; flags off →
404, same as an older server). Reads stay owner access after a withdrawal, as `GET /meals` does. Writes stay where they
are (`PUT favorite`, `POST foods/custom`, `POST/PATCH meals`), each with the current-consent check in the transaction;
`DELETE favorite` and meal deletion keep working with flags off / without consent. No Plus, no AI consent.

## Tickets

| # | Owner | Files | Acceptance |
| --- | --- | --- | --- |
| T1 | lead | `model/nutrition.go`, `contract_types_test.go` | `FoodListQuery`, `FoodListPage`, kind constants (done) |
| T2 | backend-engineer | `store/nutrition_food_lists.go` (+tests), `cmd/api/nutrition.go` route + handler (+tests), migration `0133_food_list_recent_index.sql`, `docs/OBSERVABILITY.md` if a metric label is added | Rules above; store tests: two accounts, account switch (cursor of A refused for B, nothing of A in B), second device (another store/pool reads the same lists straight after the writes), empty, paging with equal timestamps (no dup, no gap), unfavourite, deleted meal, PATCH that removes the item, delisting (inactive), invisible foods, custom before use, recipes out, withdrawal during PUT favorite / custom create (refused, list unchanged, regrant replays nothing); handler tests: 404 flags off, 422 cases, no-store, no private values in logs; measurement test with realistic personal data (p50/p95, EXPLAIN shows index use) |
| T3 | api-contract-owner | `docs/API.md` (section + changelog + examples), Swift mirror, `docs/work/2026-12-29-food-lists/handover.md` | `make check-api-doc`/contract tests pass; examples: success, empty, paginated, 422 |
| T4 | lead | `docs/decisions/D476-*.md`, status fragment, review.md | |
| T5 | code-reviewer, security-privacy-reviewer | read-only | findings in review.md, blockers fixed and re-verified |

## Risks, rollback
- Additive route; rollback = revert the PR. 0133 is a plain index (reversible by `DROP INDEX`), no data change.
- The migration builds an index on `meal_items` under a SHARE lock (blocks diary writes for the build, small table).
- Measurement runs in CI only: Docker and Postgres were not reachable from this session.

## Needs the user
Nothing to apply. Merge ships 0133 through `deploy.yml`'s migrate job and rolls `api`.
