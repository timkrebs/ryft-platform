# #276 round 3: review (2026-11-29)

Scope (architect): Codex's third-pass findings 2, 3, 4 and 6 fixed in code; findings 1 and 5 bounded in D320; no further code round.
Tests: d62768f (red first). Fix: the commit after it.

## code-reviewer: no blockers
- nit `merge.go`: `withdrawn` is reported even when `from` has no active grant; `none` is the honest answer there. → **fixed** (lead).
- nit: in `inbox_consent_grant_test.go`, only `TestInboxRegrantAfterClockStep` is red on 10673cd for the stated reason.
  `TestInboxRowWithoutGrantKeepsTheTimeRule` is red there only for the missing column; the others are guards. → noted in the report.
- nit `push.go:48`, `store.go:410`: `UPDATE … RETURNING userColumns` can still mix snapshots. This is harmless:
  `ConsentRev` is never served, and the grant's CAS takes it from EnsureUser. → D320 leftover.
- Sound: EnsureUser re-read, DeleteUser lock order (no reverse lockApply→lockUser path), merge cases, every
  provider_inbox writer, 0074 safety and grants, and the test waits (per-database pg_stat_activity filter, 10 s deadline).

## security-privacy-reviewer: no blockers
- should-fix: the detection query in `STATUS.md` misses a legacy grant that waited on lockApply behind a new-revision
  withdrawal (old `granted_at = now()` is the transaction start, before `revoked_at`). → **fixed**: `g.id > r.id`,
  `granted_at` within ±2 min.
- should-fix `merge.go`: a merge into a `to` with an active grant keeps it even when `from` withdrew more recently.
  This behaviour predates the round, and Codex did not raise it. → **D320 leftover** with an operator rule: read
  `from`'s consent in the dry run and do not merge until the user grants again.
- nit `direct.go`: rows without a binding (pre-0074, or written by a rolled-back ingest) keep the time rule, and with
  it the old clock-step revival. → D320 says so.
- nit: re-run the cutover check after a revert past #276 too. → STATUS.
- Sound: (b) the `withdrawn` outcome, (c) the binding by `consents.id` and the safe-side stale binding, (d) the ≤ 60 s
  bound (`timeoutSeconds: 60`, 100% switch, `r.Context()`), and (e) the grants (0042, 0017). No new processor.
