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

# Fix round: architect's Codex review of 30d385a5 (hand-backs, 2026-12-02)
- **F1 (backend-engineer):** `users.age_rebuild_from` (0093). The check-in delete sets it to LEAST(it, the earliest
  erased week) in the same statement as the `age_rev` bump; ReadRyftAge extends `Oldest` to it (clamped to the 52-week
  keep range) and sets `Rebuild`; the save clears it under the revision guard (`AgeWrite.ClearRebuild`). Tests:
  `cmd/api/age_rebuild_test.go` (end to end through getAgeAt, compiles on 30d385a5), `store/ryft_age_rebuild_test.go`
  (marker, stale read refused, clamp, no-marker save). Not run by the agent: no Postgres.
- **F2 (scoring-scientist):** cutoffs = civil date + local clock time (`localClockIn`: the first instant whose clock
  reads at or after it). Fails before: `TestSleepWindowsTileAcrossTransitions`, `TestSkippedMidnightSegmentCountsOnce`
  (Santiago 2026-09-06: nap 70 → 30, 2026-09-07 need 410 → 450). Engine test `TestEngineSkippedMidnightSleep` needs DB.
- **F3 (scoring-scientist):** a workout with its own in-window interval is listed and its row is that curve; any other
  workout's row is the average over its duration minus the time the day curve already credits (≤5 min per interval,
  per local date); zone minutes use the same split. Review case: cardio TRIMP 11.0 → 9.46, acute 11 → 9.5; row 5.15/10
  min → 3.61/7 min. Remaining (stated in D351): no average for the uncovered head/tail of an own-curve workout (D9);
  spans across local midnight credited to neither day's curve.
- **Golden (desk run, not regenerated):** only user-b's 5 average-only rides move (workout trimp/strain/zone minutes:
  the pre-ride reading's 3–4 min were counted twice). No Sleep, Recovery or day Strain change.

## Fix-round review (code-reviewer, 30d385a5..7 commits on top), no blockers
1. API.md :2232/:3059 and the 2026-12-02 changelog row still describe the old average-only workout rule, and the row
   omits DST-day sleep/nap/need, workout strain/zone minutes, heart_zone_minutes and the cardio load.
2. compute_steps.go:356: the partial (uncovered-time) load also becomes the workout's shown `strain`/`zone_minutes`
   (GET /v1/workouts, coaching reads w.Strain); a fully day-covered average-only workout shows 0.0.
3. ryft_age.go:410 + age.go: a save clears `age_rebuild_from` although an unstored week in range was evaluated with an
   unrescored window (inputs read as missing) and not written; after the rescore it never comes back.
4. store/recovery.go:82-83 `wearableNightSQL` (D291's one night rule) still adds elapsed hours in SQL; on DST days it
   now disagrees with scoring's clock-time cutoffs (ends 14:00 CEST on 2026-03-29, 12:00 CET on 2026-10-25).
Nits: the windowed workout sample read is pinned only by an opt-in engine test; overlapping average-only workouts not
marked duplicates are both added by the training load (pre-existing, list under "left").
Outcome (lead's decision, second pass):
- 1: API.md `Workout.trimp` row, the Age erasure sentence and the 2026.12.2 changelog row updated (api-contract-owner);
  the heart-zone text stays right because of 2.
- 2: heart-zone minutes back on D339 (byte-identical to 30d385a5); an average-only workout keeps `strain` and
  `zone_minutes` from the full average, and only `workouts.trimp` (what the training load adds) is the uncredited
  part. Review case: cardio 9.461, row strain 1.3 / trimp 3.606; a fully credited one keeps its strain, trimp 0.
- 3: `ClearRebuild` only when no unstored week in the range waits for a rescore; unit + Postgres test.
- 4: `wearableNightSQL` from clock times; Postgres test on Berlin 2026-03-29 / 10-25 against `scoring.NightWindow`.
- Nits: the windowed read stays pinned by the CI engine test; overlapping average-only workouts → D351 "left".
