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
