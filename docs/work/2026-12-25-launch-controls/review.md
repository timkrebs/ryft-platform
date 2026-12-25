# Review, round 1 (head 1d3a3ba1)

Reviewers: code-reviewer (CR), security-privacy-reviewer (SEC), sre (SRE). Owner of the fix: W = worker agent
(T3b), R = request-path agent (T3a), L = lead, O = open for the owner.

| # | Sev | Where | Finding | Fix | Owner | State |
|---|---|---|---|---|---|---|
| CR1 | blocker | cmd/api/coaching.go:322, 0047 purge_wearable | held wearable inbox rows purged after 7 days (due_at never moves while held) | redefine purge_wearable in 0124: skip pending rows of blocked accounts; under a connections pause purge only completed rows | W | fixed 968527b5, re-verified |
| CR2 | blocker | cmd/ingest/connect.go:663-668 | held provider_inbox rows expire on the first tick after the hold ends (age counts the hold) | the hold time never counts toward expiry; test expects the row processed | W | fixed 968527b5, re-verified |
| CR3 | should | cmd/api/train.go:587 | complete repeat says already stored even when ended_at/bodyweight change | header only when equal | R | fixed 3280d7e8, re-verified |
| CR4 | should | cmd/scoring/main.go:257 | >100 failing deferred rows stall the drain; len(failed) grows in loop | page past failures, drop IsBad rows | W | fixed 968527b5, re-verified |
| CR5 | nit | meal_photo_routes.go:57 | blocked + granted + no attest token → app_attest_required | document the exception in API.md | R | fixed 3280d7e8, re-verified |
| CR6 | nit | 0009 | ingest's table-wide UPDATE on users covers blocked_at | state in D469 | L | fixed 9ea9298a |
| CR7 | nit | connect callback | callback can complete a connection for a blocked account | block check in the callback | R | fixed 3280d7e8, re-verified |
| SEC1 | should | cmd/scoring/main.go:153-180 | deletion-driven rescore deferred for blocked → scores from erased data kept | deletion events pass the block (score only, never announce) | W | fixed 968527b5, re-verified |
| SEC2 | should | cmd/api/controls.go:38,103 | the training export is built from GET /v1/sessions; block screen can't read GET /v1/me | narrow path gains GET /v1/me and the reads the documented exports are built from (lead's call, owner-reversible) | R | fixed 3280d7e8, re-verified |
| SEC3 | should | cmd/ingest/main.go:233 | Apple Health deletions in a sync page refused for blocked | a deletions-only page is admitted for a blocked account; anything else 403, nothing stored | R | fixed 3280d7e8, re-verified |
| SEC4 | should | store/inbox.go:383 | raw partner payloads kept without limit during a block | not done: the owner's "never delete because of a block" wins; privacy text question | O | open |
| SEC5 | nit | 0124:32 | scoring_deferred not cleared on withdrawal | delete in the withdrawal transaction | W | fixed 968527b5, re-verified |
| SEC6 | nit | runbook | block reason outlives deletion in admin_audit | runbook: no personal data at all in the reason | L | fixed 9ea9298a |
| SEC-P | O | privacy text | the block is a new purpose (Art. 6(1)(f)): a sentence in the privacy text + terms, PRIVACY_POLICY_VERSION bump | before the first production block | O | open |
| SRE1 | should | controls.go:220,145 | unknown 503 marked expected, Warn only | expected only for paused; unknown logs Error | R | fixed 3280d7e8, re-verified |
| SRE2 | should | controls.go:47,139 | pool of ~4, 3 s budget → 503 unknown storm under a slow DB | read pauses in the EnsureUser query, or the request's own budget | R | fixed 3280d7e8, re-verified |
| SRE3 | should | cmd/scoring/main.go:137,203 | one deferred row per sync; no backlog gauge | coalesce per user; gauge oldest deferred row; alert later | W (+O alert) | gauge fixed 968527b5; alert open |
| SRE4 | should | infra/gcp/alerts.tf | 5xx alert fires during a planned pause | log-based metric to subtract (Terraform, owner's); runbook snooze | O | open |
| SRE5 | should | deploy.yml | merge during a pause fails smoke-prod and rolls back | preflight step (later); runbook rule | O | open |
| SRE6 | nit | 0124:11 | lock_timeout 5s | 2s | W | fixed 968527b5, re-verified |

# Re-verify (head 9ea9298a, code-reviewer)

All rows above fixed. New:

| # | Sev | Finding | Fix | Owner | State |
|---|---|---|---|---|---|
| R2-1 | should | cmd/scoring/main.go:152,183 erasing() lets every session edit and disconnect past a scoring pause | pause bypassed only by events that erase data | W | open |
| R2-2 | doc | drained events never send their pushes; API.md:386 silent on it | API.md scoring row | L | fixed |
| R2-3 | doc | API.md:427 says block before App Attest for every route; ingest sync differs | API.md block paragraph | L | fixed |
| R2-4 | nit | connect_launch_db_test.go:56 fixed date goes stale | relative date | W | open |
