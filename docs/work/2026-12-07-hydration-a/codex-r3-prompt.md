You work in the git worktree you were started in (branch `feat/hydration`, PR #342). This is the last fix round.
Read `CLAUDE.md`, `AGENTS.md` and `docs/work/2026-12-07-hydration-a/plan.md`, then what this branch already has:
`docs/API.md` → "Hydration — tags, logs and the daily guide value", D390–D395 in `docs/DECISIONS.md`,
`docs/OPERATIONS.md` → the "**Hydration** (D390)" restore paragraph (about line 5985), `scripts/sql/hydration_restore_tombstones.sql`,
`backend/internal/store/hydration.go`, `backend/cmd/api/hydration.go`, migration `0104_hydration.sql`, their tests,
and `backend/cmd/api/tick.go`.

Rules:
- **Tests first.** Write one test per finding (and one for the retention) that fails without its fix, then the fix.
  Postgres-backed tests go where the existing hydration store and handler tests run.
- **Never delete or weaken an existing assertion.** If an existing test pins behaviour the brief changes, add the
  new case next to it and say so in your report.
- Never write AI attribution text anywhere (no "generated with", no Co-Authored-By, no assistant or model names).
  Do not commit, push or create branches.
- Migration 0104 is not applied anywhere yet (the PR is unmerged and main ends at 0103): change 0104 itself, add no
  0105. Keep RLS, policies, grants and the delete-coverage tests green.
- Do not touch `deploy/run/config.env`, `web/content/legal`, any Sentry or meal-photo file, `infra/`, `../app`,
  or `backend/internal/model/account.go` (privacy PR #338 edits it and merges tonight; put new code elsewhere,
  for example `internal/model/hydration.go`).
- Every contract change is **additive** and gets one changelog row (dated 2026-12-07, after the existing hydration
  row) plus updated text, JSON examples and the Swift mirror where a shape changes. The app is building against the
  current text: no renamed or removed field, no new required field, no changed status for an existing case
  except where a finding below demands it. `make check-api-doc` must stay green.
- Record every call in a new **D396** in `docs/DECISIONS.md` (after D395, same style) and reference it in code
  comments where a rule lives. No health values, tag names, volumes or caffeine in logs.

## The four findings (Codex r2, verbatim), fix each as recommended

- [medium] Backup repair can bring back an erased sticker preset (docs/OPERATIONS.md:5985-5992)
  The pre-restore export includes only tags that are currently tombstones. If a user deletes a tag after the backup and then explicitly restores it with a new preset, the current row is live and omitted from the export. Restoring that backup brings back the erased name and settings. A fresh change feed then serves those values again.
  Recommendation: Retain tag erasure metadata across explicit restores. During backup repair, use it to prevent older erased presets from returning and preserve the replacement preset when it is available.
- [medium] A queued delete can erase a preset written after recovery (backend/internal/store/hydration.go:232-247)
  Tag deletion checks only the numeric revision. If recovery rewinds a tag from revision 2 to 1, the next edit can issue revision 2 again. An offline delete queued against the old revision 2 then matches and clears the new preset. Rotating the change-feed generation only protects reads, so a client can lose the new preset even if it later handles the sync reset.
  Recommendation: Bind conditional hydration writes to the sync generation and check it in the write transaction, or ensure recovery can never reuse a revision.
- [medium] Hydration accepts consent to a policy that omits hydration (backend/cmd/api/hydration.go:60-68)
  The write gate checks that the grant matches the API's configured policy version. This branch still configures 2026-12-01, which omits hydration. Enabling the database flag early, or rolling the API back to this revision while the flag stays enabled, lets accounts with that grant store drink logs and presets. The rollout instructions are the only safeguard against that ordering.
  Recommendation: Require an admitting grant to a published policy version that covers hydration, in addition to the current-policy check. Keep export and erasure independent of that requirement.
- [medium] Deleting unknown logs creates permanent state while hydration is dark (backend/internal/store/hydration.go:344-353)
  The API bypasses the rollout and consent gates for deletion, and the store inserts a tombstone for every previously unseen log ID. An account that has never had hydration access can therefore accumulate permanent rows. Even one such deletion makes the account ineligible as a merge source because the merge guard checks for any hydration row or sync state. The request limiter bounds the rate but leaves total storage unbounded.
  Recommendation: Keep erasure of existing logs available. Require current or recorded prior hydration eligibility before creating a tombstone for an unknown ID, and bound that path without limiting erasure of saved logs.

## How (the lead's design; deviate only if the code forces it, and say why in D396)

1. **Tag erasure metadata.** Give `hydration_tags` the last erasure's revision and time (for example
   `erased_revision`, `erased_at`), set by DELETE and by the restore repair, and **kept** by the explicit restore
   and by later edits. The pre-restore export (OPERATIONS) becomes one snapshot of every tag row and every log row
   of every account: kind, user_id, id, revision, deleted_at, the tag's erasure metadata, and the preset fields
   **only** for live tags that carry erasure metadata (the replacement preset). Say in OPERATIONS that the file
   then holds those preset fields and must stay private and be removed after the restore is verified. The repair
   script, for a tag whose restored row is older than the export's erasure (restored revision < exported
   `erased_revision`, or no restored row): writes the exported replacement preset when the export has a live row
   with one, else a cleared tombstone. Restored rows never bring back a preset the export shows as erased later.
   Keep the existing tombstone rules for logs.
