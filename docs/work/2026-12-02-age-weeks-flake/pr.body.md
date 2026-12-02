The `pooler` flake on main (4ba727e, "the same weight: 0 weeks left, want 2") is a real RYFT Age data-loss bug, not only a test race. D348.

## Cause

Every manual weigh-in stores its request time in whole seconds (`weight_manual_at`, D306). Since #293 (D336, Codex round 1 item 2), the erase check in `UpdateUserAt` compares `ageProfile` as a whole, and that includes the manual weight's time. So `{"weight_kg":70}` over a stored 70 erased the weeks whenever it landed in a later second than the stored entry.

- **The test:** its setup PATCH and the eighth case ("the same weight") are ~tens of ms apart. It failed only when a second boundary fell between them, which happens more often behind PgBouncer (more round trips; the failing run took 1.04 s).
- **Production:** real requests are always seconds apart, so **every** re-entry of an unchanged weight erased all the account's weeks: up to 52 stored, of which the next `GET /v1/age` rebuilds only 12 (`ryftage.BackfillWeeks`).
- **Exposure so far: none.** The shipped app's `UserPatch` has no weight field.

Other candidates I checked and ruled out:
- **Float/`numeric` equality:** the column is `numeric(4,1)`, and both reads cast it the same way.
- **Snapshots:** both reads run in the write's own transaction, under `lockApply` or the consent lock.
- **Triggers and seeding:** there is no trigger, and `seedAgeWeek` runs before the PATCH on the same pool.
- **State between cases:** the cases before the failing one don't touch the weight.

## Fix

One rule in one place, `store.ageInputsChanged`, called by `eraseAgeAfterProfileChange`: a PATCH erases when the sex, the birth year or **the weight the weeks use** changes.
- A changed manual value, a set or a clear erases as before.
- If only the manual weight's time moved, it erases only when that flips which reading is current against a HealthKit weigh-in (`scoring.CurrentWeighIn`, with `sync.fitness_types` on, as `readAgeFitness`) whose value differs to the tenth. That is the #293 case.
- The save's own recheck (`now != in.Basis`) is unchanged and still conservative: a race costs a `503` retry, not data.

## Tests

- **New:** `TestUpdateUserSameWeightLaterKeepsAgeWeeks` uses fixed request times, so its first case fails on **every** run without the fix. It also pins the flag gate, the overtake that erases, the same tenth, and a HealthKit weight that stays newer.
- **Changed:** `TestRyftAgeSaveRechecksSexAndWeight` asserted an erase with no HealthKit weight seeded, which was the bug. It now seeds the HealthKit weight its Codex comment describes.
- **Unchanged:** the flaky case keeps its body and is now deterministic.
- **Not run locally:** local Postgres and PgBouncer need approval in this headless session, so the `-count=200` loop could not run here. `go vet`, gofmt and `make lint` are green; the Postgres tests run in CI's `test` and `pooler` jobs (the pooler job runs twice on this PR).

## Contract

`docs/API.md`: the `PATCH /v1/me` sentence and a 2026-12-02 changelog row (behaviour only; the app needs nothing). `DECISIONS.md`: D348. #301 (D339) and #302 (D344–D347) also add a changelog row at the top and append to DECISIONS, so whichever merges second has a trivial conflict there. #301 also edits `store/ryft_age.go` and `ryft_age_test.go` in other hunks.

## On merge

`deploy.yml`: the migrate job runs with no new migration; the backend services roll to the new image; the site job is unaffected (no `web/` change). Nothing for the owner to run.
