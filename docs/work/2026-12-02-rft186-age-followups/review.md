# RFT-186 review (code-reviewer, 2026-12-02)

Scope: `git diff origin/main` with the item 3 and 7 fixes. No blockers.

## Should fix
1. **API.md `ok` loses "every field"** (6b): a held headline is `ok`/`preliminary` with `window: null`. → Say
   explicitly that a non-locked status with `window: null` is a held headline; the iOS lead acknowledges it (owner list).
   **Done:** API.md row and paragraph; Swift comment.
2. **changelog.json summary undersells** the change: daily `rhr`, `recovery`, `readiness` move for accounts with zero
   resting-HR readings; zero-only heart-rate days get no strain minutes. `affects` (14 metrics) is right because a
   skipped-midnight date moves every metric. **Done:** both summaries reworded.
3. **`lastRestingHR` ties** (compute.go): two positive resting-HR samples at one instant pick by row order, so a rescore
   can flip 58/61 and cascade. **Done:** at the latest instant with a positive reading, the highest wins; test.

## Nits
4. `strength_day.go:76`, `fitness_tiles.go` still step local midnights with `AddDate` (an hour off around a skipped
   midnight). **Done** where in `scoring` (see the commit); otherwise left.
5. `GET /v1/workouts/{id}` serves the collapsed `hr[]` (and derived avg/max when null). **Done:** API changelog says so.
6. `workoutdup.CrossSourceDuplicates` still counts ≥ 2 samples as coverage (zeros, same instant). Left: a duplicate
   mark, not a RYFT Age input; noted in D351.
7. `ryft_age_test.go` future-model value moved to `2026.12.3`. Left: the test checks that a later model is admitted.
8. `DeleteCheckin` now waits for `lockApply` behind a long `ApplySync`. Accepted (latency only).

## Checked sound (reviewer)
Lock order (lockApply before lockCheckin everywhere; no reverse), `age_rev` bump on every real delete, grants, the
compute_steps day bounds, `ComputeRangeChunk`, the three Postgres tests fail on origin/main by desk-check, staged sleep
nights unchanged, goldens move by `model_version` only.
