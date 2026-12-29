# Handover for Codex (app): private barcodes (D477)

Contract: `docs/API.md` → Nutrition → **Private barcodes (D477)**; Swift mirror next to `NutritionMealExportPage`
(search `Private barcodes (D477)`); changelog row 2026-12-29. Platform branch `feat/private-barcodes` (stacked on
#509). Not served anywhere until merged and deployed.

## Routes
| Route | Body → answer | Gate |
| --- | --- | --- |
| `POST /v1/nutrition/foods/barcode` | `{barcode, market, include_own: true}` → `200 {gtin, matches, conflicted, truncated, own_matches}` | diary gate (read) |
| `POST /v1/nutrition/foods/custom` | unchanged; create the own food first | diary gate + consent |
| `POST /v1/nutrition/foods/barcode/links` | `{barcode, market, food_id}` → `201 FoodBarcodeLink`, repeat `200` + `X-RYFT-Already-Stored: true` | diary gate + consent |
| `DELETE /v1/nutrition/foods/barcode/links/{link_id}` | → `204` always (valid UUID) | none (erasure) |

- Barcode only in bodies. Never put it in a URL, a log, a breadcrumb or analytics.
- `matches`/`conflicted`/`truncated` are public only. `own_matches` is the account's, max 20 per code, never truncated.
- Show one result directly only when `matches` + `own_matches` together hold exactly one food ID; otherwise a
  chooser with own foods marked. Never auto-pick, never merge, also when a public product appears later.
- Errors: `403 consent_required` (nothing stored), `404` = not the caller's own active food (or flags off / older
  server), `409` = a limit (20 per code, 1000 per account), `422` = invalid code, market or food ID.

## Outbox: new food + link
1. `POST /foods/custom` with a `client_request_id` stored in the outbox item.
2. `POST /foods/barcode/links` with the returned `food_id`.
- Any lost answer: replay step 1 with the **same** `client_request_id` (same food back, no second one), then step 2.
- `200` and `201` are both "done". `403 consent_required`: stop, drop both pending steps of the refused grant, do not
  replay after a later grant. `404` on step 2: keep the food, drop the link step. `409`: show the limit, drop the step.
- Undo = `DELETE …/links/{link_id}`; a `204` is final, also on repeat. A `404` for a valid UUID means an older server.

## Older servers
- `include_own` (even `false`) → `400` (strict body). Send it only as `true`; after a `400`, repeat without it and
  hide linking until the next launch.
- Link routes → `404`. Offer linking only after a lookup returned `own_matches`.

## Swift fixtures
Decode the JSON examples under **Private barcodes (D477)** in `docs/API.md` (each has `<!-- type: … -->` and is
decoded by the platform's contract tests): one public + one own (`Milch 1,5 %`, `Haferdrink ungesüßt`), own only,
conflicted + own, truncated + own, unknown with `own_matches: []`, link 201 and repeat, 404/409/422 bodies, the
export entry. Every new field is optional in Swift (`ownMatches`, `barcodeLinks`, `includeOwn`).

## Refreshing local state
- **After a link, unlink or a new own food:** drop the cached lookup for that code and the Own list; the next scan
  re-asks the server. Don't keep a local code → food map as truth.
- **Account switch / sign-out:** clear every cached lookup, `own_matches`, pending link and unlink items of the old
  account. Nothing of account A is shown, sent or retried as account B. The server answers B as for an unknown code.
- **Withdrawal of the health consent:** stop queued and in-flight link writes (the server refuses with `403`
  anyway); keep pending unlinks (DELETE needs no consent) and send them. Do not replay refused links after a new grant.
- **Export / account deletion:** links appear as `barcode_links` on the export's first page; `DELETE /v1/me` removes them.

## Numbers that matter
250 ml of a food at 60 kcal per 100 ml (`reference_unit: "ml"`) saves exactly 150 kcal; the day's `energy_kcal`
rises by 150 (tested end to end on the platform).
