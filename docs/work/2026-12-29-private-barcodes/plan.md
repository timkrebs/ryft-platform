# Private barcodes after an unsuccessful scan — plan (2026-12-29)

Brief: owner's order 2026-12-29 §3; app request "Personal barcode lookup" (ryft-app `a61536b4`, `docs/API_REQUESTS.md`).
Branch `feat/private-barcodes` from `feat/food-catalog-de-prod` (#509, head `52837e58`, has `nutrition.CheckGTIN`).
Numbers from the brief: **migration 0134**, **decision D477**. Nothing else.

## Choice: a separate, idempotent link (not a field on `POST /foods/custom`)

- The app needs the link for an **existing** own food too, and needs **undo**. Both need a link resource anyway;
  a `barcode` on `/foods/custom` would be a second way to write the same thing.
- `/foods/custom` replays by `client_request_id` + request hash. Leaving it untouched keeps every stored hash and
  every old build's replay exactly as it is.
- The food and the code have separate lives: unlinking keeps the food (it stays in Own and in old diary items);
  deleting the food removes its links (FK cascade).
- Exactly one product: the food is created once by `client_request_id` (unchanged), the link once by its natural
  key `(account, gtin, market, food)`. A partial success (food stored, link answer lost or refused) resumes by
  replaying `/foods/custom` with the same `client_request_id` (same food ID back) and then the link POST again.

## Shape (contract owner writes it into `docs/API.md`, new subsection after "Nutrition food selection")

1. `POST /v1/nutrition/foods/barcode` gains optional `include_own: true` in `FoodBarcodeQuery`.
   - Absent/false: the answer is byte-for-byte today's (public matches only; `own_matches` absent).
   - True: adds `own_matches` (array, always present then, possibly `[]`): the caller's own links of that GTIN,
     each a `FoodSummary` plus `link_id`, `market`, `linked_at`. Order: the query's `market` first, then newest
     link first, then food ID. At most 20 links per account and GTIN (enforced on write), so `own_matches` is never
     truncated and stays reachable however long `matches` is.
   - `matches`, `conflicted`, `truncated`, the limit of 20 keep their meaning and count **public** foods only. A
     private link never sets `conflicted`.
   - App rule (documented): show one result for review only when `matches` + `own_matches` hold exactly one food;
     otherwise let the user choose. Nothing is picked or merged automatically, also when a later catalog import
     adds a public product with that code.
2. `POST /v1/nutrition/foods/barcode/links` body `FoodBarcodeLinkInput {barcode, market, food_id}` →
   `201 FoodBarcodeLink {id, food_id, gtin, market, linked_at}`; a repeat → `200` same body +
   `X-RYFT-Already-Stored: true`. Diary write: diary gate + current health consent, checked inside the
   transaction (`RequireDiaryGrant`). `market` required (two capital letters). `barcode` validated with
   `nutrition.GTIN` (stored as the 14-digit form only; the original string is not stored). `food_id` must be the
   caller's own active food; anything else (public food, another account's, unknown, inactive) is `404`, the same
   answer for all. More than 20 links on one GTIN or 1000 links in the account → `409` (existing conflict body).
3. `DELETE /v1/nutrition/foods/barcode/links/{id}` → `204` for any valid UUID (idempotent; another account's ID or an
   unknown one answers the same `204` and deletes nothing). Erasure route: no flag, no consent, like the other
   DELETEs. Barcode never in a URL: the path carries only the random link ID.
4. `GET /v1/me/nutrition-export` first page gains `barcode_links` `[{id, food_id, food_name, gtin, market, linked_at}]`.

## Data (migration 0134, database-engineer)

`nutrition.barcode_links(id uuid PK, user_id → users ON DELETE CASCADE, food_id, gtin text CHECK 14 digits,
market text CHECK ^[A-Z]{2}$, created_at, UNIQUE(user_id,gtin,market,food_id), FK (food_id,user_id) →
nutrition.foods(id,owner_user_id) ON DELETE CASCADE)`, index `(user_id, gtin)`. RLS owner-only for SELECT/INSERT/
DELETE by `ryft_api` (`user_id = nutrition.account()`, insert also needs the food owned and active). No grant to
the ETL role, none to anything else. Not read by the public export view, the barcode conflict refresh, the
`nutrition.barcodes` table, search, or the gap capture. `HasNutritionData` counts it.

## Privacy and gap capture

- Private links live only in `barcode_links`; the public catalog, `nutrition.barcodes`, the export view, ETL
  conflicts and shared caches never see them (there are no shared caches on these routes: `no-store`).
- Gap capture (#513, `catalog_gaps.go`, switch off): it counts `len(out.Matches)==0`. This branch adds
  `FoodBarcodeResult.PublicGap()` = no public match **and** the account has no own link of that GTIN (always read,
  whether or not `include_own` is set). Coordination note to the phase-2 session: when #513 meets this branch,
  the call becomes `if out.PublicGap()`. Until then nothing counts (the switch is off and #513 is unmerged).
- Lookups never save a meal (unchanged; test). Logs: the nutrition prefix is logged, never a path or body; the
  metric `nutrition_barcode_lookups_total{result}` gains no barcode label (a new value `own` when only own matches).
- Lifecycle: unlink deletes the row; deleting the food (only via account deletion today: there is no food DELETE
  route) cascades; account deletion cascades; export lists them.

## Tickets

| # | Owner | What | Done when |
| --- | --- | --- | --- |
| T1 | api-contract-owner | `docs/API.md` subsection, changelog row, Swift mirror, JSON examples (success, repeat, conflict, truncated with own, unknown, invalid 422, 404, delete) | `make check-swift` + contract tests green |
| T2 | database-engineer | `0134_barcode_links.sql`, grants, RLS, migration tests | `TestMigrationVersions` + migration test green |
| T3 | Codex if it runs headless, else backend-engineer | model, store, handlers, metric value, export, `PublicGap`, tests | gate green |
| T4 | test-engineer (with T3) | the brief's test list incl. e2e Haferdrink 250 ml = 150 kcal | listed below |
| V | code-reviewer, security-privacy-reviewer | read-only review → `review.md` | no blocker open |

Order: T1 ∥ T2 → T3/T4 → V → fixes → gate → push (draft PR). No merge, no deploy, no production migration.

## Tests (brief list)
Private + public for the same code; unknown; invalid (422); >20 public with own still reachable; repeat, timeout
replay and 8 parallel POSTs → one food, one link; unlink, food deletion (cascade), account deletion; two accounts and
a switch (B never sees A's link, B's lookup of A's code equals unknown, B's link to A's food 404 = unknown food, B's
DELETE of A's link 204 and A's link stays); withdrawal during a link write (403, nothing stored); old client without
`include_own` gets today's bytes; a later public import → both listed, nothing merged; gap: `PublicGap` false with
an own link; e2e "Milch 1,5 %" (public) and "Haferdrink ungesüßt" (private 60 kcal/100 ml, 250 ml = 150 kcal, day +150).

## Rollback
Revert the PR; 0134 is additive (a new table); dropping it later needs a new migration. Old app builds are unaffected.

## Needs the owner
Merge order with #509 (this branch stacks on it). Whether the privacy text must name "codes you link to your own
foods" (stored diary data; no policy version change in this PR). No Terraform, no secret, no setting.
