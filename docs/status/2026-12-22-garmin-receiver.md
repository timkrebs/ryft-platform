## Direct Garmin receiver, RFT-111 B (2026-12-22, D452–D454, migration 0120)

- **PR.** #464, `ingest/garmin-receiver`, merged with `main` after #463 (follow-up 2).
- **Owner's facts.** A usable grant needs `HEALTH_EXPORT`; `ACTIVITY_EXPORT` is checked per kind. The api sends six PKCE parameters and uses HTTP Basic
  by default, with form authentication available. DELETE finishes on 2xx or 403, refreshes once
  on 401 and retries 404 and 410. Ingest reads `userPermissionsChange` on our permissions route
  and acknowledges deregistrations after cleanup without storing an item or emitting an event.
  The five confidential endpoints join both credentials as numbered api-only secret pins at
  activation. All seven pins are absent, `CONNECT_PROVIDERS` is empty and the cap is zero.
- **Done.** Addressed B1–B13 and superseded B1's temporary route removal. The receiver stays
  dark. Ingest lists sleep, HRV and both link notices in `CONNECT_GARMIN_PUSH_TYPES`. Daily
  summaries and activities require listing, a named policy in force and user consent from
  2026-12-23. The deployment check rejects either name before that version.
  Ingest commits inbox revisions and outbox events before answering.
  Mixed deliveries retry on capacity or key conflicts. Busy returns 429. Holding advances link
  freshness without scoring. Withdrawal erases affected holds immediately. Remaining holds purge
  14 days from receipt. Updated fixture redaction, edge rules, rotation, verification and rollback.
- **Follow-up 2 checks.** Go formatting, vet, connect and config tests, `make lint`,
  `make cloudrun-check`, the Cloud Run mutation and render suites and Terraform formatting passed.
  The sandbox denied loopback for the full Go run and `bash scripts/tests/premerge_check_test.sh`.
  Ingest and api passed excluding 2 and 15 listener tests respectively. Postgres cases skipped.
  The Terraform Google provider could not start for the guard and IAM tests. Static checks matched
  all seven api-only secrets and both target lists.
- **Open facts.** Confirm the delivery header names for the user id and client id, settle Basic
  versus form on the first connect and confirm the four data envelope keys against recorded shapes.
- **Open.** The owner removes `dailies` and `activities` from Garmin's tools now and re-enters
  both URLs after the PR publishing privacy 2026-12-23 adds them to the list and rolls out.
  **Before PR B merges the owner must set the sensitive HCP variable
  `garmin_push_cidrs`**. There is no default. Use `[]` to deny the prefix while dark. The lead runs
  `cd backend && go test ./...` with loopback and disposable Postgres, then
  `bash scripts/tests/premerge_check_test.sh` and `terraform -chdir=infra/gcp test` from the root.
  CI runs `make smoke`. Before activation the owner checks the privacy
  text against retention and the export gap. Check Cloud Trace after the first test delivery,
  then confirm provisional shapes on the owner's account. RFT-110 replaces the hold.
- **Deploy.** Merge to `main` runs `deploy.yml`, including 0120. No manual service deploy.
  The owner uses only the [targeted commands](../OPERATIONS.md#garmin-direct) before the separate
  activation PR. Plan the five URL containers and bindings first (10 additions, no changes or
  destruction). Stop on any other result. The separate receiver plan should show 4 to add,
  2 to change and 0 to destroy. Supply the actual networks in HCP and the ingest secret before
  enabling deliveries. Pin numbered secret versions and retire the previous slot after 24 hours
  without a match, or seven days for retries to old URLs.
