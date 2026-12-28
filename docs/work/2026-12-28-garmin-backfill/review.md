# Review round 2 (2026-12-29, follow-up 1 delta: limit secrets, ranking fix, 0132)

database-engineer, code-reviewer, security-privacy-reviewer; read-only. Round 1's items were fixed in 68033d9a.

| # | From | Finding | Decision |
|---|---|---|---|
| B1 | db, code | 0132's backfill UPDATEs run inside the file's transaction, under the ADD COLUMN ACCESS EXCLUSIVE lock, with no index on record_id/origin: long full-table lock on samples and sleep_segments during migrate | blocker. Keep 0132 (the only number given); restrict the backfill to indexable predicates (user_id of processed inbox rows; samples type IN the direct types), `SET LOCAL statement_timeout` so it fails instead of hanging |
| S1 | db | NULL rows' received fallback `created_at` compares apply time with receipt time | use -infinity for NULL rows |
| S2 | db, code | `else if` (direct.go:479-480) skips the sample ranking; an older copy can delete a newer night's breathing/oxygen series | restore `if !stale && len(types) > 0`; test |
| S3 | code | no store test for pre-0132 NULL rows (the pilot's real case) | add |
| S4 | sec | API.md example limits 7/120/60 and the config fixture 30/399/60 look real | use obviously invented values (1/2/3) in docs and fixtures |
| S5 | sec | OPERATIONS and plan rollback still say "empty a limit"; now all-or-none pins | update both |
| S6 | sec | an out-of-range limit value stops the whole api at start (not just the route), and CI can no longer see it | OPERATIONS step: check the value before pinning a version |
| S7 | sec | backfill copies the latest processed inbox version even if that revision was dropped stale | verify against inbox states; test |
| n1 | code | tie on version and receipt now depends on event order (was inbox id) | keep a deterministic tiebreak if cheap |
| n2 | code | garmin-replay `-effect` preview still predicts stale only by finality | not fixed here: #500 changes garmin-replay; note |
| n3 | code | the report's "before" rule is a model of the old SQL; same-summary-id copies only | accepted; stated in the report |
| n4 | db | an old image's upsert keeps an old record_version after a rollback | accepted; rollback note |

Re-verified (database-engineer): B1 and S7 closed. Its remaining should, statement_timeout 60 s → 10 s (per
statement, two UPDATEs), was applied by the lead. S1–S6 and n1 were fixed with tests (backend-engineer); n2 is left
for after #500; n3 and n4 are documented.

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
