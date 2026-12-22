## Direct Garmin receiver, RFT-111 B (2026-12-22, D452–D454, migration 0120)

- **PR.** `ingest/garmin-receiver`, working tree only, on top of RFT-111 A.
- **Done.** Six delivery routes ship disabled. Ingest commits inbox revisions and outbox events before
  answering. The tick relays them within one normal 15-minute interval. Link notices use the existing
  consumer. Screened data stays out of scoring and is purged 14 days from receipt. Added the synthetic
  shape tool, fixtures, network and URL protections, deployment checks and rotation runbook.
- **Open.** Run `cd backend && go test ./...` with loopback and a disposable Postgres, then `make smoke`
  from the root and `terraform -chdir=infra/gcp test` with the pinned providers. The owner confirms the
  provisional fields on their own account after activation. RFT-110 replaces the hold.
- **Deploy.** Merge to `main` runs `deploy.yml`, including 0120. No manual service deploy. Before a
  separate activation PR, the owner sets the sensitive HCP variable, runs only the targeted commands
  in [Garmin direct](../OPERATIONS.md#garmin-direct) and supplies numbered secret versions. Pin the
  previous segment only during rotation and remove it once all six URLs have changed.
