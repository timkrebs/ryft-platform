## Scoring consent at computation and write (2026-12-10, D432)

- **PR.** #365 (`scoring/consent-window-recheck`).
- **Done.** The 455-date rescore retains eligible heart-zone values past day 400. Timezone edits and
  the final window check share the account lock. Enforced scoring rechecks the admitting grant for
  every day. Workout load replacements and resets after a Train time edit commit with the daily score.
  Regression tests hold a withdrawal open across persistence and a boundary score open across a timezone edit.
- **Open.** The PostgreSQL regressions and the stack smoke run in CI's `test` and `smoke` jobs only:
  this Mac has no local Postgres or container runtime. Lint, vet, `go test ./...` (Postgres cases
  skipped) and `make cloudrun-check` passed locally.
- **Rollout order.** Unchanged. The api's timezone lock and scoring's guarded write have no order
  between them, and no migration is involved.
- **Deploy.** Merge #365 to main for the normal `deploy.yml` rollout. No migration or backfill is required.
  Check the rollout with `gh run list --workflow deploy.yml --branch main --limit 1`.
