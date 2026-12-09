## Smoke decodes every sync page response (2026-12-09)

- **PR.** `ci: smoke decodes every sync page's response` (branch `ci/smoke-decode`).
- **Done.** Smoke requires HTTP 200 and decodes the required SyncResponse fields before sending the
  next gzipped page. This catches responses that would prevent the app from committing its anchor
  even when ingest stored the page and scoring succeeded. Failures identify the page and show a
  redacted response body.
  - `test_good_pages_pass` checks both uploads. `test_empty_200_fails`, `test_truncated_200_fails`
    and `test_other_2xx_fails` check that a bad first response stops the second upload.
  - `test_missing_field_fails` checks the field path on page two. `test_failure_body_is_redacted`
    checks both the full bearer and its bare key.
- **Open.** Per-stream paging remains open from Codex’s other finding on #353.
- **Deploy.** The merge deploys main as usual through `deploy.yml`. No migration or service change.
