# PR #344 (M12 recognition memory): fix round 2

You work in this worktree on branch `nutrition/recognition-memory` (head `0f548e55`). This is the last fix round.

## Rules
- Read `CLAUDE.md` first, then `docs/DECISIONS.md` D397–D410, `docs/STATUS.md`, and the `docs/OPERATIONS.md`
  section **Backups** (the `deleted_users` and **Hydration** restore steps).
- Never write AI attribution text anywhere (no "Generated with", no Co-Authored-By, no tool or model names in
  code, comments, docs or messages).
- Never weaken, delete or loosen an existing assertion. If an existing test now fails, fix the code, or change the
  test only where the direction below changes the behaviour on purpose (say which in your summary).
- Add one test per finding (at least one; Postgres integration tests use `RYFT_TEST_POSTGRES_URL` like the
  neighbouring tests in `backend/internal/store/nutrition_recognition_memory_test.go`,
  `backend/internal/store/hydration_test.go` and `backend/cmd/api/recognition_memory_test.go`).
- Migration 0105 is not applied anywhere yet (the PR is unmerged), so change
  `backend/internal/db/migrations/0105_nutrition_recognition_memory.sql` in place. Keep the number 0105; do not
  add a 0106 (another PR takes 0106).
- Do not commit, push or touch git state. Do not edit files outside this worktree. Do not touch `web/`,
  `infra/`, `deploy/` or `.github/`.
- Run `cd backend && gofmt -l . && go vet ./... && go test ./...` (and with `RYFT_TEST_POSTGRES_URL` if a local
  server is reachable) and `make check-api-doc` if you change `docs/API.md`. Report what ran and what was skipped.

## Findings (Codex r2, verbatim)

- [medium] Identifiable correction records survive account erasure (backend/internal/db/migrations/0105_nutrition_recognition_memory.sql:69-78)
  The contributor hash is derived from the account UUID, cell, and a weekly salt readable by the same database role. That role can also read account UUIDs and deletion tombstones, so it can attribute active-week records to specific accounts even after deletion. The eraser leaves these records and their counts in place until weekly finalization. The account exports also omit them.
  Recommendation: Treat active-week contributions as account data. Include them in access exports and remove them with their count adjustments in the same transaction as erasure, opt-out, withdrawal, deletion, or source-account merge.
- [medium] Finalized rates reveal outcomes for known five-account cohorts (backend/internal/store/nutrition_recognition_memory.go:319-328)
  The correction report publishes exact counts starting at five, and the same admin key can read and change the rollout allow-list. For a week with exactly five eligible accounts, a disclosed count of five reveals that every named account contributed to that food, language, and outcome cell. Dropping the contributor hashes at finalization leaves this inference intact.
  Recommendation: Suppress reports for small or operator-selected cohorts. Require a larger, predefined reporting population and suppress cells when either the contributor group or its complement is too small.
- [medium] Database restore can resurrect erased recognition memory (backend/internal/db/migrations/0105_nutrition_recognition_memory.sql:69-78)
  An erasure advances the revision and deletes memory in the live database. Restoring a backup taken before an erase or opt-out restores the old revision, setting, and rows together. The documented recovery process carries forward account-deletion tombstones and hydration erasures, but has no recognition repair. For an account that still exists, erased rows can reappear in the nutrition export even while rollout is off.
  Recommendation: Carry recognition settings and erasure revisions forward in the restore procedure and reconcile them before reopening traffic. If that state is unavailable, purge restored memory and redact restored drafts before serving them.
- [medium] In-flight drafts can persist personal selections after rollout is disabled (backend/internal/store/nutrition_recognition_drafts.go:88-96)
  Matching reads the feature flag before catalog search. If the operator disables the flag or removes the account before the draft is saved, persistence still accepts personal candidates because it checks only the account's memory revision. The upload can therefore store and return a newly personalized draft after the rollout change has committed.
  Recommendation: Recheck the account's rollout under the shared flag-row lock in the draft persistence transaction. Save the ordinary catalog candidates if rollout access has been lost.

## Direction (binding)

### 1. Active-week contributions are account data
- Replace the salted `contributor_hash` in `nutrition_recognition_correction_contributors` with the plain
  `user_id uuid` (FK to `users`). The hash gives no protection (finding 1), so drop it; the per-week open marker
  can stay (keep `salt` as the "week is open" marker only if renaming costs more than it is worth; otherwise
  replace it with `finalized_at timestamptz`, NULL = open, and adjust every reader). Keep one row per account
  per cell, so an account still counts once per weekly cell.
- In `public.erase_meal_photo_memory(account_id)` (the SQL eraser every path already calls: the erase route,
  opt-out, either consent withdrawal through `erase_meal_photo_recognition`, account deletion through
  `eraseRecognition`, and the merge source through the same deletion), in the same transaction: delete the
  account's contributor rows in open weeks and decrement the matching `nutrition_recognition_correction_rates`
  counts; delete a rate row whose count reaches 0 (the CHECK requires count > 0). Take the week row lock in the
  same mode order as the confirm and finalization so the three serialize (the confirm locks the week row FOR
  SHARE; finalization updates it). Check the lock order against `withApplyLock` and the account-deletion order
  so no new deadlock appears.
- The FK must not silently cascade away contributions without the count adjustment: the eraser runs before
  `DELETE FROM users`; choose the FK action so a missed path fails loudly or is still correct, and say which.
