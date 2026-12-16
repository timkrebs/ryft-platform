## Import coverage for the Connected step (2026-12-16, D438)

- **PR.** #412 (`sync/import-coverage`).
- **Done.** `GET /v1/me/sync` includes the account's coverage over 400 local days. The API contract and Swift
  mirror cover the nullable result, counts and completion rule. The operator diagnostic and Postgres fixtures
  compare the indexed read with account-scoped, brute-force counts. Coverage follows scoring admission for
  older consent grants and uses Go's local-day boundaries. Smoke checks coverage before and after the first sync.
- **Open.** The owner merges PR #412. No other owner action is needed.
- **Deploy.** A merge to `main` ships through `deploy.yml`. Verify with
  `gh run list --workflow deploy.yml --branch main --limit 1` and
  `curl -sS -o /dev/null -w '%{http_code}\n' https://api.ryftlab.de/health/ready` (200).
