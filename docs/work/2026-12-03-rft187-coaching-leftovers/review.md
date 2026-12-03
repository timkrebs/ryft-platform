# #314 — Codex r1 (fix round 1 of 2)

Target: `coach/audit-leftovers` at `7c477e241ea020c835197faed57e5c7a1f31a8f6`. Codex verdict: needs-attention
(4 high, 4 medium). The owner rule for finding 1 (build brief, 2026-12-03): coaching uses `sex` only under a consent
version that names that use; a coaching-specific list, empty until a published version names it.

This session could not reach a Postgres server (env-prefixed commands are refused by the permission gate), so the
PostgreSQL-backed repros ran in CI: the repro files alone on `7c477e2` (a throwaway draft PR), then the fixed head.
Pure repros ran locally against the unfixed code.

## Verified (before fixing)

| # | Sev | Finding | Holds? | Why | Repro (red on 7c477e2) |
|---|-----|---------|--------|-----|------------------------|
| 1 | high | Strain-only consent enables sex-based coaching | holds | `readN2RHistoryFor` passed `model.NamesSexInStrain` to `loadCoaching`; the Strain list's naming (HR weighting, rated load) would switch on sex for resting energy, workout physiology and availability | `TestCoachingNeverConsultsTheStrainSexList` (store, source check, compiles on 7c477e2); 7c477e2's own `TestCoachingProfileSexRequiresNamingConsent` shows a gate naming the grant yields male coaching |
| 6 | medium | Partial overlap merges workouts with distinct session IDs | holds | `Reconcile` unions groups on any same-sport overlap that leaves a fragment; `joinSessions` lost its SessionID check | local: `two Train sessions share group [1 1]`; budget gave one window/35 g instead of two windows/371 g; `joinSessions` merged three pieces. `TestReconcileKeepsDifferentTrainSessionsInSeparateGroups`, `TestOverlappingTrainSessionsKeepTheirRefuelWindows`, `TestJoinSessionsKeepsDifferentTrainSessionsApart` (all compile on 7c477e2) |
| 7 | medium | Measured zero from a sampled HR curve is lost | holds | scoring writes 0 both for a sampled zero and for no HR at all; the store's `avg_hr>0` rule cannot tell them apart | needs the new column / `workoutLoadMeasured`: red on 7c477e2 is "undefined"; `TestCoachingMeasuredZeroFollowsScoringProvenance` (PG), `TestWorkoutLoadMeasuredProvenance` |
| 8 | medium | Old sex-based TDEE seeds new forecasts | holds | `latestFrozenTDEE` / `readEarlierFrozenTDEE` ignore `model_version` | local: `1.1.0 … seed 3400, want 0` (plus 1.0.0, unversioned, older-row cases). `TestFrozenTDEEFromAnOlderModelDoesNotSeed` (pure, compiles on 7c477e2); `TestCoachingOlderModelTDEEFallsBackToThePrior` (PG) |

| 2 | high | Live calibration carries forward legacy learning | holds | tuning starts from the persisted half-life (`max(base, p.Calibrated)`) and only raises; live refresh kept 1.1.0 snapshots | `TestR1KeptHalfLifeOnlyForVerifiedVersions` (pure, local red: `kept 7.5, want 0`), `TestR1LiveRefreshIgnoresLegacyCalibration`, `TestR1LiveRefreshDropsUnverifiedSnapshot` (PG) |
| 3 | high | One after-midnight coffee supplies two nights | holds | the coffee was appended to the earlier night's `CaffeineMeals` and stayed in the next date's `Meals` | local red: `the coffee counts for nights [2026-11-19 2026-11-20]`; `next night: exposure <nil>` for the unknown item. `TestR1AfterMidnightCoffeeSuppliesOneNight`, `TestR1UnknownCaffeineItemDisqualifiesOneNight` (pure), `TestR1AfterMidnightCoffeePersistsOnce` (PG) |
| 4 | high | Rebuild can commit a partial reset and report success | holds | the rebuild never took `lockApply` (which GrantConsent/RevokeConsent take); a consent loss in a rebuild night returned `(false, nil)` | `TestR1RecomputeWaitsForAccountApplyLock`, `TestR1GrantWaitsForRebuild`, `TestR1RebuildNightWithoutConsentFails` (PG) |
| 5 | medium | Skipped midnight stamps the previous night's evidence | holds | wake parsed at local midnight; intake derived from the instant (Santiago 2026-09-06 → 5 Sep 23:00) | local red: `prior meals 0`, `omega history []`, `expected bedtime 2026-09-05 23:00 -04`. `TestR1SkippedMidnightKeepsDateKeys` (pure), `TestR1SkippedMidnightPersistsTheRightPair`, `TestR1SkippedMidnightMealLoggedInAnotherZone` (PG) |

