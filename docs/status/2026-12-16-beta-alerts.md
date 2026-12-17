## Alerts for the beta (2026-12-16, D441)

- **PR.** #417, `infra: alerts for the beta (D441)`, branch `infra/beta-alerts`.
- **Done.** The scoring backlog threshold is 300 seconds, and the other event subscriptions stay
  at 900 seconds. Notify failures and sustained active instance limits use both channels.
  The alerting cap is eight, and the two new policies monitor internal work under the stop line.
  The APNs log metric extracts only HTTP status. Terraform pins the instance limits, with the
  Cloud Run YAML comparison in the test. Terraform formatting, `make docs-check` and
  `git diff --check` passed. The isolated Terraform test passed for the current limits and rejected
  a changed value, a missing annotation and a service missing from the map.
- **Checked.** `terraform validate` and `terraform test` (99 passed), `make lint`, `go vet`, `go test`
  and `make cloudrun-check` passed locally. `make smoke` runs in CI (no container runtime here).
- **Open.** The owner's targeted apply below, then OPERATIONS 14b.1 (PR docs/beta-ops), where the test
  notification is sent to the phone. After the apply, check that `ryft_apns_refusals` shows points
  once notify refuses a push and that the two new policies evaluate without errors (Monitoring → Alerting).
- **Deploy.** After merge, the owner runs the targeted plan from the repository root.

  ```bash
  git switch main && git pull --ff-only
  terraform -chdir=infra/gcp plan -out=beta-alerts.tfplan \
    -target='google_logging_metric.apns_refusals' \
    -target='google_monitoring_alert_policy.promql["notify-failing"]' \
    -target='google_monitoring_alert_policy.promql["instances-at-limit"]' \
    -target='google_monitoring_alert_policy.promql["push-backlog"]'
  ```

  With the app channel set and the existing policies applied, expect three additions, one in-place
  update and zero destroys. Check both channels on the new policies before applying the saved plan.

  **Stop if** the plan destroys anything or changes any resource outside those four addresses.
  A full untargeted plan is unnecessary for D441 and must not be applied. An incomplete HCP
  `nutrition_etl` variable previously produced a plan to destroy the nutrition ETL job
  ([Before any full apply: the nutrition ETL stays](../OPERATIONS.md#before-any-full-apply-the-nutrition-etl-stays)).

  ```bash
  terraform -chdir=infra/gcp apply beta-alerts.tfplan
  rm infra/gcp/beta-alerts.tfplan
  ```

  Verify the policies and log metric directly in Cloud Monitoring and Cloud Logging. The targeted
  apply can leave Terraform outputs that depend on untargeted resources stale.

  ```bash
  gcloud alpha monitoring policies list --project=ryftlab-prod --format='value(displayName)' | sort
  gcloud logging metrics describe ryft_apns_refusals --project=ryftlab-prod \
    --format='value(name,labelExtractors)'
  ```

  With alerting on and the tick running, expect these eight policy names. Under the stop line,
  expect seven, with `RYFT · Tick missing` absent.

  ```text
  RYFT · 5xx over 2 % (api, ingest)
  RYFT · Dead letters held
  RYFT · Event backlog over 5 minutes (scoring) or 15 minutes (others)
  RYFT · Instances at the limit
  RYFT · Notices: feedback, admin access, connections
  RYFT · Notify failing
  RYFT · Tick missing
  RYFT · Uptime check failing
  ```

  `ryft_apns_refusals` should show only the `status` label extractor. Then run the targeted re-plan
  and expect "No changes".

  ```bash
  terraform -chdir=infra/gcp plan \
    -target='google_logging_metric.apns_refusals' \
    -target='google_monitoring_alert_policy.promql["notify-failing"]' \
    -target='google_monitoring_alert_policy.promql["instances-at-limit"]' \
    -target='google_monitoring_alert_policy.promql["push-backlog"]'  # No changes
  ```

  **Stop if** the targeted re-plan reports any changes.
