## The beta's flags (2026-12-10, D433)

- **PR.** #375 (`ops/beta-flags`).
- **Done.** `scripts/beta_flags.py` previews the 29 scoped keys. Check-in requires the owner to pass
  `--policy-in-force 2026-12-17` on or after that local date. An older deployed policy vetoes confirmation.
  A config 401 or 403 still requires both calendar and owner checks. Push waits for the owner's device test
  and `app.design_ryft` waits until every screen is done.
  Apply prints a private 0600 restore-file path and records each pending restore command to disk before its
  PUT, followed by the applied, refused or uncertain outcome. Readback checks every non-held target, including
  full allow-lists and absent rows, even after partial failure. The summary counts refused or unattempted
  writes as not applied and identifies an uncertain PUT separately. A write or verification failure exits 1.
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
