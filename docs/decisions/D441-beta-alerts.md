## D441 — Cloud Monitoring alerts for the public beta (2026-12-16)

- **Context.** The 2027-01-12 beta needs phone alerts for API and sync failures, scoring lag,
  notify failures and sustained Cloud Run saturation. Failed syncs already return 503. APNs can
  refuse a delivery with 403 even when the notify request succeeds.
- **Eight conditions, one policy each.** Keep uptime probes (1) for reachability and readiness,
  the api and ingest 5xx ratio (2) for elevated request and sync failures, the missing tick (3) for
  stalled scheduled work, dead letters (4) for deliveries that exhaust retries, and Notices (6)
  for feedback and operator events. Tighten backlog (5) to 300 seconds for scoring and keep 900
  seconds for other event consumers. Both thresholds use the push topology and share one condition.
  The 300-second threshold detects sustained scoring lag earlier. The scoring budget is two
  minutes, and this policy evaluates and holds for five minutes each.
- **Notify failing (7, critical).** Alert on three APNs 403, 429 or 5xx refusals in 30 minutes or
  three notify Cloud Run 5xx responses in 10 minutes. APNs 400 and 410 are excluded. The counter
  extracts only the APNs HTTP status from the existing log line. The alert text excludes
  account and device identifiers, health values and log field substitutions.
  As with the 5xx policy in D236, Cloud Run's `request_count` excludes requests that never reach
  a container (for example, when no instance is available), so those pushes stay unacked and
  sustained failures can surface in the backlog (condition 5) or the instance alert (condition 8).
- **Instances at the limit (8, warning).** Alert when a service's active instances reach or exceed
  its template's `maxScale` for 15 minutes. Terraform pins the four thresholds, and a test checks
  them against the YAML annotations. Scoring and notify have `maxScale` 1 with CPU throttling, so
  this fires when their one instance has been active for 15 minutes. If the backlog is growing,
  raise `maxScale` by a config PR. Otherwise, treat it as a burst.
- **Gates and channels.** `alert_app_channel` enables the policies. Each beta policy uses the
  existing email and Google Cloud app channels. Both stay active under the stop line because Pub/Sub
  can still deliver queued work and use instances. The APNs metric follows the other service
  log metrics and exists with alerting off.
- **Monthly price estimates, unverified.** D236's historical $1.50 per condition would be $12
  for eight. Its other reading would be $0.80 at $0.10 per condition, plus $0.35 per million
  returned time series. D244 records a separate unverified reading of charging starting no
  earlier than 2027-09-01 at $0.35 per metric reference in a policy per month and $0.50 per
  million returned points. The two added conditions cost $3.00 a month at D236's $1.50 each, or
  under D244's reading, $1.05 a month for three metric references plus returned points from
  2027-09-01 at the earliest. These estimates depend on the billing model and evaluated series.
- **Beta traffic and spend.** For a few hundred accounts, keep the existing limits. The per-address
  bucket is 20 requests/s per instance with a burst of 50. The per-user bucket is 10 requests/s
  with a burst of 60. Sync has its own 2 requests/s budget with a burst of 60. Cloud Armor's
  general rule allows 300 requests per address per 10 seconds. Its 429 has no `Retry-After`,
  so the app waits one second under the API contract. The owner creates per-GCP-service budgets
  by hand with notifications at 80% and 100% because Terraform has no billing rights (D226).
  Budget notifications do not cap spending. Cloud Run's hard scaling limit is its configured
  `maxScale`.
