## Garmin preview for the owner's account, RFT-111 (2026-12-22, D459, migration 0121)

- **PR.** `worktree-rft-111-preview`, after #467 (deployed 17:40, `api-00183`, `ingest-00183`).
- **Done.** One rule, `model.ConnectGate`, decides at every connection gate (api `served()`, refresh step
  and check; ingest hook, receiver routes, consumer; the store's SQL consent checks). The rule admits the
  preview account only while the policy in force names no connection, only with `CONNECT_GARMIN_PREVIEW=on`
  and a cap of 1, and only the single account on the `connect.garmin` allow-list (checked in SQL inside
  the transaction). Only sleep, HRV and the link notices, and only with consent to the policy in force.
  0121 lets ingest read that flag row. `connect.garmin` is allow-list-only.
- **Open.** The publication PR for 2026-12-23 sets `CONNECT_GARMIN_PREVIEW=off` (`check_cloudrun.py`
  requires it); the owner consents to 2026-12-23 that day. A later cleanup removes the switch and 0121's
  grant.
- **Deploy.** Merge runs `deploy.yml`: migrate (0121), api and ingest roll. Owner:
  `python3 -I scripts/garmin_flag.py --apply on <owner-uuid>`, then connect in the app
  (OPERATIONS → First connection (the owner's account)).
