## Direct Garmin receiver, RFT-111 B (2026-12-22, D452–D454, migration 0120)

- **PR.** `ingest/garmin-receiver`, stacked on RFT-111 A. Review round 1 on `f23aa1dd`,
  working tree only.
- **Done.** Addressed B1–B13. The receiver ships dark. Only sleep, nightly HRV, deregistration
  and permissions can be enabled. Daily and activity mappings stay synthetic until a new
  privacy version names them. Ingest commits inbox revisions and outbox events before answering.
  Mixed deliveries retry on capacity or key conflicts. Busy returns 429. Holding advances link
  freshness without scoring. Withdrawal erases affected holds immediately. Remaining holds purge
  14 days from receipt. Updated fixture redaction, edge rules, rotation, verification and rollback.
- **Checks.** Go and Terraform formatting, Go vet, focused tests, lint, migration numbering,
  `make cloudrun-check` and `bash scripts/tests/check_cloudrun_test.sh` passed. The sandbox denied
  loopback listeners in the full Go suite and the Terraform provider's local socket. Postgres tests
  skipped. Runbook verification commands were checked with synthetic input only.
- **Open.** **Before PR B merges the owner must set the sensitive HCP variable
  `garmin_push_cidrs`**. There is no default. Use `[]` to deny the prefix while dark. The lead runs
  `cd backend && go test ./...` with loopback and disposable Postgres, then `make smoke` and
  `terraform -chdir=infra/gcp test` from the root. Before activation the owner checks the privacy
  text against retention and the export gap. Check Cloud Trace after the first test delivery,
  then confirm provisional shapes on the owner's account. RFT-110 replaces the hold.
- **Deploy.** Merge to `main` runs `deploy.yml`, including 0120. No manual service deploy.
  The owner uses only the [targeted commands](../OPERATIONS.md#garmin-direct) before the separate
  activation PR. The initial plan should show 4 to add, 2 to change and 0 to destroy. Supply the
  actual networks in HCP and the ingest secret before enabling deliveries. Pin numbered secret
  versions and retire the previous slot after 24 hours without a match, or seven days for retries
  to old URLs.
