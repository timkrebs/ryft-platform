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
