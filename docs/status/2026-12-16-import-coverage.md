## Import coverage for the Connected step (2026-12-16, D438)

- **PR.** #412 (`sync/import-coverage`).
- **Done.** `GET /v1/me/sync` includes the account's coverage over 400 local days. The API contract and Swift
  mirror cover the nullable result, counts and completion rule. Coverage follows scoring admission for older
  consent grants. Go uses one calendar for the read bounds and the returned date labels. The Berlin handler
  test compares with the operator diagnostic, and a store test pins both occurrences of Havana's repeated
  midnight on 2024-11-03 and the window boundaries. Smoke checks coverage before and after the first sync.
- **Open.** CI runs the Postgres fixtures before the owner merges PR #412.
- **Deploy.** A merge to `main` ships through `deploy.yml`. Verify with
  `gh run list --workflow deploy.yml --branch main --limit 1` and
  `curl -sS -o /dev/null -w '%{http_code}\n' https://api.ryftlab.de/health/ready` (200).
