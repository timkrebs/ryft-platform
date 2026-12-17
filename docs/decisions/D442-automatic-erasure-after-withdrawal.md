## D442 — Automatic erasure of health data after a withdrawal (2026-12-17)

- **Decision (the owner, 2026-12-17).** When an account withdraws the health-data consent
  (`DELETE /v1/me/consent`), the server erases that account's health data without a request. The list is the one the
  operator's route already erases (`EraseHealthData`, unchanged). The operator's route
  `DELETE /v1/admin/users/{id}/health-data` and the runbook **Erasure by email** stay as the manual path, for a user
  who withdrew under an older text or who writes anyway.
- **A job on the consent row, not the withdrawal's transaction.** Migration 0117 adds `erase_due_at`,
  `erase_attempted_at` and `erased_at` to `public.consents`. The withdrawal sets `erase_due_at` in the statement that sets
  `revoked_at`, only on the rows it revokes, so a repeated withdrawal makes no job. The erasure runs after the
  withdrawal committed: on the request (up to 45 s, before the 204), and again from the api's 15-minute tick step
  `health data erasure` for what failed. It is not part of the withdrawal's transaction because a large account takes
  longer than a withdrawal may, and a failing erasure must never undo or delay the withdrawal. The erasure
  transaction takes the usual locks, finds the job under them, erases and sets `erased_at` together, so two runners
  erase once and a failure rolls back both. The consent row is the place because it is written by the same statement
  as `revoked_at` (a committed withdrawal always has its job), it needs no new table, grant or event, and the restore
  runbook already carries it. `consents` stays `kept` in the erasure table.
- **Gate: privacy 2026-12-22.** `model.ErasesHealthDataOnWithdrawal` is true for a valid version of 2026-12-22 or later,
  read from the serving `PRIVACY_POLICY_VERSION`. The text in force today (2026-12-17) tells users that stored data stays
  until they ask, so merging this must delete nothing before a text that says otherwise is in force. Later versions
  keep the behaviour by default. A withdrawal made under an older version never gets a job afterwards (no backfill).
- **A re-grant never brings data back.** While an account has a pending job, a grant records nothing
  (`ErrErasurePending`). `POST /v1/me/consent` then runs the erasure and asks again once; if the erasure fails it
  answers `503` with `Retry-After` (no new code for the app). The erasure does not move `consent_rev`, so the same
  request's revision still passes.
- **Merge.** `MergeUsers` refuses with a plain `409`, also with `force=1` and in the dry run, while either account has a
  pending job: it would move un-erased health data into a consenting account.
- **Failure.** An inline failure is logged and counted and the answer stays `204`. The tick retries the accounts that
  waited longest, five at a time, inside 25 s, placed right after the database steps so provider steps cannot starve
  it. A failing step fails the tick, which is the existing alert (policy 3, tick missing, after three ticks). A job
  older than 24 hours also writes an ERROR line `health data erasure overdue`. A job that cannot finish by itself is run
  with the operator's route.
- **Feedback.** Feedback stays with the account (the privacy text says so), except entries with health details, which a
  server cannot recognise. The operator reads the feedback of accounts erased since the last look once a week and
  deletes what holds health details (OPERATIONS, section "Erasure after a withdrawal (automatic)").
- **Rollback.** An older api revision ignores the new columns, so a job stays pending and runs when a newer revision
  serves again. The columns stay (additive migration). A restore brings the marks with the consent rows, and the
  Backups step 6 block sets them again on the reapplied withdrawals.
- **Risk we accept.** An erasure that needs more than 25 s fails every tick until the operator runs it with the manual
  route (2 minutes). For the beta's account sizes this is not expected.
