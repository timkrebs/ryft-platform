# Review — M12 recognition memory (lead, hunk by hunk, 2026-12-08)

Codex wrote the change (one task, tests first); the lead read every hunk.

## Fixed by the lead
1. **User-written text in the anonymous rates.** An `added` item was counted under the food's
   `canonical_name`, which for a food the account created itself is the user's own text. Now a custom food is
   counted under the empty label (`recordRecognitionCorrections`; D401 updated).
2. **A memory read failure failed the whole draft** as `provider_error` after a paid model call. The memory
   only reorders candidates, so a failed read now logs a warning (no account data) and keeps the catalog order.
3. **D405's residual risk was understated.** Overlapping windows, or a total minus the disclosed labels, can
   recover a suppressed cell. The D-entry now says the threshold guards the route and is not anonymisation.

## Checked, no change
- Migration 0105: cascade, RLS, `ryft_api` grants, revokes from Supabase roles, flag seeded off; rates have no
  user column (the delete-coverage test pins the five columns).
- The confirm: memory and rates are written in the confirm's transaction under the apply lock, after the meal
  is created, and only on the first confirm (a replay returns before). Meal items come back in `position`
  order, so `meal.Items[i]` matches `body.Items[i]`.
- The memory read runs after the model call and outside every other lock (no nested advisory lock).
- `PATCH /v1/me`: the locked path now also covers a `recognition_memory` patch; `SetsProfileBody` is a subset
  of `touchesAge`, so no consent path is lost.
- Erasure: decline of `meal_photo`, health-data withdrawal, the switch off, the erase route (served with the
  flag off and exempt from the beta gate), merge source (dropped and reported), account deletion (cascade).
- Prune: memory older than 12 months (`FOR UPDATE SKIP LOCKED`), rates older than 400 days.

## Not run locally
`initdb` was refused in this session, so the Postgres-backed store and API tests run first in CI.
`go vet`, the tests that need no database, `make lint` and `make check-api-doc` pass locally.

## Recommended before the flag goes on
A security-privacy review of the rates' disclosure (D405) together with the lawyer's answer on D398.
