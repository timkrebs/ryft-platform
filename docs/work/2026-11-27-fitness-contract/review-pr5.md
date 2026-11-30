# Review: PR 5 (`feat/fitness-tiles`, D311)

One code-reviewer pass, 2026-11-27, on the uncommitted diff over `feat/sync-fitness-types`. No blockers.

## Should-fix (all applied)

1. **No plausibility bounds on VO₂ max and heart-rate recovery.** D307 says the readers (PRs 4 and 5) filter
   implausible values. A source posting `vo2max` 0 or a 900 bpm recovery would show and feed the 7-day change for
   30 days. **Applied:** VO₂ max is accepted from 10 to 100 ml/kg/min and recovery from 1 to 120 bpm. Both are
   pure constants, pinned in tests and SCORING.md.
2. **The model changelog announced recovery and VO₂ max.** These are on-read readings, not model outputs, and
   `hrr_bpm` is `null` for everyone until the privacy update. **Applied:** the 2026.11.2 entry covers active
   time only.
3. **VO₂ max mixed sources in the 7-day change.** **Applied:** the earlier value comes from the latest
   reading's source. The tile shows the newest reading from any source (D311).

## Nits

- 0071's (now 0077) inline `CHECK` scans under the lock. Fine at today's size (the comment says so). Not changed.
- The change is computed from the raw readings, so the two rounded values can differ from the shown change by
  0.1. Documented in D311 and SCORING.md.
- STATUS.md did not give the rescore command. **Applied.**
- `days.go` reads VO₂ max from −37 days where −36 is enough. Harmless, not changed.

## Checked and sound (reviewer)

The windows and the DST handling are correct. Every query is scoped to the user, and the test plants another
user's readings. The PR 3 storage guard is not bypassed. `active_min` is not a history input. The Strain
refactor keeps the same behaviour. No values are logged. The placeholder is `null`. The gaps at migrations 0068
and 0070 are safe. The goldens add only `active_min` and the model version, and a spot-check against the zones
and workouts holds. CI's `TestGoldenScores` against Postgres is still the real check.

## Codex round 1

Five findings (7–11), triaged by the head-architect, 2026-11-30. Each was first reproduced by a test committed on
its own ("tests: Codex round 1 on #271 (expected red)"). The pure tests are red locally; the Postgres-backed ones
skip here (no `RYFT_TEST_POSTGRES_URL`), so CI is their first run.

| # | Finding | Red test(s) | Outcome |
| --- | --- | --- | --- |
| 7 | [high] The day routes derive `vo2max_delta_7d`, `hrr_bpm`, `active_min` without a grant that covers them | `TestDaysFitnessTilesNeedACoveringGrant` (Postgres) | fixed |
| 8 | [medium] Active time takes only the workouts that start on the day; a move or delete doesn't requeue the dates left | `TestEngineActiveMinutesClipAWorkoutAcrossMidnight`, `TestWorkoutMoveQueuesTheOldDates`, `TestWorkoutDeletionQueuesItsEndDate` (Postgres), `TestTouchedDaysIncludeAWorkoutsEndDate` (pure, red) | fixed |
| 9 | [medium] A stale `active_min` survives under an older `model_version` after a rollback | `TestDaysActiveMinNeedsItsModel` (Postgres), `TestModelAtLeast` (pure guard, added with the fix) | fixed |
| 10 | [medium] The VO₂ change compares the same source's reading, not the value shown 7 days earlier | `TestVO2MaxDeltaAgainstPublishedValue` (pure, red) | fixed |
| 11 | [medium] A 0 bpm recovery is dropped although ingest stores 0–120 | `TestHRRMeanCountsZero` (pure, red) | fixed |

**The fixes** (D311 amended; SCORING.md → Fitness tiles; API.md changelog 2026-11-30):

- **7.** `withFitnessTiles` serves the three only while `userOf(r).Consent` is to a version
  `h.profilePolicy()` (`model.NamesProfileBody`) covers, whatever `CONSENT_ENFORCE` says; otherwise they are
  `null` and the recovery query is skipped. `vo2max` stays. Smoke: no assertion on the three; the local stack
  consents to 2026-11-28, so `make smoke` sees them as before. The production smoke account consents to the
  serving `PRIVACY_POLICY_VERSION`; it asserts none of them either.
- **8.** The pass adds the visible workouts that started up to 36 h (`dupLongest`) before midnight and run
  past it (`VisibleWorkoutsBetween`), clipped by `ActiveMinutes`. Ingest queues a workout's end date
  (`touchedDays`, `deleteWorkouts` `RETURNING end_at`, the fold's dropped copies). A move under the same id:
  `movedWorkoutDays` reads the stored times under the apply lock before the upsert; the write transaction
  queues the old dates and writes their ingested event (`store.Moved`), and the response lists them. So a
  failed apply plus an identical re-send cannot lose them. Accepted edge: a workout over 36 h that started
  before the lookback is not counted on its later dates.
- **9.** `active_min` is served only from rows with `model_version` ≥ `scoring.ActiveMinModel` (2026.11.2),
  compared numerically (`ModelAtLeast`; an unparsable version never qualifies).
- **10.** The change is shown(day) − shown(day − 7), both rounded as shown, any source; the "a reading in the
  last 7 days" condition stays. `TestVO2MaxOn`'s same-source cases now expect the shown difference.
- **11.** `hrrMin` is 0. `TestHRRMean`'s 0 bpm readings now count.

**Numbers.** No shipped number moves (2026.11.2 is this PR's model), so no version bump. Of the goldens only
user-c's 2026-10-19 `active_min` can move (the 17-hour Garmin hike runs to 00:50; its tail copy is hidden, so
before, only heart rate counted after midnight). user-b's walk across midnight is counted already by its
visible Garmin row on day 13, and user-d's run is covered after midnight by its own minute heart rate.
