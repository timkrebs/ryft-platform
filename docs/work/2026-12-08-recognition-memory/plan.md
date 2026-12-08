# M12 — the meal photo learns from corrections (dark)

Brief: head-architect, 2026-12-08. Branch `nutrition/recognition-memory` off `origin/main` (aa0c9a4e).
Implementer: Codex (one task, tests first). Lead: checks every hunk, runs the tests, commits, opens the PR.

## Goal
When a user corrects the photo review, the next suggestion for that user starts from the correction. The model is
never trained, no photo is stored (D371), nothing more goes to the model: the learning lives in RYFT's matching to
the catalog.

## The owner's decisions (2026-12-08) → D397–D399
- **D397 Scope.** The per-user memory, plus the anonymous daily correction rates. No synonyms, portion defaults,
  prompt work or evaluation set. No photo donations.
- **D398 The switch "Learn from my corrections".** Its own setting. On by default, but it only *applies* to an
  account that holds the `meal_photo` AI consent (D372). Whether default-on holds under Art. 9 GDPR is a lawyer
  item (`web/docs/LEGAL_CHECKLIST.md`). The flag `nutrition.recognition_memory` stays off until it's answered.
- **D399 Retention.** A memory row is deleted 12 months after its last use. Rate rows are deleted after 400 days.

## Lead's design calls → D400–D40x (Codex writes them; numbers in order)
1. **Storage of the setting.** `users.recognition_memory_enabled boolean NULL`; NULL = the default (on). A later
   opt-in answer from the lawyer flips the default in code without rewriting rows.
2. **What is a correction.** Per draft item, by `draft_item_id`, compared with the candidate shown first
   (`candidates[0]`) and its `proposed_portion`. One outcome per item:
   - `kept`: same food as `candidates[0]` and the amount equals its `proposed_portion` (quantity, unit, portion);
   - `food_changed`: another food (another candidate, or any food when the item had no candidates);
   - `amount_changed`: the food of `candidates[0]` with another amount;
   - `removed`: a draft item that is not in the confirm;
   - `added`: a confirm item without `draft_item_id`; its label is the chosen food's catalog name, normalised, in
     the draft's language.
3. **Memory writes.** `food_changed` and `amount_changed` upsert (user, label, language) → food, quantity, unit,
   portion, `times_chosen + 1`, `last_chosen_at = now`. A `kept` item whose first candidate was `personal` refreshes
   `times_chosen`/`last_chosen_at` (a use for the 12-month clock). `removed` and `added` write no memory.
4. **Ranking.** At draft build (`matchPhotoItems`), when the flag is on, the setting is on and the consents hold:
   for an item whose normalised label and language match a row, the remembered food comes first with
   `match_basis: ["personal"]` (plus any basis the search gave it), `match_confidence: "high"`, and
   `proposed_portion` = the remembered amount as a catalog selection, calculated exactly like the other
   candidates. Other candidates follow, without duplicates, at most 5 in all. A remembered food that is gone from the
   catalog (or no longer selectable) is skipped and its row deleted. A remembered portion that no longer exists
   falls back to the model's amount, as for the other candidates.
5. **The erase route is served whatever the flag says.** Erasure must not depend on a feature flag; it is exempt
   from the beta gate and the consent checks, like `DELETE /v1/nutrition/recognition/{id}`.
6. **Rates privacy.** The rate table has no user id. The admin read only sums over a window (1–90 days), never per
   day, suppresses every cell under 5 (as `null`) and leaves out a label whose cells are all suppressed. Residual
   risk for the reviewer: a rare label used by one known person; mitigated by admin-key-only access and the window.
7. **Flag off = nothing changes.** `GET /v1/me` has no `recognition_memory` key, `PATCH` with it is `422`, drafts
   carry no `personal`, the confirm writes no memory and no rate. The erase route still answers `204`.

## Tickets (all Codex, one task, tests first)
| # | Ticket | Acceptance |
|---|---|---|
| T1 | Contract in `docs/API.md` (changelog row, examples, Swift mirror) | `make check-api-doc`, `make check-swift` green; additive only |
| T2 | Migration 0105 + flag seed (off) + RLS/grants | migrate test; delete-coverage test extended |
| T3 | Store: memory read/upsert/erase, rates counting, prune, stats | Postgres tests listed in the brief |
| T4 | Handlers: `/v1/me` GET/PATCH, erase route, admin stats, confirm + draft wiring, consent withdrawals, merge | API tests incl. flag-off and cross-account |
| T5 | Docs: DECISIONS D397+, LEGAL_CHECKLIST (Art. 9 item + DE/EN paragraph), STATUS, ARCHITECTURE pkgmap counts | `make lint` green |

## Risks
- The confirm transaction grows; keep the extra writes in the same tx and under the same lock, no extra round trips
  per item beyond one upsert and one rate increment.
- `/v1/nutrition/recognition/memory` vs `/{id}`: the literal route must win (Go 1.22 mux does).
- Stale pkgmap counts in `docs/ARCHITECTURE.md` fail lint (seen before).

## Rollback
Dark behind `nutrition.recognition_memory` (off). Revert the PR; the migration only adds tables and a nullable column.

## Needs the user
- Nothing on merge (flag off). Later: the lawyer's answer on default-on (Art. 9) and the privacy paragraph; then a
  privacy version and the flag.
