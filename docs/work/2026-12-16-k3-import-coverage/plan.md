# K3 — `import_coverage` on GET /v1/me/sync (D438)

Beta launch package K3 (RFT-231), scope row 1 (first run to first value). Owner's D4: first to cut if time runs short.

## Ticket
Add `import_coverage` to `GET /v1/me/sync`, additively: `from`, `to`, `sleep_nights`, `workouts`,
`heart_rate_days`, `complete`; `null` before the first upload.

## Definitions (D438)
- Window: the 400 local days ending today, the window `POST /v1/sync` accepts and the privacy text discloses.
- `sleep_nights`: wake days whose `daily_scores` row has a night (`sleep_actual_min > 0`), so a nap is not a night.
- `workouts`: `workouts` rows with `duplicate_of IS NULL`. Folded copies and HealthKit deletions are already gone (0108).
- `heart_rate_days`: local days with at least one `heart_rate` sample of 25–250 bpm.
- `complete`: `pending_days` is empty, no source is `pending`, and the consent gate does not block scoring.

## Acceptance
- The counts match `diagnostic.sql`, a brute-force query, on a seeded 400-day account (DB test).
- `null` before the first upload; zeros with `from`/`to` `null` after an upload with nothing countable.
- `complete` is `false` while a day is unscored and `true` once it is scored.
- `docs/API.md`: the field, a subsection, examples and a changelog row on top. K1's and K2's rows are kept.
- Cost: one statement. It reads at most 400 `daily_scores` rows and 400 days of workouts through an index, and
  makes at most 400 index probes for heart rate. There is no full sample scan.

## Owners and order
Codex writes. The lead verifies and runs the gate (lint, vet, test, cloudrun-check, smoke), opens the PR and
watches CI. One scoped Codex review, then a second review on the fix only.

## Risks and rollback
- The query cost on large accounts: the skip-scan bounds it, and the answer is cached for 10 s.
- Rollback: revert the PR. There is no migration, and an older server omits the key (the app decodes it as optional).

## Needs the user
Nothing beyond merging. The merge deploys `api` through `deploy.yml`. There is no migration and no flag.
