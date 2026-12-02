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

## Verify pass on the round-1 fixes (2026-11-30)

A read-only verify pass over b81035d..1f9e150. No blockers. Decided by the head-architect, 2026-11-30.

| # | Finding | Source | Severity | Decision | Outcome |
| --- | --- | --- | --- | --- | --- |
| P1 | Scoring stores `active_min` whatever the consent; the 2026-11-26 policy does not name active time, 2026-11-28 does | verify pass | should-fix (privacy) | Gate it in scoring: compute and store only under a current consent in `model.NamesProfileBody` (whatever `CONSENT_ENFORCE` says), else `NULL`. No lock recheck at persist; the residual goes into D311 | done: `activeGranted` (own file `scoring/active_time.go`, beside #270's `restingGrant`), passed into `strain`; no grant, no active-time read. `TestActiveGranted` (pure), `TestEngineActiveTimeNeedsANamingConsent` (Postgres: 2026-11-28 → 30, 2026-11-26 → NULL, none with enforcement off → NULL, a later 2026-11-26 grant clears it). The two existing active-time engine tests now grant 2026-11-28. Residuals in D311. Changelog 2026.11.2 text and SCORING.md say it |
| P2 | `vo2max` is served under any consent | verify pass | privacy | Keep: every policy lists VO₂ max as collected data and the tile shows a stored reading as recorded; only its 7-day change is new in 2026-11-28 and is gated. Reason into D311, no code | done (D311) |
| C1 | `TestWorkoutMoveQueuesTheOldDates` lacks the case "write commits, apply fails, identical re-send" | verify pass | test gap | Add it, with an old end ≠ start + 24 h so the end-date add is checked | done: subtest with a 23:00 → 00:30 two days later workout; a sample deletion fails the apply only; after the 503 the three old dates are pending and in an ingested event; after the re-send they still are |
| C2 | Moved dates are queued and announced twice (write tx, then `reqDays` → Apply) | verify pass | low | Leave them out of `Apply.Days` if small and safe, else note in D311 as harmless (D100) | done: out of `Apply.Days`, merged into the response's days only; the outbox flushes when either has days. Existing assertions on the response hold |
| C3 | The cross-midnight lookback is 36 h (`dupLongest`) | verify pass | low | Widen to 48 h and state the remaining edge exactly in D311 | done: `activeLookback` = `dupMargin` + `dupLongest` (48 h), pinned in `TestActiveGranted`; edge in D311 and SCORING.md |
| C4 | The comment at `store/healthkit_sync.go:150` misstates the order | verify pass | nit | Fix: `upsertWorkouts` sorts by start, id | done (comment only; why comparing the last copy is harmless) |
| C5 | API.md Rescoring does not say which dates a moved workout and a workout's end queue | verify pass | doc | One line in Rescoring and in the 2026-11-30 changelog entry (additive) | done |
| C6 | No test that the recovery samples are not read without a covering consent | verify pass | test gap | A store spy or equivalent | done: `TestDaysRecoverySamplesAreNotReadWithoutACoveringGrant`, a pgx query tracer on the handler's own pool, both routes, three consents |

**Goldens.** The golden users consented to the placeholder `golden`, which names nothing, so P1 would have
nulled every `active_min` in the files. They now consent to 2026-11-28 (`goldenPolicy`); no stored value moves,
and the files are not regenerated (the 48 h lookback adds no workout: the longest is the 17.5 h hike). CI's
`TestGoldenScores` is the check. The Postgres-backed tests above were desk-checked; CI is their first run.

## Codex round 2 at `fcb865f` (2026-11-30)

Five medium findings from Codex (review in the RYFT root, `docs/work/2026-11-29-codex-reviews/271-fcb865f.md`), each
verified in code first; fixes per the head-architect's brief. Architect's rule (D311): whatever is persisted is
rechecked under the consent lock at write time; a read-only computation admitted before the withdrawal may finish.

| # | Finding | Decision | Outcome |
| --- | --- | --- | --- |
| 1 | VO₂ tile served under any consent | Fix, conservative (overrules P2) | `vo2max` + delta gated with the others; no VO₂ read without a covering grant |
| 2 | VO₂ delta against an unscored day − 7 | Fix | `VO2MaxOn(…, weekAgoScored)`; one `ScoredDaysAfter` read |
| 3 | Workout covering a whole 23 h DST day not queued | Fix | `model.LocalDatesOverlapping` on insert, delete, move, fold |
| 4 | Train edit across midnight queues start dates only | Fix | `rescoreDays` queues both intervals' overlapped dates |
| 5 | `active_min` written after withdrawal | Fix | `ScoreRow.ActiveGrant`, recheck under `lockApply` (`activeUnderGrant`) |

**Code review of the integrated diff (read-only).**

| Severity | Finding | Outcome |
| --- | --- | --- |
| blocker | `cmd/api/days_test.go` seeds `ActiveMin` through `UpsertDailyScore` without a real grant row / `ActiveGrant`: under fix 5 the column is NULL, so `TestDaysFitnessTiles` and the covered cases of `TestDaysFitnessTilesNeedACoveringGrant` fail in CI; `TestDaysActiveMinNeedsItsModel` passes vacuously | done: real grant rows (`grantConsentTo`), `ActiveGrant` on every seeded row, a real withdrawal and a real 2026-11-26 grant in the table tests; re-checked by the lead |
| should-fix | 400-date cap in `LocalDatesOverlapping` far above the 48 h counting horizon; a malformed months-long workout queues up to 400 rescores per touch | done: `model.MaxOverlapSpan` = 48 h, pinned to `activeLookback` (`TestActiveLookbackIsTheRescoreHorizon`): the start date, the dates whose midnight is ≤ start + 48 h, and the end date |
| nit | `fitnessDay` doc says "stored active time" | done with the blocker |
| nit | Every scoring write with a value now waits on `lockApply` (no deadlock: lock order checked) | accepted, latency only |

Open (D311, STATUS): completion (`session.completed`) and `ImportSession` queue only the start date.
The Postgres-backed tests (store, the day-route handlers) were not run locally (no Postgres in the session); CI is
their first run.
