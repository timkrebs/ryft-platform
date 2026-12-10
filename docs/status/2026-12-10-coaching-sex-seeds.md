## Frozen coaching estimates record sex use; seeds respect the grant (2026-12-10, D375, D432)

- **PR.** `coaching: frozen estimates say when they used sex; seeds respect the grant (D375, D432)` (branch
  `coaching/sex-adjusted-seeds`; PR C for #363).
- **Done.** This closes the #363 review finding and D375's open item. With 2026-12-17 in force, a coaching capture
  can freeze an expenditure that used the profile sex under the same model version, 1.3.0, as a neutral one.
  - The first capture writes `sex_adjusted: true` into `nutrition.daily_energy_states.plan` exactly when the day's
    estimate planned with male or female (`coachingSex`). Re-capture preserves an existing mark. A new neutral
    row omits the key.
  - Both seed lookups pass over a sex-adjusted row unless the computation itself uses the sex. These are the window's
    `latestFrozenTDEE` and `readEarlierFrozenTDEE` past the window, which has a jsonb predicate on `plan` under the
    same RLS and column grants. The same applies to the evaluation's forecasts.
  - Covered: no grant, a withdrawal, a grant the list does not name, a serving policy that does not name it (a
    rollback) and an unspecified profile. A neutral row from a seeding model version serves both kinds of walk.
  - No migration and no new model version (`coachingModelVersion` stays 1.3.0). No API or export shape changes,
    because the plan JSON is never served raw. No existing row moves, because none carries the key.
  - Tests: `coaching_sex_seed_test.go` has pure tests for the sex rule, the key and the seed filter, plus Postgres
    tests for the capture mark and for seeds under seven grant/policy/profile conditions, inside and past the window.
    `docs/SCORING.md` → Training-to-Nutrition plan.
  - Calibration now checks the frozen marks on the evaluated day and its following capture day. A neutral walk
    skips residuals with either mark. If the last calibration's capture is marked, the walk starts with GME .239
    and tissue density 7700. The capture and tuner both use those effective coefficients.
- **Open.** Run the PostgreSQL regressions in CI and the local stack smoke before rollout.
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
