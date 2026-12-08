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

## Codex r1 (head b8b70c58), fix round 1

Direction from the head architect: all five fixed as Codex recommends; nothing may delete a workout unless it is
certainly a copy.

1. **[high] The fold can delete distinct workouts** (`store/fold.go`): 120 s, no distance, connected components
   bridge back-to-back workouts. → **fix**: destructive folds only on the rewrite fingerprint, every pair; ambiguous
   components stay and are counted (D427).
2. **[high] A stale upload can suppress the current id** (`store/healthkit_sync.go`): replacement page deletes A,
   a replay of A wins the next fold. → **fix**: explicit workout deletions persisted under the lock and consulted
   before an upsert.
3. **[high] The job can fold between sync's write and apply** (`cmd/ingest/main.go`). → **fix**: workout upserts,
   deletions and the fold in one locked transaction, deletions before the fold.
4. **[medium] RPE stranded on a hidden workout after a rescore** (`store/fold.go`, `store/train.go`). → **fix**:
   the previous session carrier resolves through the fold mapping.
5. **[medium] The job reads tombstoned accounts** (`cmd/ingest/fold.go`). → **fix**: excluded at enumeration and
   rechecked under the lock, dry and scoped runs too.

## Codex r2 (head e1f255d7, fix-only review), fix round 2 (last)

Direction from the head architect: fix both.

1. **[high] Sync can deadlock with rescoring** (`store/apply.go`): `SetWorkoutDuplicates` locked rows without the
   account apply lock. → **fixed**: `SetWorkoutDuplicates`, `ApplySessionPass`, `ReleaseSessionWorkouts`, the
   standalone `UpsertWorkouts` and `PutWorkoutRating` take `lockApply` first, then rows by (start_at, id); sync,
   ingest's `ApplyHealthKit`, `FoldWorkouts`, `DeleteUser`, the merge already did. Single-row writers
   (`EnsureSessionWorkout`, `SetWorkoutLoad`) unchanged. No residual 40P01 between a sync and a scoring writer of
   one account, so no retry. Test: `TestSyncWorkoutUpdateAndRescoreShareApplyLock` (deterministic: a trigger
   holds sync after it updated B; scoring must wait on the advisory lock, not on B's row). D426 amended in place.
2. **[medium] RPE stranded without a Train session** (`store/fold.go`). → **fixed**: when `SetWorkoutDuplicates`
   hides a rated workout, an unrated visible primary takes its rating (rating keys only, 0065); a rated primary
   keeps its own. Test: `TestBackfillRatingFollowsVisiblePrimaryWithoutSession/{unrated_primary,rated_primary}`.

Local: no container runtime and no permission to start a native Postgres, so the Postgres tests skip and
`make smoke` cannot reach a stack; CI's `test` and `smoke` jobs are the proof.
