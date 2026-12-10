## Consent grants during a privacy cutover (2026-12-10, D432)

- **PR.** `consent/cutover-pause` (#364).
- **Done.** An explicitly disabled `consent.grants` returns 503 with `Retry-After: 60` before either consent
  grant is written: `POST /v1/me/consent` and a `granted` `POST /v1/me/ai-consent` (meal photo). Withdrawals
  (`DELETE /v1/me/consent`, a `declined` AI choice) are never paused. An absent row permits grants. Both grants
  take a shared advisory lock (class 7419011), read the flag, then take the account lock if admitted.
  A queued grant leaves its account free for withdrawal and deletion. `PutFlag` and `DeleteFlag` of
  `consent.grants` take it exclusive, so a pause that returned means every grant admitted before it has
  committed. No migration.
- **Open.** CI's Postgres tests (`internal/store` pause, withdrawal and deletion races, `cmd/api` cutover and meal-photo
  tests) and the local-stack smoke need to pass before merge; they were not run on the author's machine (no
  Postgres run, no container runtime). After publication the only recovery is fix forward: a policy PR is
  not reverted (OPERATIONS → Withdrawing a version), so grants stay paused until 2026-12-17 serves everywhere.
- **Deploy.** The sequence is in OPERATIONS → Feature flags → "Pause health-data consent grants for a policy
  cutover (D432)", steps 1 to 9. In short:
  1. After #364's `deploy.yml` run finishes green, record its run ID and new `api` revision (`REV364`).
     Verify that `status.traffic` has one entry at 100 %, matching both the rollout summary and the latest ready revision.
  2. Pause: `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'`;
     confirm with `adm "$API/v1/admin/flags"`.
  3. Smoke account consent **Forward** to 2026-12-17 (the premerge step of #363), then merge #363 and nothing
     else.
  4. Wait until the `deploy.yml` run of #363's merge commit has completed successfully, `deploy` (rollout and
     `make smoke-prod`) and `site` both (`gh run view <id> --json status,conclusion,jobs`).
  5. Verify: `check-hosting.mjs --policy-only --policy-version 2026-12-17`, `PRIVACY_POLICY_VERSION` on every
     `status.traffic` revision of `api` and `ingest`, `GET /v1/config` -> `privacy_policy_version`.
  6. Reopen: `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":true,"rollout_pct":100}'`.
  Before any later rollback to 2026-12-08, pause first. Use only `REV364` or an API revision whose image
  digest and registry tag prove its build commit contains #364's merge (step 7). Without a verified target,
  stay paused and fix forward. After a rollback, run smoke consent **Back**, then **Forward** before the fix
  merges. Stay paused until steps 4 to 6 verify 2026-12-17 everywhere and reopen grants. For a failed rollout
  or an abort, stay paused and follow steps 8 and 9.
