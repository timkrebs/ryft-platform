## Beta hardening (2026-12-16)

- **PR.** Pending on branch `ops/beta-hardening`.
- **Done.** Handler tests cover the feedback and recompute limits. Scoring logs
  `sync_to_score_ms` once per completed queue entry. The four Cloud Run services
  accept an optional Sentry startup test label. The account check reads exports,
  verifies the synced workout, sends one throwaway feedback report and checks for
  401s after erasure. `CHECK_ACCOUNTS_PAUSE=on` lets the operator inspect the admin
  views and notices before erasure. Enter, EOF and Ctrl-C all proceed to both
  deletions. Python compilation and a mocked run of these paths passed.
- **Checked.** `make lint`, `go vet ./...`, `go test ./...` (the Postgres tests skip locally)
  and `make cloudrun-check` passed. `make smoke` and the script tests run in CI.
- **Open.** The owner runs the throwaway-account check against production
  (OPERATIONS 14b.6) and the Sentry test event (14b.4), both from PR docs/beta-ops.
- **Deploy.** Merge the PR to run `deploy.yml`. Check with
  `gh run list --workflow deploy.yml --branch main --limit 1`. To test Sentry delivery,
  set `SENTRY_TEST_EVENT=beta-check.1` in a deploy PR, merge it and clear the label
  in the next deploy PR.
