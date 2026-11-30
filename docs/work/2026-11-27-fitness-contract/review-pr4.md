# Review — C1 PR 4, net energy (`feat/net-energy`, D310)

One code-reviewer pass on `origin/feat/sync-fitness-types...HEAD`, 2026-11-27. No blockers.

| # | Severity | Finding | Resolution |
| --- | --- | --- | --- |
| 1 | should-fix | One absurd `basal_energy` sample (ingest checks only `body_mass`'s value) makes the store's integer-range check fail and the whole day unscorable, retried into the DLQ; a negative one inflates `net_kcal` | Scoring treats a resting total outside 0–20 000 kcal as missing (`PlausibleRestingKcal`, pinned). A per-sample ingest bound belongs to PR 3 (#267): noted there as a follow-up |
| 2 | should-fix | A long `/v1/days` range reads every nutrient of every item, and `counts` scans items per date | `NutritionEnergyTotals` has its own query: one pass grouped by date, only `nutrients->'energy_kcal'` |
| 3 | should-fix | A nutrition read failure now fails `/v1/days` and `/v1/days/{day}` (they never touched the nutrition schema) | Degrades: intake unknown (`intake` in `missing`), a fixed warn line without values |
| n1 | nit | `HasData` comment does not mention resting energy | Comment updated |
| n2 | nit | Energy reads share the `daily` metric label | Own label `energy_totals` |
| n3 | nit | A stored day after local today (travel west) is `partial_day: false` with a full estimate | Counted as partial with nothing elapsed |

Checked and sound (reviewer): user scoping, the diary guard (test renames the meals table), existing nutrition routes
unchanged, Henry coefficients, confidence/missing/rounding/DST tests, no health values in logs, migration 0070 (now 0076) and its
grant parity, idempotent rescore, goldens and no model bump, response shape.

## Codex round 1 (2026-11-30)

Six findings, triaged by the architect. Each is reproduced by a test first (commit "tests: Codex round 1 on #270
(expected red)"; the Postgres-backed ones skip locally and are red in CI), then fixed. Outcomes are filled in with the fix.

| # | Severity | Finding | Red test | Outcome |
| --- | --- | --- | --- | --- |
| 1 | high | Resting (basal) energy is scored without a consent that covers it | `TestEngineRestingNeedsNamingConsent` (a policy that does not name it, no consent), `TestEngineRestingWithdrawalBetweenComputeAndPersist` (Postgres); `TestScoringRoleReadsConsents` pins the role's read grant (green: 0017 has it) | **Fixed.** `restingGrant` (the consent's version is in `model.NamesProfileBody`) gates the basal read in every consent mode; `UpsertDailyScore` stores `resting_kcal` under `lockApply` only while that grant (by id) is still current, else NULL with the rest of the row kept (`ScoreRow.RestingGrant`, `ryft_resting_energy_skipped_total`). No grant was missing for `ryft_scoring`, so migration 0076 is unchanged. Also `TestUpsertDailyScoreRestingNeedsCurrentGrant`. D310 |
| 2 | high | The Henry fallback must read weight and sex only under a consent that names the profile body data | `TestRestingInputsNeedProfileBodyConsent` (red locally) | **Fixed.** `restingInputs` passes the manual weight and sex only when the current consent's version is in `model.NamesProfileBody`; never a HealthKit weight. API.md wording and changelog, D310 |
| 3 | medium | A `basal_energy` sample whose unit is not kcal | `TestScreenDropsBasalEnergyNotInKcal` (red locally), `TestEngineRestingCountsKcalSamplesOnly` (Postgres) | **Fixed.** Ingest drops it as `unknown_type` with D312's bound (200, not 422: the app does not retry one); scoring leaves non-kcal stored samples out of the sum before the hourly source choice. API.md, D310 |
| 4 | medium | The diary read can make the day routes wait or fail | `TestDaysDoNotWaitOnTheDiary` (Postgres) | **Fixed.** The flags read and the diary totals share a 2 s child deadline after the required reads; any failure or timeout is intake unknown with the fixed warn line (the flags read could fail the route before). D310 |
| 5 | medium | Basal history from before 0076 is unscored | none | **Accepted** (D310): the only accounts with such samples have the operator-only flag on, none today. Recovery path: `POST /v1/recompute` per account (OPERATIONS.md → Rescoring) before the flag goes on for an account that already has samples |
| 6 | medium | A deletion across a timezone change | none | **Accepted** (D310): a deletion queues the date in the current zone only; the old date cannot be known (`users.tz` is the current zone), a guess widens the contract's `days_touched`/`queued_days` for every deletion, and the staleness is the one every column of a past day has after a zone change (no rescore on a change); the fix is a rescore on timezone change, its own decision |

## Verify pass on the round-1 fixes (2026-11-30, 36ed4f3..7722a02)

code-reviewer and security-privacy-reviewer, read-only. **No blockers** from either. The privacy reviewer found no
path that stores or serves basal energy, weight or sex without a current consent to a version that names it, and
agrees with both accepted risks (5, 6). Lead's decisions in brackets.

| # | From | Severity | Finding | Decision |
| --- | --- | --- | --- | --- |
| V1 | both | should-fix | The estimate uses the last manual weigh-in even when the profile's `weight_kg` shows a newer HealthKit one (policy §3: the newest weigh-in counts); API.md implies otherwise | **Fixed.** The day routes read the weigh-in with the profile's own selection (`currentWeighIn`, shared with `GET /v1/me`); the estimate uses it only when it is the manual one, else none and `resting` stays in `missing`. HealthKit weight still never feeds it. `TestRestingInputsNeedProfileBodyConsent` covers both cases; API.md and D310 say so |
| V2 | code | should-fix | `resting_grant_test.go` regrants another version, so comparing grants by id is not pinned | **Fixed.** `TestUpsertDailyScoreRestingNeedsCurrentGrant` regrants 2026-11-28 after the final withdrawal, stores with the old grant and expects NULL (and the new grant's id stores the total) |
| V3 | code | nit | `energy.go` and D310 say the diary runs after the required reads; in `/v1/days/{day}` it runs before `DayLoadOf` and the sleep reads | **Fixed** (moved, response unchanged). In `GET /v1/days/{day}` the energy step now runs last, after the scoring-state read, so the diary read follows `DayLoadOf`, `SessionSummaries` and the sleep reads |
| V4 | code | nit | `ryft_resting_energy_skipped_total` counts before the commit; a redelivered failed upsert counts twice | **Fixed.** `restingUnderGrant` returns the reason; `UpsertDailyScore` counts it once, after the transaction commits |
| V5 | code | nit | `TestRestingInputsNeedProfileBodyConsent`'s Fatalf prints booleans | **Fixed.** It prints the weight, the sex and the estimate, not booleans |
| V6 | privacy | nit | A stored measured total is still served after a withdrawal, the estimate is not; say so in API.md | **Fixed** (reworded). API.md's net energy section, its changelog entry and D310 say a total stored under a consent is still served after a withdrawal (retained data, policy §8) and the estimate is not |
| V7 | privacy | nit | No runbook for erasing health data on request after a withdrawal (policy §8); it must cover `daily_scores` | **Out of scope.** One line in `docs/STATUS.md`'s open list: the runbook must cover `daily_scores`, including `resting_kcal` |
