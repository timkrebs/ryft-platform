You work in the git worktree you were started in (branch `feat/hydration`, PR #342, already merged with
`origin/main`). Read `CLAUDE.md` and `AGENTS.md` first, then `docs/work/2026-12-07-hydration-a/plan.md`, D390–D395 in
`docs/DECISIONS.md`, and `docs/API.md` → "Hydration — tags, logs and the daily guide value". This round fixes four
review findings. Nothing else changes.

Rules:
- **Tests first.** For every finding write at least one test that fails without its fix (run it, see it fail, then
  fix). Name each test after its finding in a comment (`// Codex r1 finding 1` … `4`).
- Never write AI attribution text anywhere (no "generated with", no Co-Authored-By, no assistant or model names).
- Never delete or weaken an existing assertion. If an existing test pinned the old behaviour that a finding removes
  (for example a revision-0 PUT reviving a tombstone), change only that expectation, and list each one in your report.
- Do not commit, push or create branches. Do not touch `deploy/run/config.env`, `web/content/legal`, `infra/`,
  Sentry or meal-photo files, or `../app`.
- Migration **0104 is not applied anywhere yet** (the PR is unmerged): change `0104_hydration.sql` in place; no 0105.
- Decisions: no new D number. Add an `- **Amended (Codex r1).**` bullet list to D390 (or D395 where it fits better)
  with each call below and its reason.
- No health values, tag names, volumes or caffeine in logs. Stdlib + pgx only.
- `docs/API.md`: every change is additive and visible in the hydration changelog row (one new row for this round):
  the sync-reset response, the restore call, the conditional tag delete. JSON examples for every new shape and
  error, the error-code tables, the Swift mirror, and whatever `make check-api-doc` / `scripts/check_api.py` and
  `model.APIErrorCode` compare. The section is still dark and has never been served, so a required parameter on the
  tag DELETE is allowed; say so in the changelog row.

## Findings (Codex r1, verbatim)

- [high] Hydration writes can commit after consent withdrawal (backend/internal/store/hydration.go:75-91)
  The handler checks consent before reading the body. The write transaction checks account existence and takes the hydration sequence lock, while withdrawal uses `lockApply`. If withdrawal commits while a request is uploading its body or waiting to write, the admitted request can still save a drink or preset after withdrawal has succeeded.
  Recommendation: Pass the admitted grant into create and edit transactions. Use the existing `lockGrant` before reserving a sequence so the transaction rejects a revoked or replaced grant. Keep erasure available without consent.
- [high] Account merge silently destroys source hydration history (backend/internal/store/merge.go:114-129)
  The merge plan neither moves nor reports hydration rows. An account with hydration records and no Nutrition access or records passes the existing merge guard. The live merge then erases the source account, cascading through its stickers, drink logs, and sync state. The dry run gives the operator no indication that this history will be lost.
  Recommendation: Refuse merges with source hydration data until a transfer policy exists. Check inside the merge transaction after locking the source account, and surface the blocker in dry runs.
- [medium] A delayed sticker setup retry resurrects an erased preset (backend/internal/store/hydration.go:116-148)
  A revision-zero PUT is both the initial setup request and the command to revive a tombstone. If setup commits but its response is lost, another device can erase the sticker before the first device retries. The retry restores the cleared name and preset and publishes them as live in the change feed.
  Recommendation: Reserve revision zero for initial setup. Require an explicit restore against the current tombstone revision, and make sticker deletes conditional on the revision the caller saw so old delete retries cannot erase a newly restored preset.
- [medium] Database restore can make sync silently skip new changes (backend/internal/store/hydration.go:333-351)
  The documented backup restore can rewind `last_seq` while devices retain valid cursors from before the restore. A device holding cursor 100 after the database returns to sequence 90 receives an empty success with cursor 100, then silently misses new writes and tombstones assigned sequences 91–100. The restore runbook also reapplies account tombstones only, so a drink erased after the backup can return as live.
  Recommendation: Include a sync generation in cursors, rotate it during restore, and return an explicit reset response for stale or ahead-of-head cursors. Reapply post-backup hydration tombstones before reopening traffic.

## How to fix each (binding)

1. **Writes take the admitted grant.** `PutHydrationTag`, `CreateHydrationLog`, `PatchHydrationLog` and the new
   restore take a `grant *model.Consent`. The handler passes the grant the way `cmd/api/recovery.go`'s
   `recoveryGrant` does (nil when write consent is not enforced). `hydrationWrite` calls `lockGrant(ctx, tx, user,
   grant)` **before** the users-row lock and before reserving a sequence (same order as `healthKitTx`: lockApply, then
   rows). `ErrHealthKitConsentChanged` answers exactly what the gate answers (see `recoveryConsentChanged`). Both
   DELETEs pass nil: erasure works without consent and without the flag. Tests: store — a write with a grant revoked
   via the store's consent withdrawal is refused and stores nothing and reserves no sequence; a DELETE still
   succeeds after withdrawal. Handler — the consent-changed answer.
