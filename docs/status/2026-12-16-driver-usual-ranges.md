## Usual range per driver (2026-12-16, D437)

- **PR.** Branch `days/driver-usual-ranges`.
- **Done.** Day detail serves `score.drivers` from one optional read of stored scores. Each available value has a
  personal range and position when at least 14 days qualify. The API contract, Swift mirror, schema snapshots
  and scoring rules cover the field.
- **Open.** Run the Postgres-backed store and API tests and `make smoke` against the local stack before pushing.
  Check GitHub's `test` and `smoke` jobs on the PR.
- **Deploy.** The merge to `main` ships through `deploy.yml`. Verify with
  `gh run list --workflow deploy.yml --branch main --limit 1` and
  `curl -sS -o /dev/null -w '%{http_code}\n' https://api.ryftlab.de/health/ready` (200).
