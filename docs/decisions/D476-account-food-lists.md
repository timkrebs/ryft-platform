## D476 — Account food lists for the food picker: Recent, Favourites, Own (2026-12-29)

**What.** The owner's order of 29 Dec, section 2, answering the app request "Food picker shortcuts" (ryft-app
`docs/API_REQUESTS.md` at `a61536b4`). `GET /v1/nutrition/food-lists/{kind}`, `kind` = `recent` | `favorites` |
`custom`, answers `FoodListPage` (`kind`, `foods` as search hits, `next_cursor`). Contract: `docs/API.md` → Nutrition
food selection → Food lists. Plan and handover: `docs/work/2026-12-29-food-lists/`. Migration 0133 (an index only).

1. **Route and names.** Not under `/foods/`: `/foods/lists/{kind}` and `/foods/{id}/portions` would both match
   `/foods/lists/portions`, and the stdlib mux refuses conflicting patterns. The kind names follow v1:
   `favorite` routes, `POST /foods/custom`, food type `custom`.
2. **Recent.** The foods of the caller's saved meal items from the last 90 days by save time (`meal_items.created_at`,
   the window `last_used_portion` already uses, so every Recent row has a usable last selection when one exists),
   one row per food ID, positioned at its latest entry's eating time (`meals.consumed_at`), order `consumed_at DESC,
   food_id DESC`. Only saved items count: search, barcode lookups and photo drafts write none. A meal saved today for
   an earlier day counts and sits at that day. `last_used_portion` keeps its search meaning (the latest saved).
3. **Favourites** by favourite time, **Own** = the caller's own active `custom` foods by creation time (recipes out),
   both with or without a meal. Each ordered by its timestamp then food ID, descending.
4. **Visibility and market** are search's: an active food that is public or the caller's own; a delisted food (made
   `inactive` by 0129's market-scoped retirement) drops out of all three lists. `market` is validated as on search
   but neither filters nor reorders: search uses the market only to rank, and a list's order is the account's own.
5. **Entries are search hits.** The page goes through the same `enrichFoodSearch` as search, so `subtitle`,
   `default_portion`, `last_used_portion` (g/ml fallback only when the saved amount evidences it), `reference_portion`
   and `favorited` come from one calculator. The localized name follows detail. No meal IDs, eating times or
   quantities beyond the selection fields: the lists are no diary or export.
6. **Cursor.** Opaque, 14 bytes: a version, the kind, the offset of the next page in the stable order, and an 8-byte
   SHA-256 tag over the account, kind and offset. Review round 1 (code and security reviewers): a keyset cursor
   (timestamp, food ID) would put the user's eating time to the µs and a food ID into the URL, and Google's request
   log keeps full URLs with the caller's IP. Sealing it would tie the lists to the api's data key (optional outside
   production, `internal/sealed` is api-only). A position carries nothing of the diary and needs no key. A malformed
   cursor, another kind's or another account's answers `422`; the app drops it and reloads page 1. The tag is an
   integrity check against stale cursors after an account switch, not access control: RLS and the user filter scope
   every page. Pages read the current state, so a change between pages can repeat or miss a food; the app reloads
   page 1 after a change. Limit 1–50, default 20; at most 5,000 deep (search stops at 1,000).
7. **Access.** The diary gate (`nutrition.diary_enabled` or `nutrition.enabled`), like search; no Plus, no AI consent.
   Reads need no current consent and stay readable after a withdrawal, as `GET /meals` (owner access). The writes that
   feed the lists keep their in-transaction consent check; `DELETE favorite` and meal deletion keep working without
   flags or consent. The lists read the same rows as the diary, so once D442 (erase after a withdrawal, #432) lands
   they empty with it; nothing here keeps a copy.
8. **Index, no cache.** 0133 adds `nutrition_items_user_recent (user_id, created_at DESC) INCLUDE (food_id, meal_id)
   WHERE food_id IS NOT NULL`, so Recent reads only the window, not the account's whole history. No cache: a second
   device reads the same lists straight after the writes. An offset also reads the rows before the page; a list is
   one account's few hundred foods. Measured in CI by `TestFoodListsMeasured` (see the PR).

**Why.** The picker needs account-wide shortcuts on a fresh install without loading the privacy export.

**Reversible.** Revert the PR; the index may stay or go with `DROP INDEX nutrition.nutrition_items_user_recent`.
