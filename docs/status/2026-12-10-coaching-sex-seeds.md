## Frozen coaching estimates record sex use; seeds respect the grant (2026-12-10, D375, D432)

- **PR.** `coaching: frozen estimates say when they used sex; seeds respect the grant (D375, D432)` (branch
  `coaching/sex-adjusted-seeds`; PR C for #363).
- **Done.** This closes the #363 review finding and D375's open item. With 2026-12-17 in force, a coaching capture
  can freeze an expenditure that used the profile sex under the same model version, 1.3.0, as a neutral one.
  - The capture now writes `sex_adjusted: true` into `nutrition.daily_energy_states.plan` exactly when the day's
    estimate planned with male or female (`coachingSex`). A neutral row omits the key, and a row without it reads as
    neutral.
  - Both seed lookups pass over a sex-adjusted row unless the computation itself uses the sex. These are the window's
    `latestFrozenTDEE` and `readEarlierFrozenTDEE` past the window, which has a jsonb predicate on `plan` under the
    same RLS and column grants. The same applies to the evaluation's forecasts.
  - Covered: no grant, a withdrawal, a grant the list does not name, a serving policy that does not name it (a
    rollback) and an unspecified profile. A neutral row still seeds everything.
  - No migration and no new model version (`coachingModelVersion` stays 1.3.0). No API or export shape changes,
    because the plan JSON is never served raw. No existing row moves, because none carries the key.
  - Tests: `coaching_sex_seed_test.go` has pure tests for the sex rule, the key and the seed filter, plus Postgres
    tests for the capture mark and for seeds under seven grant/policy/profile conditions, inside and past the window.
    `docs/SCORING.md` → Training-to-Nutrition plan.
- **Open.** Calibration learned under a covered grant stays after a withdrawal. These are `user_goal_profiles.gme`
  and `tissue_density` (via `tuneCoaching`) and `model_evaluation_logs.energy_bias`. They are shaped by sex-adjusted
  forecasts and carry no mark. The head architect should decide before the beta whether they need the same
  distinction.
- **Deploy.** Nothing to deploy: the merge ships it through `deploy.yml`. Merge it before #363 or with it, so that no
  capture made while 2026-12-17 is in force is written without the mark.
