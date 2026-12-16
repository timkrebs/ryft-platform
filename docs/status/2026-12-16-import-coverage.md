## Import coverage for the Connected step (2026-12-16, D438)

- **PR.** Pending on `sync/import-coverage`.
- **Done.** `GET /v1/me/sync` includes the account's coverage over 400 local days. The API contract and Swift
  mirror cover the nullable result, counts and completion rule. The operator diagnostic and Postgres fixtures
  compare the indexed read with account-scoped, brute-force counts. The build, vet, offline tests and Swift
  decoding passed in the worktree.
- **Open.** Run the Postgres-backed and listener-dependent API tests, `make smoke` and the live Swift check on
  the lead's stack. Verify the query plan and latency on a representative account, then check the PR's test and
  smoke jobs.
- **Deploy.** A merge to `main` ships through `deploy.yml`. Verify with
  `gh run list --workflow deploy.yml --branch main --limit 1` and
  `curl -sS -o /dev/null -w '%{http_code}\n' https://api.ryftlab.de/health/ready` (200).