Repro run on `7c477e2` (repro files only): pure ones run locally, all red as above; the PG ones in CI on the throwaway
draft PR #318: CI run 47089120081 (`test` job) failed exactly on every repro listed above, PG ones included
(`TestR1LiveRefreshIgnoresLegacyCalibration`, `TestR1AfterMidnightCoffeePersistsOnce`,
`TestR1RecomputeWaitsForAccountApplyLock` "0 sessions wait on a lock, want 1", `TestR1GrantWaitsForRebuild`,
`TestR1RebuildNightWithoutConsentFails`, both Santiago tests, `TestCoachingOlderModelTDEEFallsBackToThePrior`
"a 1.1.0 row of 3400 gave base 3400"). All eight findings hold; none was dismissed. #318 is closed unmerged.

## Fixes

- **1.** `model.NamesSexInCoaching` (own list, empty) wired via `store.coachingNamesSex`; owner test
  `TestCoachingStrainOnlyConsentStaysSexNeutral` (PG, through `CoachingBriefing`); `TestSexInCoachingPoliciesNameProfileBody`.
- **6.** `Reconcile` still trims overlaps but never unions groups carrying different Train session IDs (tracked per
  group, so an unlinked recording cannot bridge two); `joinSessions` rechecks (`sameTrainSession`). D345 still 105 g.
- **7.** `workouts.strain_measured` (0096), written by scoring with the strain (`workoutLoadMeasured`: sampled interval,
  average HR > 0, or a Train muscular load). Coaching: `strain IS NOT NULL AND coalesce(strain_measured, avg_hr>0)`.
  Ingest never writes `strain`, so nothing to reset there.
- **8.** `seedingModelVersions = {"1.2.0"}`: only those frozen rows seed; frozen plans are still served as shown.
- **2.** `calibration_version` (0096) stamped by `tuneN2R`; `readN2RProfile` honours the half-life and watermark only
  when the stamp is verified; `keptN2RHalfLife` keeps verified (1.2.0) snapshots only.
- **3.** Each night's caffeine window is `(previous bedtime, bedtime]` by instant (measured, else expected; unknown →
  start of the intake date); subtotal and completeness use the same slice.
- **4.** `RecomputeN2RNights` takes `lockApply` first; in a rebuild a lost consent/profile is `errN2RRebuildLost`
  (whole account rolls back, the job counts it failed).
- **5.** Wake and intake are civil dates (`civilDay`, `addCivilDays`, `expectedBedtimeOn`).

## Internal review of the fix commit 3f845a1 (code-reviewer, security-privacy-reviewer, sre)

No blockers.

| # | From | Finding | Disposition |
|---|------|---------|-------------|
| R1 | code, sre | An old pod still running during the rollout can overwrite a row a new pod stamped `1.2.0`; the stale stamp then vouches for legacy learning | fix: `calibration_verified_through` (0096) must equal `last_calibrated_day`; old code moving the watermark breaks the match. The recompute after the rollout also clears it |
| R2 | code | F5 only partly fixed: `loadCoaching` derives `firstKey/lastKey` from instants, so the Santiago night waking 09-07 loses its coaching plan | fix: civil keys into `loadCoaching`, test for the 09-07 night |
| R3 | all | D375 missing, D357 now wrong, SCORING/OPERATIONS stale (the runbook says a learned half-life stays until the job) | fix (lead) |
| R4 | sec, sre | The rebuild holds `lockApply` per account up to the 2-min job timeout: a sync or consent change for that account waits | accepted: per-account hold is seconds in practice; runbook says off-peak; documented in D375 |
| R5 | sec | Pre-1.2.0 frozen plans (possibly sex-shaped) are still served and set the N2R energy target in a rewrite | accepted: Codex's own recommendation keeps served history as served; `coach.enabled` is on for nobody, so no such plans exist for users. D375 |
| R6 | sec | `workouts.strain` is Strain-sex-weighted once the Strain list names a version, and N2R refuel tiers read it | follow-up, not now: the Strain list is empty; D375 Open requires a decision before any Strain-sex version ships |
| R7 | sec (nit) | `train.go` resets `strain` but not `strain_measured` | fix |
| R8 | code (nit) | Projected nights use the expected bedtime above, the measured one below: a meal can count for two projections or none | accepted (projections only; stored nights consistent) |
| R9 | code (nit) | A duplicate copy can hand a second Train session to a group; `joinSessions` catches it | accepted |
| R10 | sec (nit) | N2R's alcohol dose rule reads its own profile sex ungated | out of scope (D357 keeps N2R dose rules separate); noted for the privacy text |

# #314 — Codex r2 (the last round)

Target: `coach/audit-leftovers` at `f9a5f434683ad12343d71d2213fc8bca879642bf`. Codex verdict: needs-attention (2 high,
5 medium). Brief: close the five that do not need a rollback; the two rollback-only ones go to the PR body under
"Known, rollback only" and the architect files the follow-up.

