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
- That weight is the reading `GET /v1/age` picks (`scoring.CurrentWeighIn` of the manual entry and, with `sync.fitness_types` on, the newest HealthKit weigh-in), to the tenth, before and after the PATCH (`store.usedWeightTenths`). A set, clear, replacement or re-send erases only when it changes or disappears; the #293 overtake still erases.
- **After the architect's review (item 1):** a set, re-send or replacement that leaves that weight as it was (70.04 over a Health 70.0) no longer erases.
- **After the narrow review of that round (privacy):** a PATCH that **clears** a set manual weight always erases the weeks and advances `age_rev`, whatever the fallback weight. Weeks saved with a manual 80 kg keep VO₂max components derived from it after a newer Health 70 kg, which the operator export reads; deleting the input deletes what was derived from it.
- **Item 2:** migration **0091** adds `users.age_rev`. Every erasing PATCH advances it under `lockApply`; the save's recheck (`now != in.Basis`) now includes it, so PATCHes that restore the profile a read saw still refuse that read's save (`503`, the next read recomputes). This gap was also on `main`.
- Not covered (to the owner): a `sync.fitness_types` change racing a read; flag writes take no consent lock.

## Tests

- **New:** `TestUpdateUserSameWeightLaterKeepsAgeWeeks` uses fixed request times, so its first case fails on **every** run without the fix. It also pins the flag gate, the overtake that erases, the same tenth, and a HealthKit weight that stays newer.
- **Changed:** `TestRyftAgeSaveRechecksSexAndWeight` asserted an erase with no HealthKit weight seeded, which was the bug. It now seeds the HealthKit weight its Codex comment describes.
- **Unchanged:** the flaky case keeps its body and is now deterministic.
- **Review round:** `TestUpdateUserWeightErasesAgeWeeksOnlyWhenTheUsedWeightChanges` (initial set, clear, replacement with HealthKit on, kept and erased; flag off) and `TestRyftAgeSaveRefusedAfterErasesThatRestoreTheProfile` (a snapshot held across set, HealthKit deletion, clear). Both failed on `af38cb2c` in CI (`773af698`) and pass with the fix. The narrow review adds the 80 → Health 70 → clear case (erased), flips the clear over the same Health weight to erased, adds a re-send (kept) and a clear with no manual entry (kept), and asserts `age_rev` advances exactly on an erase.
- **Not run locally:** local Postgres and PgBouncer need approval in this headless session, so the `-count=200` loop could not run here. `go vet`, gofmt and `make lint` are green; the Postgres tests run in CI's `test` and `pooler` jobs (the pooler job runs twice on this PR).

## Contract

`docs/API.md`: the `PATCH /v1/me` sentence and a 2026-12-02 changelog row (behaviour only; the app needs nothing). `DECISIONS.md`: D348. #301 (D339) and #302 (D344–D347) also add a changelog row at the top and append to DECISIONS, so whichever merges second has a trivial conflict there. #301 also edits `store/ryft_age.go` and `ryft_age_test.go` in other hunks.

## On merge

`deploy.yml`: the migrate job applies **0091** (`ALTER TABLE users ADD COLUMN age_rev bigint NOT NULL DEFAULT 0`: additive, constant default, no rewrite, `lock_timeout` 5 s), then the backend services roll to the new image; the site job is unaffected (no `web/` change). Rollback: re-pin the previous image; it never reads the column, which stays. Nothing for the owner to run.