2. **Merges refuse a source with hydration data.** In `mergeUsers`, after the locks (for the live run after
   `lockFromRows`, so in-flight hydration writes, which hold the users row `FOR KEY SHARE`, have finished), check
   `EXISTS` in `hydration_tags`, `hydration_logs` (tombstones count) or `hydration_sync_state` for `from`. If any,
   return a new store error (e.g. `ErrMergeSourceHasHydration`) for **both** the dry run and the live run, before
   anything moves. `cmd/api/merge.go` answers 409 with a plain message in the style of the Nutrition guard
   ("merge is unavailable for the source account while it has hydration records"). Document it where API.md and
   OPERATIONS describe the admin merge. Tests: store — dry run and live run refused for a hydration-only source,
   source rows untouched; handler — 409.
3. **Restore and conditional delete for tags.**
   - `PUT /v1/hydration/tags/{id}` with `revision: 0` only creates. Unknown id → create (201). Live and identical →
     replay (200, unchanged). Live and different → `409 revision_conflict`. **Tombstone → `409` with a new code
     `hydration_tag_deleted`**; nothing changes. A non-zero revision on a tombstone stays `409 revision_conflict`.
     PUT never revives.
   - New `POST /v1/hydration/tags/{id}/restore`, same gates as the other writes (flag, consent, grant), body = the
     tag fields plus `revision` = the tombstone's revision (from the change feed). Tombstone at that revision →
     live again with the body's values, `revision+1`, new `change_seq`, tag cap applies, 200 with the tag. A retry of
     a committed restore (live, `revision == body.revision+1`, identical fields) → 200 replay. Unknown id → 404.
     Anything else → `409 revision_conflict`.
   - `DELETE /v1/hydration/tags/{id}?revision=N` — `revision` required (missing or invalid → 422). Live at N →
     tombstone, 204. Live at another revision → `409 revision_conflict`, nothing changes. Already a tombstone or
     unknown → 204, nothing changes. No flag or consent needed (as today). Log DELETE stays unconditional (logs
     cannot be revived).
   - Update the local smoke if it deletes a tag. Tests: the exact delayed-retry story from the finding (setup
     commits, other device deletes, setup retry → `hydration_tag_deleted` and the feed still shows the tombstone);
     restore at the tombstone revision; stale restore; old delete retry after a restore → 409 and the tag stays live.
4. **Sync generation and reset.**
   - One **global** generation (a restore rotates the whole database, and a per-account value would change for an
     account's first write): a single-row table in 0104 (e.g. `hydration_sync_generation`, a uuid seeded with
     `gen_random_uuid()`, a CHECK that only one row exists, grants and RLS like the other hydration tables, covered
     by whatever checks grants, RLS and deletion coverage).
   - Change-feed cursor version 2: version byte, the 16-byte generation, the 8-byte sequence. Read the generation
     and the account's `last_seq` in the feed's snapshot. A cursor whose generation differs, a version-1 cursor, or a
     sequence above the account's `last_seq` (0 without a row) → `409` with a new code `hydration_sync_reset`. The
     client then drops its server mirror, keeps its unsent writes and reads `/changes` without `since`. An empty or
     malformed cursor keeps today's answers (422 for garbage). The export cursor is a different thing: leave it and
     its version alone.
   - `docs/OPERATIONS.md` → Backups: before the restore, also download the hydration tombstones of tags and logs
     (`user_id`, id, `revision`, `deleted_at`); after the restore and **before traffic reopens**, rotate the generation
     and reapply the tombstones: each one whose row in the copy is live, absent or a tombstone at a lower revision
     becomes a tombstone (values nulled as the DELETE does) at `greatest(copy revision + 1, csv revision)`, with a
     fresh `change_seq` reserved from that account's `hydration_sync_state` (create the row if missing). Put that SQL
     in one file (e.g. `scripts/sql/hydration_restore_tombstones.sql`, working on a temp table the runbook names) and
     have a store test run that exact file. Tests: stale generation → reset; ahead-of-head cursor → reset; the
     restore story from the finding (cursor taken, state rewound, new writes) → reset, not an empty success; the
     reapply SQL turns a revived drink and a revived tag back into tombstones that the feed returns.

## Verify and report

Run and report each: `go -C backend vet ./...`, `go -C backend test ./...` (the store tests need the repo's test
Postgres; say if it was unavailable), `make lint`, `make cloudrun-check`, `make check-api-doc`,
`bash scripts/pkgmap.sh --check` (fix `docs/ARCHITECTURE.md` counts if new test files move them). Return: files
changed; per finding the test names and that each failed before its fix; every existing expectation you changed and
why; the API.md changes; anything you could not do or that needs a redesign (I record those as known residuals).
