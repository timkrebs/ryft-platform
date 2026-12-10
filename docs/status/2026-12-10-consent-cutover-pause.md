## Consent grants during a privacy cutover (2026-12-10, D432)

- **PR.** `consent/cutover-pause`.
- **Done.** An explicitly disabled `consent.grants` returns 503 with `Retry-After: 60` before a
  health-data consent grant is written. Withdrawals stay available. An absent row permits grants.
- **Open.** CI's Postgres handler tests and local-stack smoke need to pass before merge.
- **Deploy.** Merge this change first and wait for `deploy.yml` to finish. With its API serving all traffic,
  run `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'`
  before merging #363. Follow the smoke-consent premerge step for that PR. Once the site, API and ingest
  all serve 2026-12-17, run `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":true,"rollout_pct":100}'`
  (OPERATIONS → Feature flags).