- Exports until finalization: add the account's open-week contributions (week start, label, language,
  outcome) to the operator recognition export (`backend/internal/store/nutrition_recognition_export.go`) and
  to the first page of the account's nutrition export next to `recognition_memory`
  (`backend/internal/store/nutrition_export.go`). That is an additive contract change: add the field, its JSON
  example and a changelog entry in `docs/API.md`, the JSON schema under
  `backend/internal/model/testdata/schemas/`, and the Swift mirror/fixture where the existing
  `recognition_memory` field has one (`scripts/swift/CheckFixtures.swift`, `scripts/check_swift.sh`).
- Merge: list the source's contributor rows in `merge.go`'s "removed with source account" table list.
- `backend/internal/store/delete_coverage_test.go` must cover the table.
- Test: an account with open-week contributions in two cells (one shared with another account) is erased
  (opt-out or erase route), then deleted in a second case: its rows are gone, the shared cell's count drops by
  one, the solo cell's rate row is gone, the other account's contribution stays, and the export lists the rows
  before erasure.

### 2. Small cohorts
- A week is published only when at least **20** distinct accounts (with learning on, i.e. accounts that
  contributed under the existing eligibility check) contributed that week; otherwise the whole week is
  suppressed (no week entry, no cells).
- A cell (one outcome count for a food, language) is null when its count is under **5** or when the week's
  contributing accounts minus the count is under **5**.
- Record the week population at finalization (e.g. `accounts bigint` on the week row, set from the distinct
  contributors in the same transaction that closes the week and deletes the contributor rows), so the report
  never needs per-account data after finalization.
- Keep the response shape (D409): omit groups and weeks with no disclosed cells; nulls stay nulls.
- Record the numbers (20, 5, complement 5) in D405 (update the entry in place; the PR is unmerged) and in
  `docs/API.md` where the admin route describes disclosure.
- Test: weeks with 19 and 20 contributing accounts; a cell with count 5 in a 20-account week is shown, a cell
  with count 16 (complement 4) is null, a cell with count 4 is null.

### 3. Restore
- Add `scripts/sql/recognition_restore_export.sql` (run on the live database before the restore: per account
  `id`, `recognition_memory_enabled`, `recognition_memory_revision`) and
  `scripts/sql/recognition_restore_repair.sql` (run on the restored database as the migration owner, in one
  transaction, after `deleted_users` is reimported), in the style of the hydration pair.
- The repair reads a temp table `recognition_restore_snapshot`. For every restored account that is not in
  `deleted_users`: if the snapshot's revision is higher than the restored one, or the snapshot's setting
  differs, set the setting from the snapshot, set the revision to greater than both, and run the eraser's
  effects (delete memory and open-week contributions with count adjustment, redact personal candidates in
  `ready` drafts) for that account. Accounts missing from the snapshot (created after the export) keep their
  restored state; snapshot rows for accounts missing from the restore are ignored.
- Without the snapshot (an empty temp table, or a documented flag in the script): purge all
  `nutrition_recognition_memory`, remove every open-week contribution and its counts, redact personal candidates
  in every `ready` draft, and advance every account's revision, so in-flight admissions cannot write.
- Add a **Recognition** paragraph in `docs/OPERATIONS.md` → **Backups**, after **Hydration**: export with
  step 1, keep traffic and writes closed, run the repair after reimporting `deleted_users`, reopen traffic only
  after it commits; the no-snapshot fallback. Exact `psql` commands like the hydration block.
- Test (like `TestHydrationRestoreTombstones`): the export taken after an erasure and an opt-out, a "restored"
  state with the old revision, setting, memory rows, contributions and a draft with a personal candidate; after
  the repair, the memory and contributions are gone, counts adjusted, the draft redacted, setting and revision
  carried forward; an untouched account keeps its memory. A second case runs the no-snapshot fallback.
- Add a new decision **D411** (restore of recognition memory) at the end of the D397–D410 block.

### 4. Rollout at draft persistence
- In `persistRecognitionDraft` (`backend/internal/store/nutrition_recognition_drafts.go`), in the same
  transaction and under the shared flag-row lock (`SELECT ... FROM feature_flags WHERE key=$1 FOR SHARE`, as
  `recognitionConfirmMayLearn` does), recheck `flags.Enabled` for the account. If access is lost (flag missing,
  off, or the account no longer allowed), persist the ordinary catalog candidates.
- "Ordinary catalog candidates" means the list `photoCandidates` builds without the memory match, not the SQL
  redaction (redaction drops a personal candidate that also had search evidence and can leave four candidates).
  So `matchPhotoItems` (`backend/cmd/api/meal_photo_dispatch.go`) also builds the ordinary candidates per item,
  and `RecognitionDraftInput` carries them; persistence picks the ordinary ones when rollout is lost and, while
  you are there, also when the revision is stale (keep the SQL redaction as the fallback for drafts without the
  ordinary list and for erasure of already stored drafts).
- Check the lock order: the apply lock is held, then the flag row FOR SHARE, the same order as the confirm;
  account deletion locks flag rows FOR NO KEY UPDATE by key. Say why no deadlock is added.
- Update D406 (and D407 if the stale path changes) in place.
- Test: the flag is disabled (and, as a second case, the account removed from the allow-list) after matching
  and before persistence; the stored and returned draft has the ordinary candidates (the search match that was
  merged into the personal candidate is back as an ordinary candidate, no `personal` basis anywhere).

### If one needs a redesign
If a direction above cannot be done correctly in this round, do not ship a half fix: stop on that item, record it
as a residual in `docs/STATUS.md` (the #344 section) with what is missing, and say so in your summary.

## Docs
- `docs/STATUS.md`: the #344 section lists this round's fixes and any residual.
- `docs/work/2026-12-08-recognition-memory/review.md`: append "Round 2 (Codex r2)" with each finding and
  fixed (test name) or residual.

## Return
Per finding: fixed (test name) or residual and why; files changed; the commands you ran and their results; any
existing test you changed and why.
