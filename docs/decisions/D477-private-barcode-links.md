## D477 — Private barcodes: a separate, idempotent link to an own food (2026-12-29)

**Status: proposed.** The owner approves with the merge. Builds on D474 (#509: the shared GTIN check). Migration 0134.
App request "Personal barcode lookup" (ryft-app `a61536b4`).

1. **A link resource, not a field on `POST /v1/nutrition/foods/custom`.** The user links a code to a new or an
   existing own food and can undo it; both need a resource. The custom route keeps its replay hash and its
   behaviour for every old build. Food and code live apart: unlinking keeps the food, a food that goes takes its
   links (FK cascade). A new food plus link is two idempotent steps (`client_request_id`, then the natural key
   `(account, gtin, market, food)`); a partial success resumes by replaying both in order.
2. **Own table `nutrition.barcode_links`**, never `nutrition.barcodes`. Owner-only RLS, `ryft_api` SELECT/INSERT/DELETE,
   no grant to the ETL role. A composite FK to `foods(id, owner_user_id)` makes a link to a public or a foreign food
   impossible in the database. Only the 14-digit GTIN is stored, not the scanned string. The public catalog, its
   export view, the conflict refresh, search and the gap list never read it.
3. **Lookup:** `include_own: true` adds `own_matches` (FoodSummary + `link_id`, `market`, `linked_at`); without it the
   answer is byte for byte the old one. `matches`/`conflicted`/`truncated`/20 stay public-only. Order: query market,
   newest, food ID, link ID. At most 20 links per account and GTIN and 1000 per account (409), so `own_matches` is
   never truncated. Nothing is picked or merged: the app auto-shows only when exactly one food is in both lists.
4. **No existence leak:** a foreign or public `food_id` is the same 404 as an unknown one; DELETE answers 204 for any
   valid UUID; a foreign code looks unknown.
5. **Gates:** the link POST is a diary write (diary gate, current health consent inside the transaction); DELETE is an
   erasure route (no flag, no consent, on the narrow path). No Plus, no AI.
6. **Gap list (#513, switch off):** `FoodBarcodeResult.PublicGap()` is false when the account has an own link of the
   code, whether or not `include_own` was sent, so the account's scans after linking no longer count. The miss before
   the link may already have counted (it is a real public miss). The two edits don't conflict textually, so git keeps
   #513's `len(out.Matches) == 0`: whichever PR lands second must change it to `out.PublicGap()` and add a handler
   test (link, look up with and without `include_own`, gap count 0). Until then nothing counts: the switch is off.
7. **Lifecycle:** unlink = delete; food deleted or account deleted = cascade; `barcode_links` on the export's first page.

Reversible: revert the PR; the table is additive (dropping it needs a new migration). Old builds are unaffected.
