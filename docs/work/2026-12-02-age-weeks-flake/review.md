# Review: PR #303 (age-weeks flake, D348)

## code-reviewer, round 1 (head afc58fc7)

No blockers, no should-fix.

The reviewer checked and found sound:
- the rule matches how the weeks choose their weight (`ageWeight` → `CurrentWeighIn`, the `readAgeFitness` flag gate);
- µs against whole seconds, and zero times (the 0068 pair check);
- the consent gate (the weight PATCH already requires the body consent);
- each test case, desk-checked with and without the fix;
- the fixtures (origin default `healthkit`, `flags.On` with an allow-list);
- that no other test relied on the old behaviour;
- the API.md and D348 numbers (12 of 52 weeks; request time truncated to the second).

Nits:
1. **No test pins the tie** (`at.After` = manual wins a tie, as in `CurrentWeighIn`). **Fixed:** case "at the same second as the HealthKit weight" (erases).
2. **`tenths` duplicates `scoring.RoundWeightKG`** (store cannot import scoring: cycle). The comment names it. **Kept.**
3. **The changelog's "it may re-send" leaves out the cost:** a re-send during a `GET /v1/age` still makes that read `503` (the Basis recheck). **Fixed:** said in the changelog row.
4. **Over-erase when the digest hasn't caught up with a newer HealthKit weight:** harmless, the safe direction. **Kept.**

## The architect's review (Codex, against origin/main, head af38cb2c): the one fix round

1. **[high] Setting the same effective weight can erase all history** (`ryft_age.go` 519–529). **Reproduced** in
   `773af698` (CI `test` and `pooler`: four keep-cases erased, "0 weeks left, want 2"). **Fixed** in `4dfcdf8b`:
   `ageInputsChanged` compares the weight RYFT Age uses (`usedWeightTenths`, mirroring `ageWeight` /
   `scoring.CurrentWeighIn`) before and after, against the same HealthKit reading, for set, clear, replacement and
   re-send. No unconditional purge on clear: privacy 2026-12-01 §8 deletes on a change of the profile weight, §3 makes
   that the newest weigh-in, and the weeks hold only its value (D348).
2. **[high] An in-flight Age read can restore weeks after a weight clear** (`ryft_age.go` 340–357). **Reproduced** in
   `773af698` (the held save returned nil and wrote 1 week). **Fixed** in `4dfcdf8b`: migration 0091 `users.age_rev`,
   advanced by every erasing PATCH under `lockApply`, read into `ageProfile`, so the save's `now != in.Basis` refuses it.

## The architect's narrow review of the fix round (head 36b86137)

1. **[high, privacy] Clearing a manual weight can retain weeks derived from it** (`ryft_age.go` 527–548): manual 80,
   newer HealthKit 70, clear → 70 = 70, weeks kept with VO₂max components from 80 (the operator export reads them).
   **Fixed:** `ageInputsChanged` returns a change for any clear of a set manual weight, before the used-weight
   comparison; the erase advances `age_rev`. D348 amended (the "no unconditional purge" reasoning withdrawn).
2. **[medium] A fallback that becomes eligible during the lock wait** and 3. **[medium] an automatic rollback with
   `age.enabled` on:** to the owner, not this PR.

Out of scope, to the owner: a `sync.fitness_types` change racing a weight resend (flag writes take no consent lock).
