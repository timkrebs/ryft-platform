## Consent grants during a privacy cutover (2026-12-10, D432)

- **PR.** `consent/cutover-pause` (#364).
- **Done.** An explicitly disabled `consent.grants` returns 503 with `Retry-After: 60` before either consent
  grant is written: `POST /v1/me/consent` and a `granted` `POST /v1/me/ai-consent` (meal photo). Withdrawals
  (`DELETE /v1/me/consent`, a `declined` AI choice) are never paused. An absent row permits grants. Both grants
  take a shared advisory lock (class 7419011) before they read the flag; `PutFlag` and `DeleteFlag` of
  `consent.grants` take it exclusive, so a pause that returned means every grant admitted before it has
  committed. No migration.
- **Open.** CI's Postgres tests (`internal/store` two-transaction pause test, `cmd/api` cutover and meal-photo
  tests) and the local-stack smoke need to pass before merge; they were not run on the author's machine (no
  Postgres run, no container runtime). After publication the only recovery is fix forward: a policy PR is
  not reverted (OPERATIONS → Withdrawing a version), so grants stay paused until 2026-12-17 serves everywhere.
- **Deploy.** The sequence is in OPERATIONS → Feature flags → "Pause health-data consent grants for a policy
  cutover (D432)", steps 1 to 9. In short:
  1. Merge this PR; wait for its `deploy.yml` run to finish; check that the `api` revision serving all traffic
     is the latest ready one (`status.traffic`).
  2. Pause: `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'`;
     confirm with `adm "$API/v1/admin/flags"`.
  3. Smoke account consent **Forward** to 2026-12-17 (the premerge step of #363), then merge #363 and nothing
     else.
  4. Wait until the `deploy.yml` run of #363's merge commit has completed successfully, `deploy` (rollout and
     `make smoke-prod`) and `site` both (`gh run view <id> --json status,conclusion,jobs`).
  5. Verify: `check-hosting.mjs --policy-only --policy-version 2026-12-17`, `PRIVACY_POLICY_VERSION` on every
     `status.traffic` revision of `api` and `ingest`, `GET /v1/config` -> `privacy_policy_version`.
  6. Reopen: `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":true,"rollout_pct":100}'`.
  Any later rollback that puts a 2026-12-08 revision back on traffic: pause first, roll back, smoke consent
  **Back**, and stay paused until a fix forward serves 2026-12-17 again. A failed rollout or an abort: stay
  paused, then the runbook's steps 8 and 9.
