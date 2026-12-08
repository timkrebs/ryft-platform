# RFT-216 review (commit 72f24697)

## code-reviewer

- **Blocker 1.** `cmd/ingest/workout_fold_test.go:237-238` `TestFoldKeepsTheMostRecentlyUploaded` re-sends folded x
  and expects it stored; with D425 it is skipped. Fix the expectation (z stays, `ignored.workouts.duplicate` = 1),
  the comment, and mark D146's "Accepted risk, ties" bullet superseded by D425. → **fix**
- **Should 2.** A folded id stays blocked after its kept workout is deleted (two copies Health holds at once, the
  kept one deleted). → **keep D425's rule** (a stale replay must never return); API.md and D425 say a folded id
  never returns.
- **Should 3.** "fold account failed" carries no reason. → **fix**: an identifier-free class (SQLSTATE, timeout,
  canceled, login refused).
- Nit 4. `db/roles_test.go` lacks `workout_folds` grants. → **fix**
- Nit 5. Rollback window: an old image can re-insert a folded id; the skip query should ignore a fold row whose id is
  live in `workouts`. → **fix**
- Nit 6. `extra_copies` is approximate for chains. → **fix** (OPERATIONS wording)

## security-privacy-reviewer

Nothing blocks.
- **Should 1.** Same as code-reviewer 3 (also the `db.Open` discard logger and "could not open"). → **fix**
- **Should 2.** `-user` on Cloud Run puts an account id in the job args/audit log next to per-day lines. → **fix**:
  runbook says `-user` is local only; no per-day lines when `CLOUD_RUN_JOB` is set.
- Nit: PWV read from the checkout (same as the other runbooks) → leave.
- Nit: ingest SELECT could be column-level → leave (table holds ids only).
- Nit: "skipped without consent" overcounts a withdraw-and-regrant during the run → leave, documented.
- Nit: retention for the account's lifetime; Art. 15 on-request answer must be able to include the rows → **fix**
  (D425 wording).

## Re-verify

After the fixes: narrow read-only re-review of the changed lines.
