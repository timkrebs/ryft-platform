# Review round 1 (2026-12-28)

code-reviewer and security-privacy-reviewer, read-only, on the uncommitted worktree diff. No blockers.

## Should fix (→ owner)
| # | From | Finding | Owner |
|---|---|---|---|
| R1 | code | Repeat guard counts only `accepted`; `unknown_outcome` (maybe queued) and `provider_duplicate` must count too (`cmd/api/garmin_backfill.go:221`) | backend |
| R2 | code | check_cloudrun accepts limits the api refuses at start (MAX_DAYS ≤ 399, SPACING ≤ 86400 in `internal/config/connect.go`): a red deploy | gitops |
| R3 | code | T2 lacks the purged-inbox-row path (older nights = rows gone after 30 days): stored as new, replaced in place, never summed, day queued; HRV test doesn't assert the queued day | backend |
| R4 | sec | Two concurrent requests both reach the provider: audit row is written after the answer (`garmin_backfill.go:215-235`) | backend |
| R5 | sec | A failed audit write after `accepted` disables spacing/repeat (`cmd/api/audit.go:72`) | backend |
| R6 | sec | No test that consent/permission withdrawn between `accepted` and arrival stops the delivery | backend |

## Nits
- code: a GET may be resent by net/http on a reused connection; `sent` must only ever go true (`provider.go` Backfill).
- code: the refusal table test should assert every later check is null (`garmin_backfill_test.go:296`).
- sec: CLI accepts `http://` for any host (`cmd/garmin-backfill/main.go:115`): allow http for localhost only.
- sec: `changeTimeInSeconds` in the new ingest test is a field name already on main in push fixtures; keep via the existing helper.
- sec: privacy text vs. asking the provider to re-send: owner question (Needs you).

## Checked sound
Check order, consent re-check before the call, no inline refresh, no connection write, half-open DST chunking,
redirects off, bounded drain, status mapping, client stop and exit codes, key-only route, api-only secrets/pins,
nothing of the provider in diff/logs/answers.
