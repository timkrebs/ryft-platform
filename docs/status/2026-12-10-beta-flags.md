## The beta's flags (2026-12-10, D433)

- **PR.** #375 (`ops/beta-flags`).
- **Done.** `scripts/beta_flags.py` previews the 29 scoped keys. Push waits for the owner's device test
  and `app.design_ryft` waits until every screen is done.
  Apply prints a private 0600 restore-file path and records each pending restore command to disk before its
  PUT, followed by the applied, refused or uncertain outcome. Readback checks every non-held target, including
  full allow-lists and absent rows, even after partial failure. A write or verification failure exits 1.
- **Done.** A 5xx, 408, 409, 429 or connection error records an uncertain PUT. Readback lists applied keys and uncertain keys with changed values for restore.
- **Done.** A guardrail rollout read error before an APNs write or resend releases an undelivered claim and its period so the same event can retry.
- **Done.** Check-in requires explicit confirmation of privacy version 2026-12-17 or later. Its effective date
  must have arrived and any readable deployed version must match. A config 401 or 403 reports that the
  deployed-policy check was skipped.
- **Done.** The empty nutrition rollout covers every account, including the owner's. The webhook acknowledges
  deliveries without queuing inline measurements or fetch requests while the rollout is empty. A failed
  flag read returns 503. Workers check each claimed account before fetching or importing and complete excluded
  jobs. Imports recheck the rollout in the write transaction after any partner fetch. N2R rebuilds check the locked rollout row per account. Guardrail sends and resends check both account
  flags under the consent and binding holds. Withdrawal, erasure and export tests cover saved data with beta
  flags and with absent rows.
- **Open.** Per-account webhook admission during a nonempty rollout requires a migration. A guardrail skipped
  before its claim can still make its first send on redelivery after enablement, once per period.
- **Deploy.** Merging #375 deploys the services through `deploy.yml`. Once #374 is live, the owner runs
  `python3 -I scripts/beta_flags.py` and then `python3 -I scripts/beta_flags.py --apply` with the intended
  confirmations from OPERATIONS → Feature flags → The beta's flags.
