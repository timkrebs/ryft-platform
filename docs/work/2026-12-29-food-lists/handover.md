# Handover to the app: account food lists (D476, 2026-12-29)

Answers the app request "Food picker shortcuts" (2026-12-28). Contract: `docs/API.md` → Nutrition food selection →
**Food lists (Recent, Favourites, Own)** (anchor `#food-lists`); changelog row 2026-12-29.

## Route and kinds
- `GET /v1/nutrition/food-lists/{kind}`, `kind` closed: `recent`, `favorites`, `custom`.
- Query (all optional): `language` (as on search), `market` (two capitals; validated, no effect on order),
  `limit` 1–50 (default 20), `cursor` (the previous `next_cursor`, unchanged).
- The picker's first page of 12: `GET /v1/nutrition/food-lists/recent?language=<tag>&limit=12`.
- `200` `FoodListPage {kind, foods: [FoodSummary], next_cursor: String?}`, `Cache-Control: no-store`.

## Swift
- Entries are search hits: decode `foods[]` with the existing `NutritionFoodMatch` (same shape as the mirror's
  `FoodSummary`). `favorited` is always present on the lists; every other optional stays optional. An absent macro is
  unknown, never 0.
- Add `struct NutritionFoodListPage: Decodable { let kind: String; let foods: [NutritionFoodMatch]; let nextCursor: String? }`
  (the mirror types it `FoodListKind`, closed). Never parse or build the cursor.
- Fixtures: the three `<!-- type: model.FoodListPage -->` blocks in that section (a first `recent` page with
  `next_cursor`, one entry with full selection fields and one with `favorited: true` and a gram fallback; the last
  `favorites` page with `next_cursor: null` and a custom food without `fat_g`; an empty `custom` list), and the `422`
  `model.APIError` block right after them (no `code`).

## Older servers and flags off
- `404` without a `code` = older server, unknown kind, or both diary flags off. Treat all three alike: no account
  lists; fall back to the foods already loaded in the open diary. Don't retry in a loop.

## Refresh rules
- After a confirmed meal save, edit or delete, a favourite `PUT`/`DELETE`, or a custom food create: drop the cursors
  and reload page 1 of the affected lists (meals → `recent`; favourite → `favorites` and the `favorited` flags in the
  others; custom create → `custom`). Pages read the current state, so a food used again while paging moves to page 1.
- `422` on a request with a `cursor`: drop it and reload page 1. Match on the status; there is no `code`.
- Sign-out or account switch: drop every cached list and cursor. A cursor from another account answers `422`.
- After a consent withdrawal the lists stay readable. Writes (`PUT favorite`, `POST /foods/custom`, meals) answer
  `403 consent_required`. Do not queue favourite writes for replay after a later grant; the user repeats the action.
  `DELETE favorite` and meal deletion keep working without consent.
- Never use `GET /v1/me/nutrition-export` as a picker source. The lists carry no meal IDs, times or quantities.