2. **No reused revision.** Choose "recovery never reuses a revision" (simpler; no contract field): the repair
   lifts every restored tag and log of an account in the export to `greatest(restored, exported) + 1` with a fresh
   change sequence, and writes a cleared tombstone at `exported + 1` for a row the export has and the restored
   database lacks (a tag then follows the existing restore route; a log ID stays erased). Rows erased by the
   account deletion (`deleted_users`) stay out, as now. API.md: one additive note that after a recovery (which
   always answers `409 hydration_sync_reset` first) a revision can be higher than the last one the app saw by more
   than 1. Test: restore a tag rewound from revision 2 to 1, run the repair, edit once, and a queued
   `DELETE ?revision=2` gets `409 revision_conflict` with the new preset intact; same for a log PATCH.
3. **Hydration consent.** Add `hydrationPolicyVersions = "2026-12-08"` with `NamesHydration(version string) bool`
   in `internal/model/hydration.go`, modelled on `ryftAgePolicyVersions`/`NamesRyftAge` (a comment: every later
   privacy PR adds its version in the same PR as its text; never remove one). Every hydration `POST`, `PUT` and
   `PATCH` (tag put and restore, log create and patch) needs the current-policy check as now **and** an admitting
   grant whose `policy_version` `NamesHydration`; refused → the existing `403 consent_required` (no new code), with
   `CONSENT_ENFORCE` `on` or `warn`. With enforcement `off` follow what the gate does today for diary writes and say
   so in D396. The store's lock rechecks the same grant row, so the version cannot change under it. Both DELETEs
   and the export stay outside this gate. If the handler struct already has an injectable policy predicate pattern
   (like `agePolicyNames`), use it so tests can name a test version. API.md: the gate row 4 text gains that the
   grant's version must name hydration (2026-12-08 is the first). Tests: a grant to 2026-12-01 configured as the
   current policy is refused on all four write kinds; a grant to a naming version passes; DELETE and export pass.
4. **Unknown log ID delete.** Record eligibility: `hydration_sync_state` gains a timestamp (for example
   `eligible_at`) set by every gated write. `DELETE /v1/hydration/logs/{id}` for an ID with no row writes a
   tombstone only when the account has recorded eligibility or is eligible now (flag on for the account and a
   current grant that names hydration; the handler decides and passes it to the store), and only while the
   account holds fewer than **1,000** tombstones that a delete created without a prior row (mark them, for
   example by a column, so counting is exact and cheap with an index). Otherwise it answers `204` and writes
   nothing: no row, no sync state, no sequence (check before `hydrationWrite` bumps the sequence, or roll it back).
   Deleting an existing log is never refused by eligibility or the cap. API.md: the DELETE text states both cases
   (still `204`). Tests: an account that never had the flag deletes an unknown ID → `204`, zero hydration rows and
   no sync state, and the admin merge accepts it as a source; with recorded eligibility the tombstone is written;
   at the cap no new tombstone but an existing log is still erased.

## The owner's decision (2026-12-07): tombstones are pruned after 90 days

Add a step to api's existing tick (`tick.go`, next to the meal recognition cleanup, its own `dbStepBudget`
deadline, bounded batches, idempotent; errors logged without values). It deletes tag and log tombstones whose
`deleted_at` is older than 90 days, clears tag erasure metadata older than 90 days (backups are kept 7 days, so
nothing older can be restored; say so in D396), and records per account in `hydration_sync_state` the highest
change sequence it pruned (for example `pruned_seq`) and raises a per-account revision floor so a re-created ID can
never get a revision a pruned tombstone had (or argue in D396 why that cannot happen). `GET /v1/hydration/changes`
with a cursor whose sequence is below the account's pruned sequence answers `409 hydration_sync_reset` (existing
code), so the device re-reads in full. Tests: prune at 90 days + 1 second and not at 90 days − 1 second; an old cursor
gets the reset and a cursor at or after the pruned sequence does not; the tick step runs. Docs: API.md changelog
row and the `hydration_sync_reset` row in the error table and section text (additive: "or older than the oldest
retained tombstone"); OPERATIONS: the retention (where the other retention jobs are listed, and the hydration
data section); `docs/OBSERVABILITY.md` only if tick steps are listed there.

## The owner's answers to the earlier open questions (2026-12-07): record in D396, change nothing unless the code
## disagrees

- Sweat stays 0 without N2R enrolment or consent (check that `HydrationSweat` and its test do that).
- No ORS drink type for now.
- Today's weight is used for past days (check that the range read does that and API.md says so).

## Docs

`docs/STATUS.md` hydration entry: the round-3 fixes, the retention, and as **known residuals** anything you could
not fix without a redesign. `docs/ARCHITECTURE.md` package map counts if tests move them (`scripts/pkgmap.sh`).

## Verify and report

Run and report each: `cd backend && go vet ./... && go test ./...` (the Postgres suites need the repo's test
Postgres; say if it was unavailable), `make lint`, `make cloudrun-check`, `make check-api-doc`,
`scripts/pkgmap.sh --check`. Return: per finding the fix and the test name that fails without it; the retention
and its test; the exact API.md additions (quote each changelog row); D396's list; files changed; anything you
could not do.
