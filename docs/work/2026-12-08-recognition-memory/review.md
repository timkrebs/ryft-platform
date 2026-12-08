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

## Round 1 (Codex r1 on c75abae9, received 2026-12-08)
CI red on c75abae9 (run 48030120228): `TestRecognitionMemorySettingsAndErasure//v1/me`, PATCH `/v1/me` with
`{"recognition_memory":{"enabled":false}}` answers 500.

Six medium findings; the head architect's direction applies all of them:
1. Open drafts keep and can recreate erased memory → per-account memory revision, advanced on erase and opt-out
   under the apply lock; redact `personal` candidates from open drafts; check the revision at draft persistence and
   at confirm; a stale draft saves the meal without learning.
2. Consent withdrawals on the rollback revision leave memory → the new migration extends the shared SQL recognition
   eraser; test with the previous API's SQL against the migrated schema.
3. Rates keep photo-derived free text → key by the chosen catalog food's public identifier or category; fixed
   `other` bucket for unmatched, removed, added and user-created items; test no photo text reaches the table.
4. Overlapping windows reveal suppressed counts → finalized, non-overlapping ISO-week buckets only; suppression on
   distinct contributing accounts (< 5), one contribution per account per cell; no reconstructing totals; a
   per-week contributor set hashed with a weekly salt, dropped at finalization.
5. Confirm writes after the rollout is switched off → rollout, setting and consents checked inside the confirm
   transaction under a shared lock on the flag row.
6. A slow memory lookup fails a paid draft → ~300 ms child deadline for the optional reads; a blocked lookup still
   gives a ready draft with ordinary candidates.

### Round 1 result (lead read every hunk)
- **CI.** The meal-photo test harness built the handler without the insight cache; `PATCH /v1/me` panicked in
  `h.cache.forget` and the recovery middleware answered 500. The harness now sets `cache: newInsightCache()` as
  production does; the settings test also checks an allow-listed `GET /v1/me` serves `recognition_memory`.
- 1 fixed (`users.recognition_memory_revision`, captured on admission, carried into the draft; erase/opt-out bump
  it and redact `personal` candidates in SQL; stale drafts save without learning) —
  `TestRecognitionMemoryEraseRedactsOpenAndInFlightDrafts`. D407.
- 2 fixed (0105 replaces `erase_meal_photo_recognition` and the 0103 trigger function to call
  `erase_meal_photo_memory`; the Go handlers no longer delete separately) — `TestRecognitionMemoryLegacyConsentWithdrawal`.
- 3 fixed (cells keyed by public catalog UUID or `other`, CHECK-constrained) — `TestRecognitionMemoryRatesUsePublicIDsAndOther`. D408.
- 4 fixed (finalized ISO weeks, distinct accounts per cell via weekly-salted hashes deleted at finalization,
  totals always null, no query parameters) — `TestRecognitionMemoryCorrectionStats`, `TestRecognitionMemoryWeeklyContributors`. D405, D409.
- 5 fixed (`recognitionConfirmMayLearn`: flag row `FOR SHARE`, revision, setting, consents in the confirm tx) —
  `TestRecognitionMemoryConfirmRechecksRollout`. D406.
- 6 fixed (300 ms child deadline for flags + memory read) — `TestRecognitionMemoryLookupDeadlineKeepsDraftReady`. D410.
- Lead notes, no change: rates are now written only when the confirm may learn (flag, switch, both grants,
  current revision), stricter than before (D406). The memory eraser takes the apply lock itself; advisory locks
  are re-entrant, so callers that already hold it are unaffected. The new SQL is for a security-privacy pass
  together with D398 before the flag goes on.
- Not run locally: Postgres refused to start in both sandboxes (Codex checked the SQL on an embedded Postgres);
  the `RYFT_TEST_POSTGRES_URL` tests run first in CI.

## Recommended before the flag goes on
A security-privacy review of the rates' disclosure (D405) together with the lawyer's answer on D398.

## Round 2 (Codex r2)

1. **Identifiable correction records survive account erasure — fixed.** Open-week contributions are account
   data in both exports. The shared eraser removes them and adjusts their counts in the same transaction.
   The contributor foreign key restricts user deletion until the eraser removes the rows through that path.
   `TestRecognitionOpenContributionsErasure` and `TestRecognitionMemoryDeleteCoverage` cover opt-out,
   deletion and source-account merge.
2. **Finalized rates reveal outcomes for small cohorts — fixed.** Finalization stores the distinct week
   population and deletes the contributor rows. Disclosure requires 20 contributing accounts in the week
   and at least 5 in the cell and its complement. `TestRecognitionCorrectionCohortDisclosure`.
3. **Database restore can resurrect erased recognition memory — fixed.** D411 and the Backups runbook
   cover the pre-restore snapshot, transactional repair and empty-snapshot purge. `TestRecognitionRestoreErasure`.
4. **In-flight drafts can persist personal selections after rollout is disabled — fixed.** Persistence
   rechecks the flag under the same shared row lock as confirm. Loss of access or a stale admission
   uses the original catalog list, including any search match merged into a personal candidate.
   `TestRecognitionMemoryDraftRechecksRollout`.

Draft persistence and confirm take the account apply lock before the flag lock. Account deletion takes
the same account lock before locking allow-list rows by key and reaches the week locks after the flag
locks. A confirm holds the flag and then the week. Erasure and finalization acquire multiple week locks
in ascending order. Finalization takes only week locks and no path holding a week lock subsequently
requests a flag lock.

The local database bootstrap failed on shared memory. The Go integration tests require a reachable test
server. Embedded database checks applied the migrations and exercised contribution erasure, export, the
delete restriction, finalization thresholds and both restore paths.
