# RFT-216: one activity is stored and listed once

Branch `ingest/one-activity-once`, worktree `.claude/worktrees/duplicate-activities`, from origin/main `10e8dff7`.
Numbers from the head architect (2026-12-08): migration **0108**, decisions **D425–D427** in order. No scoring
version unless strain moves (it does not, see below).

## What the code says (lead's reading before any test)

- Ingest already folds same-source copies (D146, #82, on main since 2026-11-04): same source, same activity,
  |Δstart| and |Δend| ≤ 120 s, overlap ≥ 50 %. The fold runs **only in the request's scope**: its sources, its
  starts ±1 day (`cmd/ingest/fold.go: foldRequest`). Copies already stored are touched only when a later request
  carries a workout of that source within a day of them.
- The one-off for stored copies, `ingest fold-workouts`, has **had no runner since the move to GCP** (OPERATIONS
  → merge section: "there is no Cloud Run runner for `ingest fold-workouts`", STATUS: "Open, no GCP successor yet
  (D246)"). So the copies stored before the fold (the reporter's 2026-10-20 run: 7 ids, one source, one activity,
  the same start and end, each with the full distance: 7 × ~9 km = "63.3 km") were never removed.
- The fold keeps the copy with the newest `created_at`. A redelivered or stale page that re-sends a folded id
  re-inserts it with a fresh `created_at`, so it wins and the copy Health still has is deleted: the kept id flips
  on a redelivery (D100 violated in identity: strain, a session and a rating move to another id).
- Different sources: hidden at scoring (D147), shown until the day is scored. Parts (laps, pauses written as
  back-to-back workouts) are not folded by design (D146 amendment, the six 45-s intervals).
- Day strain is the day's de-duplicated heart rate plus a session's muscular load once, so copies do **not** count
  into the day's strain. They do count into `details.workouts`, the listed distance sum, and the training load's
  average-HR fallback for a workout no score row lists (D321) when the copies have no heart-rate samples.

## Tickets (Codex drafts, lead verifies)

| # | Ticket | Acceptance |
| --- | --- | --- |
| T1 | Reproduce each candidate with synthetic data (Postgres tests through ingest's handler/store and the day read) | (a) 7 same-source copies stored before the fold, then a sync of another day: `GET /v1/days/{day}` lists 7 on main, 1 after the job. (b) the same workout re-sent under 7 new ids in 7 syncs: 1 listed. (c) two sources: 1 listed after scoring, `also_recorded_by`. (d) back-to-back parts: stay separate. The PR states which reproduces. |
| T2 | Folded ids are remembered (migration 0108 `workout_folds`): a re-upload of a folded id is not stored again, counted in `ignored.workouts.duplicate` | Redelivered sync after a fold: same kept id, same rows, no new day queued for the folded id; both orders (old copy late, new copy late) keep the copy Health has. Grants for ingest; deleted with the account; merge moves or drops them; delete/merge coverage tests green. |
| T3 | `ingest fold-workouts` runnable as a one-off Cloud Run job, counts-only output | Works with `CLOUD_RUN_JOB` set and only the runbook's env (config test). Summary: accounts, days, groups, workouts; no account or workout id in output or logs. Rerun folds nothing, queues nothing, emits nothing. A sync during the job waits on the apply lock; the end state is one copy. |
| T4 | Owner's read-only diagnostic SQL (`scripts/sql/workout_copies_counts.sql`), counts only, by shape | Tested against seeded synthetic rows; classifies same-source-in-rule (before/after the fold landed), same-source outside 120 s, same-source other activity, cross-source not hidden, back-to-back parts. |
| T5 | Docs | API.md (Duplicate workouts: folded id re-sent is ignored as `duplicate`; changelog), SCORING.md (strain unaffected, training-load fallback note), OPERATIONS (job runbook, the SQL), DECISIONS D425 (cause + remembered folds), D426 (the job and counts-only output), STATUS. |

## Review classes

- 2 stale state: tested (T2, both orders; a late copy after the first was scored).
- 4 once only: tested (the one-off's rerun and a redelivered sync queue and emit nothing; one visible, stable id per
  activity, which a per-activity push (#232, draft) keys on). No per-workout push on main.
- 6 failure paths: tested (a sync during the one-off; a failed account rolls back whole; rerun is idempotent).

## Risks and rollback

- Fold deletes rows (cannot be undone): the job runs `-dry-run` first; the rule is unchanged (D146).
- Migration 0108 is additive (a new table); rollback = re-pin the old images, the table stays unread.
- `#345` edits STATUS.md and DECISIONS.md and merges first: rebase before push if it has.

## Needs the owner

1. Before: the read-only SQL in the Supabase SQL editor (counts only) → paste the counts back.
2. After merge and the green deploy: the `fold-workouts` job (dry-run, then `-all`), OPERATIONS → runbook.
