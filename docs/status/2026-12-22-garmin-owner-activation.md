## Garmin served for the owner's account only, RFT-111 activation (2026-12-22, D457)

- **PR.** `deploy/garmin-owner-activation`, config and runbook. No migration, no route, no contract change.
- **Done.** `CONNECT_PROVIDERS=garmin`, `CONNECT_GARMIN_USER_CAP=1`. api pins the client id and secret
  and the five endpoint URLs at version 1; ingest pins the push segment at 1 and the networks at 2 (to
  confirm with the owner). Token authentication at its default (Basic). Push types unchanged.
  `scripts/garmin_flag.py` sets `connect.garmin` to one allow-listed account at 0 % and takes it back;
  `scripts/beta_flags.py` now keeps that row (rollout held at 0 %). Runbook: OPERATIONS → Direct
  connections → First connection (the owner's account).
- **Open.** No connection is possible until a privacy version on Garmin's list (2026-12-23: #462, then
  its publication) is in force: 2026-12-17 names no connection, so api's gate stays closed for every
  account, the owner's included. Then the owner consents to 2026-12-23 in the app, connects, sleeps a
  night and records the shapes.
- **Deploy.** Merge runs `deploy.yml` (migrate job without a new migration; api and ingest roll; site
  unchanged). Owner after the deploy: Verify Garmin direct, then
  `python3 -I scripts/garmin_flag.py --apply on <owner-uuid>`.
