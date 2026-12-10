## Frozen coaching estimates record sex use; seeds respect the grant (2026-12-10, D375, D432)

- **PR.** `coaching: frozen estimates say when they used sex; seeds respect the grant (D375, D432)` (branch
  `coaching/sex-adjusted-seeds`; PR C for #363).
- **Done.** This closes the #363 review finding and D375's open item. With 2026-12-17 in force, a coaching capture
  can freeze an expenditure that used the profile sex under the same model version, 1.3.0, as a neutral one.
  - A capture writes `sex_adjusted: true` into `nutrition.daily_energy_states.plan` exactly when the day's
    estimate planned with male or female (`coachingSex`). A re-capture follows its own walk: it neither keeps nor
    inherits the mark. A neutral row omits the key.
  - Both seed lookups pass over a sex-adjusted row unless the computation itself uses the sex. These are the window's
    `latestFrozenTDEE` and `readEarlierFrozenTDEE` past the window, which has a jsonb predicate on `plan` under the
    same RLS and column grants. The same applies to the evaluation's forecasts.
  - Covered: no grant, a withdrawal, a grant the list does not name, a serving policy that does not name it (a
    rollback) and an unspecified profile. A neutral row from a seeding model version serves both kinds of walk.
  - No migration and no new model version (`coachingModelVersion` stays 1.3.0). No API or export shape changes,
    because the plan JSON is never served raw. No existing row moves, because none carries the key.
  - Tests: `coaching_sex_seed_test.go` has pure tests for the sex rule, the key and the seed filter, plus Postgres
    tests for the capture mark and for seeds under seven grant/policy/profile conditions, inside and past the window.
    `coaching_sex_provenance_test.go` holds round 2's: pure tests of the provenance rule, residual admission and
    guidance, and Postgres tests of the recapture orders, legacy and recorded residuals, and the after-midnight card.
    `docs/SCORING.md` → Training-to-Nutrition plan.
  - One rule for every reader: on a neutral walk, stored evidence counts only with no mark and a 1.2.0 or 1.3.0
    version (known neutral provenance, `knownNeutral`). It now covers the brief's fuel reference, the N2R target,
    and the after-midnight guidance's cards and fuel targets, besides the seeds and forecasts.
  - Two provenance keys in `plan`, no migration: `residual` (written by the capture that evaluates it) and
    `calibration` (written by the capture that tunes, kept by re-captures). A row's own `sex_adjusted` follows its
    own walk only. A neutral tuning reads a residual only if `residual` says `neutral`, or a legacy one (no key) whose
    forecast rows verify as neutral with the default coefficients. Legacy coefficients have unknown provenance, so a
    neutral walk plans and tunes from GME .239 and density 7700.
  - At deploy, an account that has tuned before has no `calibration` key: until a neutral tuning moves them again,
    its neutral walks plan with the default coefficients, not the stored ones.
- **Open.** Run the PostgreSQL regressions in CI and the local stack smoke before rollout.
  - **Residual for D432 (not fixed in #366).** Night scoring stores N2R tags in
    `daily_biometric_baselines.n2r_score_breakdown`, `underfueled_high_strain` for example. The tags carry no
    sex-use provenance. A night scored while the walk used the profile sex keeps its tag after a withdrawal or a
    switch to `unspecified`. The next day's readiness then reads it through `readCoachNights` as yesterday's tag.
    The brief's fuel term ignores it, because that day's marked row gives no reference and so doesn't count. So for
    about one day after the change, 2026-12-17's promise that a sex-adjusted estimate stops shaping coaching once
    the sex can't be used is not fully kept. The fix needs provenance on the night breakdown, a scoring change.
- **Deploy.** Merge and deploy #366 first. Verify the merge's `deploy.yml` run on main succeeded and api, scoring and
  notify each serve 100% of traffic on the revision listed for that service in the run summary. Only then merge #363
  in a separate deployment. Once 2026-12-17 is in force and marked rows exist, #366's deployed revision is the earliest rollback target.
  Earlier revisions read a marked row as neutral and can seed a new forecast from it.

  ```sh
  sha=$(gh pr view 366 --json mergeCommit --jq '.mergeCommit.oid')
  gh run list --workflow deploy.yml --branch main --commit "$sha" --json status,conclusion,url
  for svc in api scoring notify; do
    gcloud run services describe "$svc" --project=ryftlab-prod --region=europe-west1 --format='yaml(status.traffic)'
  done
  ```