## Verified (before fixing)

| # | Sev | Finding | Holds? | Why | Repro (red on f9a5f43) |
|---|-----|---------|--------|-----|------------------------|
| r2-1 | high | A late bedtime correction puts one coffee in two verified nights | holds | the windows share a boundary (the earlier night's bedtime), but only the rewritten side follows a bedtime measured later; `n2r_due` reaches only today-1..today, so the earlier night keeps its exposure | `TestR2LateBedtimeLeavesOneVerifiedExposure` (PG: the 19th saved with the expected 01:30, a 00:30 bedtime backfilled, the live tick on the 22nd) |
| r2-2 | medium | N2R without coaching discards measured zero strain | holds | `queryWorkouts` (the read of `listWorkoutsBetween`) never scans `strain_measured`; a sampled zero without `avg_hr` reads as unknown (weight 0.5) | `TestR2N2ROnlyMeasuredZeroWalkIsLow` (PG: moderate/350 g instead of low/245 g) |
| r2-3 | medium | Near-coincident Train sessions collapse in the duplicate heuristic | holds | the heuristic (start within 5 min, length within 10 %) has no session check; 08:00–09:00 and 08:04–09:04 are one recording | local red: `map[<first>:1], want both ids in their own groups`. `TestReconcileNearCoincidentTrainSessionsKeepBothIDs` |
| r2-4 | medium | Coaching evaluation skips a civil date after a skipped midnight | holds | `parseN2RDay(key).AddDate(0,0,-1)` for 2026-09-07 in America/Santiago is 5 Sep 23:00, so yesterday is the 5th and the 6th's frozen plan is never evaluated | `TestR2CoachingEvaluationAfterSkippedMidnight` (PG) |
| r2-5 | medium | The meal query drops caffeine inside the bedtime window across zones | holds | `local_date BETWEEN from AND to+1` cuts a Honolulu 00:45 coffee logged in Pacific/Kiritimati (dated two days after the intake date) before the instant filter | `TestR2CaffeineLoggedInAZoneAheadCounts` (PG) |
| r2-6 | high | Rollback rebuild revalidates an unverified half-life | rollback only | not now (brief) | — |
| r2-7 | medium | Legacy scoring writes leave stale measured-strain provenance | rollback only | not now (brief) | — |

This session cannot reach a Postgres server (the permission gate refuses `initdb`/`pg_ctl`). The PG repros ran in CI
on the throwaway draft PR #319: the repro files alone on f9a5f43. CI run 47097894214 (`test` and `pooler`) failed
exactly on the five: r2-1 both nights verified, r2-2 "tier moderate, carb target 350", r2-4 "evaluated days []",
r2-5 "bed <nil>, exposure <nil>", r2-3 one group. The setup checks inside them passed. All five hold; none
dismissed. #319 is closed unmerged.

## Fixes

- **r2-1.** The saved breakdown records the night's window floor (`caffeine_window_from`; readers parse
  `model.N2RScore` and drop it). Every night write that has a bedtime checks both neighbours before tuning and
  clears the verified exposure of one that disagrees on the shared boundary (score kept). No recompute cascade.
- **r2-2.** `queryWorkouts` scans `StrainKnown` = `strain IS NOT NULL AND coalesce(strain_measured, avg_hr>0)`, the
  coaching rule.
- **r2-3.** Different Train session ids skip the duplicate heuristic and go to the overlap trimming (shared time once,
  separate groups). D345's 105 g unchanged.
- **r2-4.** `captureCoachingDay`/`writeCoachingEvaluation` take the civil key; neighbours via `addCivilDays`, the
  sleep-stage window via `localday.DayStartIn`.
- **r2-5.** `n2rMeals` takes meals dated after the range when consumed by the last bedtime (bounded at to+2).

## Internal review of the fix diff (code-reviewer)

| # | Finding | Disposition |
|---|---------|-------------|
| CR1 | should-fix: a night without any bedtime (no expected bedtime, watch not worn) compared NULL with the previous night's saved bedtime and cleared its exposure on every pass; once that night leaves `n2r_due` the pair is lost | fix: the neighbour check runs only when this night has a bedtime (no window, nothing to double-count); `TestR2NightWithoutBedtimeKeepsPreviousExposure`, plus the later-side test `TestR2EarlierBedtimeChangeClearsLaterExposure` |
| CR2 | nit: rows written before this change have no floor, so the first refresh of today-1 after the deploy clears today's exposure until today refreshes | accepted: no 1.2.0 rows exist in production (main is 1.1.0), and the owner's `n2r-recompute` re-derives every night |
| CR3 | nit: the later-dated meal branch had no upper date bound | fix: `local_date <= to+2` (bedtime before noon next day, zones at most 26 h apart) |
