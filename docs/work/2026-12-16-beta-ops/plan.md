# Package O: operations before strangers arrive (RFT-235), plan

Brief: head architect, 2026-12-16. Beta wave 2 on 2026-12-29, public beta on 2027-01-12, gate G4 on 2027-01-07.
Numbers from the brief: **D441** (the alert, limit and cost policy). No migration.

## Inventory on origin/main d4f02440 (2026-12-16)

| # | Line | Today | Gap | Closes with |
|---|------|-------|-----|-------------|
| 1 | Alerts to the phone | 6 conditions (cap test `six_conditions_at_most`, D236/D244). Policies 1-5 go to email and the app channel. 5xx > 2 % covers api and ingest, so it also covers sync failures (`sync not applied` is a 503). The event backlog alert fires at 15 min. | Scoring lag is only caught at 15 min, against a 2 min budget. Notify failures: APNs refusals are WARN lines (`apns refused`, notify/service.go:539/545) and never alert. An APNs 403 is final, so no 5xx and no backlog. Instance limits: no alert. Whether `alert_app_channel` is set and reaches the phone isn't visible from the repo. | PR T (Terraform, D441). Owner applies it and sends a test notification. |
| 2 | Scoring-lag budget (median 30 s, worst 2 min) | `score_queue.queued_at`/`scored_at` (24 h retention only); Prometheus histogram not on Cloud Run; `smoke_prod.sh` fails a deploy over 60 s. | No log field; 7 days needs the ingest `sync` / scoring `scored day` join on `request_id`. | PR C: `sync_to_score_ms` on a scoring line. PR D: the owner's measuring command (ryft-logs keeps 14 days). |
| 3 | Rate limits, 429 + Retry-After | Per IP 20/s (burst 50), per user 10/s (sync 2/s, burst 60), Cloud Armor 300/10 s. Every 429 in backend sets Retry-After. | No handler test for feedback (feedback.go:44) or recompute (main.go:752). Cloud Armor's 429 has no Retry-After; API.md:94/281 already tells the app to wait 1 s. | PR C: tests. PR D: the edge exception written down. |
| 4 | Backups + restore drill | Supabase Pro, daily, 7 days, no PITR. Runbook 14a.7 exists. | Never run (STATUS.md:2703). 14a.7 expects schema_version 36 (stale). | PR D: runbook fix. Owner runs it. |
| 5 | Cost ceilings per service, notice at 80 % | One hand-made budget "RYFT 50 EUR" (10/50/90/100 %). Max instances: api 3, ingest 2, scoring 1, notify 1. Meal photo ceiling $150 with an 80 % notice. | No per-service budget and no 80 % rule. D226: Terraform SAs hold no billing rights. | PR D: owner runbook (`gcloud billing budgets create` per GCP service, plus Supabase, Sentry and PostHog caps). |
| 6 | Smoke after deploy, rollback | deploy.yml: services → `make smoke-prod` → EXIT-trap rollback to the previous revisions. OPERATIONS documents it. Run 49812219435 (2026-12-16, #413) passed. | A rollback is not smoked again. | PR D: tick with evidence, plus one line on smoking a rollback. |
| 7 | Sentry releases for 4 services, test error | Release = full GIT_SHA (Dockerfile, deploy.yml:233); `SENTRY_ENABLED=on`. | Nothing creates a release without an event. No test-error path. OPERATIONS:6320 still says "ships off". | PR C: `SENTRY_TEST_EVENT`. PR D: runbook, drift fix. |
| 8 | Deletion + export, throwaway account | `DELETE /v1/me`, the export from GETs + `/v1/me/nutrition-export`; `scripts/check_accounts.py` (throwaway users, delete, 401). | No export check; docstring's INGEST_URL is wrong. | PR C: script. PR D: owner runbook. |
| 9 | Admin: users, feedback, flags | `/admin` tabs Invites, Users, Feedback, Flags (read-only), Audit; `feedback received` → notices (email). | 14a.9 step 3a posts feedback with the smoke token, which gets 403, so its "204" never happens. Delivery never recorded. | PR D: fix the runbook (send from the throwaway account of line 8). Owner runs it. |

## Tickets

**PR T: `infra/beta-alerts` (Terraform + D441).** Codex writes, lead verifies.
- T1: the event backlog policy gets two thresholds: the scoring consumer's subscription(s) over 300 s, every other one over 900 s. Still one condition.
- T2: a new log-based metric `ryft_apns_refusals` (notify, `jsonPayload.message="apns refused"`, label `status` only, never the device or category). A new condition "RYFT · Notify failing": APNs refusals with status 403, 429 or 5xx, at least 3 in 30 min, **or** notify's 5xx at least 3 in 10 min. Critical, both channels.
- T3: a new condition "RYFT · Instances at the limit": a service's instance count at its max scale for 15 min, with max scale read from `deploy/run/<svc>.yaml` by regex, with no second copy. Warning, both channels.
- T4: the cap test becomes eight (D441 states the price). Tests for T1-T3. OBSERVABILITY.md, OPERATIONS "When an alert fires", step-11 counts.
- Criteria: `terraform -chdir=infra/gcp test` green; plan with `-target` shows only adds/in-place changes; no destroy.

**PR C: `ops/beta-hardening` (code).** Codex writes, lead verifies.
- C1: handler tests asserting `Retry-After` on the feedback 429 and the recompute 429.
- C2: scoring logs `sync_to_score_ms` (integer) where `MarkScored` returns ok (compute.go:289). No day, user or health value on the line beyond what ctx already carries. Logcheck allowlist and test updated.
- C3: `SENTRY_TEST_EVENT` (absent or empty = off): when set and Sentry is enabled, each service sends one message `sentry test event` at start, tagged with the service and the label, with no user, request or device data, then flushes. The variable goes from `deploy/run/config.env` (empty) to the four templates, with rows in `check_cloudrun.py`.
- C4: `scripts/check_accounts.py` reads the export GETs before the delete (the routes API.md lists for the export, and `/v1/me/nutrition-export`) and posts one feedback. The docstring's INGEST_URL is fixed.
- Criteria: the gate (lint, vet, test, cloudrun-check, smoke via CI).

**PR D: `docs/beta-ops`.** OPERATIONS: a "Beta launch: operations (RFT-235)" section with the nine lines. For each line: a tick with evidence, or the owner's runbook (O.1–O.n). Fixes 14a.7 (schema_version), 14a.9 (feedback 3a), and Sentry "ships off" at :6320. Status fragment `docs/status/2026-12-16-beta-ops.md`. Doesn't cite D441 (it lands in PR T; decision_refs lint).

## Order, risks, rollback
- T, C and D are on disjoint files except OPERATIONS.md (T: "When an alert fires" and step 11; D: the new section and 14a). Merge T, then C, then D (D's runbook names C's variable).
- Risks: the per-instance limit regex on the YAML drifts → the test reads the same files. An APNs refusal storm from BadDeviceToken (410/400) mustn't page: only 403/429/5xx.
- Rollback: T: revert the PR and apply the same targets. C: revert. `SENTRY_TEST_EVENT` empty = off.

## Needs the owner
Terraform apply of T (targets in the PR body); the alert test notification to the phone; the budgets; the restore
drill; the throwaway-account run (deletion, export, feedback, admin); `SENTRY_TEST_EVENT` set for one deploy and
then emptied; the scoring-lag measurement.

## Machine
The disk had 1.6 GiB free on 2026-12-16 and the Go cache is empty. Watch `df` before `go test ./...`.
