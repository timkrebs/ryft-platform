## Scoring consent at computation and write (2026-12-10, D432)

- **PR.** #365 (`scoring/consent-window-recheck`).
- **Done.** Enforced scoring checks the admitting grant under the account lock before Train changes
  sessions or workouts and again at the daily write. A delayed Train reset compares the workout times
  and all five stored load fields. The 455-date rescore retains eligible measurements from model
  2026.12.3 onwards past day 400, including an empty computation that crosses local midnight. The
  withdrawal and timezone regressions observe the worker waiting on the account advisory lock.
- **Residual.** The 2026-12-17 text promises to keep the two stored day values until account deletion,
  withdrawal or a disqualifying birth-year change. A rescore past day 400 drops them for models below
  2026.12.3 because their provenance cannot support the RYFT Age reader. Two released models,
  2026.12.1 and 2026.12.2, could show those values on the day routes before the rescore. Earlier
  models were already hidden there. The number of affected accounts or days is unknown.
- **Open.** The PostgreSQL regressions and the stack smoke run in CI's `test` and `smoke` jobs only:
  this Mac has no local Postgres or container runtime. The failing-without-fix proof for the race
  tests is a CI run on a throwaway branch with the fixes reverted (PR body).
- **Rollout order.** Unchanged. The api's timezone lock and scoring's guarded write have no order
  between them, and no migration is involved.
- **Deploy.** Merge #365 to main for the normal `deploy.yml` rollout. No migration or backfill is required.
  Check the rollout with `gh run list --workflow deploy.yml --branch main --limit 1`.
