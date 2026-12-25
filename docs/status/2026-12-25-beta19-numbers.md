## Beta 19 proof, part B: the numbers (2026-12-25)

- **PR.** `test/beta19-numbers`. Tests and docs only.
- **Done.** `docs/work/2026-12-25-beta19-proof/numbers.md`: sleep, the sleep and time-zone matrices,
  recovery, strain, HRV, carried values and incomplete weeks. Nutrition and hydration get the closed-state proof
  only (owner, 25 Dec). Eight new tests: four pure (DST 28 March 2027 in Berlin, strain at extreme load, active
  energy counted once) and four Postgres tests (the same night on the day route and `/v1/sleep`, a zone change
  leaves past days alone, the list and the day detail serve the same score, concurrent check-ins give one row).
- **Open.** Defects D1 (the carried resting HR counts as a trend point) and D2 (nights abroad without a zone
  change) are P0 candidates for the owner. Two open PRs (#431 and #462) both claim privacy version 2026-12-23 with
  different scopes.
- **Deploy.** Nothing deploys: no product code. The merge runs `deploy.yml` without a service change.
