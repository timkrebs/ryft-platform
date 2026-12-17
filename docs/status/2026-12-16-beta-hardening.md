## Beta hardening (2026-12-16)

- **PR.** #418, branch `ops/beta-hardening`.
- **Done.** Handler tests cover the feedback and recompute limits. Scoring logs
  `sync_to_score_ms` once per completed queue entry. The four Cloud Run services
  accept the Sentry startup test switch and use the deployed git SHA as the release. The account check reads exports,
  verifies the synced workout, sends one throwaway feedback report and checks for
  401s after erasure. `CHECK_ACCOUNTS_PAUSE=on` lets the operator inspect the admin
  views and notices before erasure. Enter, EOF, Ctrl-C and SIGTERM during the pause
  proceed to both deletions. Cleanup handles the accounts independently and preserves
  Supabase sign-in when platform erasure could not be confirmed.
  The mocked account tests now run through `make test-scripts` in CI.
- **Checked.** In round 4, `go vet ./...`, the observability tests, `make cloudrun-check`,
  Python compilation and the seven mocked account tests passed. The full app suite needs
  loopback binds, which the sandbox denies. The lead runs `make smoke` before pushing.
- **Open.** The owner runs the throwaway-account check against production
  (OPERATIONS 14b.6) and the Sentry test event (14b.4), both from PR docs/beta-ops.
- **Deploy.** Merge the PR to run `deploy.yml`. Check with
  `gh run list --workflow deploy.yml --branch main --limit 1`. To test Sentry delivery,
  set `SENTRY_TEST_EVENT=on` in a deploy PR, merge it and empty the value in the next deploy PR.
