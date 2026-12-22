## Direct Garmin receiver, RFT-111 B (2026-12-22, D452–D454, migration 0120)

- **PR.** `ingest/garmin-receiver`, stacked on RFT-111 A. Follow-up 1 on `1bd984d5`,
  working tree only.
- **Done.** Addressed B1–B13 and superseded B1's temporary route removal. The receiver stays
  dark. Ingest lists sleep, HRV and both link notices in `CONNECT_GARMIN_PUSH_TYPES`. Daily
  summaries and activities require listing, a named policy in force and user consent from
  2026-12-23. The deployment check rejects either name before that version.
  Ingest commits inbox revisions and outbox events before answering.
  Mixed deliveries retry on capacity or key conflicts. Busy returns 429. Holding advances link
  freshness without scoring. Withdrawal erases affected holds immediately. Remaining holds purge
  14 days from receipt. Updated fixture redaction, edge rules, rotation, verification and rollback.
- **Follow-up checks.** Go formatting, vet, focused Go tests, `make lint`, `make cloudrun-check`,
  `bash scripts/tests/cloudrun_render_test.sh` and `bash scripts/tests/check_cloudrun_test.sh` passed.
  The sandbox denied loopback listeners in the full Go suite. Ingest and config passed with the two
  listener tests excluded. Postgres tests skipped. The 2026-12-23 cases use a test-only policy list.
  The earlier Terraform run could not open the provider's local socket.
- **Open.** The owner removes `dailies` and `activities` from Garmin's tools now and re-enters
  both URLs after the PR publishing privacy 2026-12-23 adds them to the list and rolls out.
  **Before PR B merges the owner must set the sensitive HCP variable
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
