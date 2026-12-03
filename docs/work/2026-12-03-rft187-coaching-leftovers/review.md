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

## Fixes

- **1.** `model.NamesSexInCoaching` (own list, empty) wired via `store.coachingNamesSex`; owner test
  `TestCoachingStrainOnlyConsentStaysSexNeutral` (PG, through `CoachingBriefing`); `TestSexInCoachingPoliciesNameProfileBody`.
- **6.** `Reconcile` still trims overlaps but never unions groups carrying different Train session IDs (tracked per
  group, so an unlinked recording cannot bridge two); `joinSessions` rechecks (`sameTrainSession`). D345 still 105 g.
- **7.** `workouts.strain_measured` (0096), written by scoring with the strain (`workoutLoadMeasured`: sampled interval,
  average HR > 0, or a Train muscular load). Coaching: `strain IS NOT NULL AND coalesce(strain_measured, avg_hr>0)`.
  Ingest never writes `strain`, so nothing to reset there.
- **8.** `seedingModelVersions = {"1.2.0"}`: only those frozen rows seed; frozen plans are still served as shown.
