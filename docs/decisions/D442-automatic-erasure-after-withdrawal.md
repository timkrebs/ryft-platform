## D442 — Automatic erasure of health data after a withdrawal (2026-12-17)

Amended 2026-12-22 by D458: the first version that erases is `2026-12-23`, which takes the place of the withdrawn
`2026-12-22`.

- **Decision (the owner, 2026-12-17).** When an account withdraws the health-data consent
  (`DELETE /v1/me/consent`), the server erases that account's health data without a request. The list is the one the
  operator's route already erases (`EraseHealthData`, unchanged). The operator's route
  `DELETE /v1/admin/users/{id}/health-data` and the runbook **Erasure by email** stay as the manual path, for a user
  who withdrew under an older text or who writes anyway.
- **A job on the consent row, not the withdrawal's transaction.** Migration 0117 adds `erase_due_at`,
  `erase_attempted_at` and `erased_at` to `public.consents`. The withdrawal sets `erase_due_at` on the rows it
  revokes, in the withdrawal's transaction, so a repeated withdrawal makes no job. The erasure runs after the withdrawal
  committed: on the request (up to 40 s, before the 204), and again from the api's 15-minute tick step
  `health data erasure` for what failed. It is not part of the withdrawal's transaction because a large account takes
  longer than a withdrawal may, and a failing erasure must never undo or delay the withdrawal. The erasure transaction
  takes the usual locks, finds the job under them, erases and sets `erased_at` together, so two runners erase once and
  a failure rolls back both. The consent row is the place because a committed withdrawal always has its job, it needs
  no new table, grant or event, and the restore runbook already carries it. `consents` stays `kept` in the erasure table.
- **Gate: privacy 2026-12-23, by the consent row.** `model.ErasesHealthDataOnWithdrawal` is true for a valid version of
  2026-12-23 or later. A revoked row gets its job when the serving `PRIVACY_POLICY_VERSION` says so **or** the row's own
  `policy_version` does (evaluated in Go, under the apply lock, so an invalid version never passes). The text in force
  today (2026-12-17) tells users that stored data stays until they ask, so merging this deletes nothing before a text
  that says otherwise is in force. A service rolled back to the 2026-12-17 config still erases the withdrawal of a
  consent given under 2026-12-23. `DELETE /v1/me/consent` therefore does not read the serving version: it looks for a
  pending job with a cheap read without locks and runs the erasure on the request only if there is one. Later versions
  keep the behaviour by default. A withdrawal made under an older version never gets a job afterwards (no backfill).
- **Rolling back below this change.** Before the services go to an image older than this change, **pause grants**
  (`consent.grants`, D432). An older image does not know the job: it records a grant next to a pending job, so the
  account has a current consent and a pending job together. The erasure then refuses it (`ErrConsentActive`, reported
  every tick) and never erases, because that would erase data the new consent covers. The way out is a second withdrawal
  by the user, which erases everything and closes the old job too; or the owner closes the stale job by SQL. A withdrawal
  that an older image records has no job; OPERATIONS gives the SQL that finds withdrawals from 2026-12-23 on without one.
- **A re-grant never brings data back.** While an account has a pending job, a grant records nothing
  (`ErrErasurePending`). `POST /v1/me/consent` then runs the erasure and asks again once, on a context of its own (the
  request's 15 s may be spent); if the erasure fails it answers `503` with `Retry-After` (no new code for the app). The
  erasure does not move `consent_rev`, so the same request's revision still passes.
- **Merge.** `MergeUsers` refuses with a plain `409`, also with `force=1` and in the dry run, while either account has a
  pending job (it would move un-erased health data into a consenting account), and when the target has no current
  consent and had an automatic erasure (it would be refilled with data no consent covers). Accounts without a job keep
  the rule of D319.
- **Session writes.** A session save and a session completion recheck the grant that admitted them under the apply lock
  (`SaveSessionUnder`, `CompleteSessionUnder`; taken before the session lock, as the import does). The grant counts as
  lost only when a withdrawal came after it (its row is revoked): a newer grant without a withdrawal does not lose it,
  a withdrawal followed by a new grant does. Without it the session is still saved, but no body weight, muscular load,
  strain or workout link is stored, nor the volume of a session with a bodyweight exercise or a body weight, nor the
  shown target of such a session or exercise (the erasure's own rule, decided before the body weight is dropped; a nil
  target keeps the cleared stored one). That is everything `writeSession` stores that the erasure clears. With consent
  not enforced the writes carry no grant and are unchanged.
- **Journal saves (#435, the follow-up of review row 13).** `PUT /v1/journal/{day}` goes through the write consent gate
  of the Train and recovery writes (`403 consent_required` before the body; `warn` acts as `on`, `off` serves), and
  `PutJournalDayUnder` rechecks the admitting grant under the apply lock as the check-ins do (`requireGrant`: the grant
  must still be the current one), so a save admitted before a withdrawal stores nothing; a new grant admits it again.
  Unlike a session, a journal save is all health data, so it is refused, not stored in part. Like the check-ins it has
  no lock timeout: behind a running erasure it waits for the lock. `GET` stays open.
- **Behavior writes (the follow-up of #435's review).** `POST` and `PATCH /v1/behaviors` store health data too (a custom
  behavior's name and which behaviors are tracked, both erased by the erasure), so they get the same gate and the same
  recheck (`SaveCustomBehaviorUnder`, `SetBehaviorsEnabledUnder`: `lockGrant` first in the transaction; refused, nothing
  stored). `GET /v1/behaviors`, `GET /v1/behaviors/impact` and `DELETE /v1/behaviors/{id}` stay open. Checked against
  the app first (app `main` d8620e79): both writes are one-attempt settings writes (`SettingsWrite`, no outbox), a
  `403` is `SettingsWriteFailure.refused` (the switch goes back, no retry, no reread) and `APIClient` reports the
  `consent_required` gate app-wide as for the journal and Train writes, so a refusal neither stalls a queue nor is
  retried and shows the consent step.
- **Failure.** An inline failure is logged and counted and the answer stays `204`. One inline erasure runs at a time per
  api instance (a busy one leaves the job to the tick; a grant then answers `503`). While a job is pending, a repeated
  withdrawal and a grant wait two seconds at most for the account's lock (`lock_timeout` in their transaction) and then
  answer `503` with `Retry-After`; a first withdrawal, with no job, waits as before. Together they keep repeated requests
  from holding the instance's four database connections behind a running erasure. The tick retries the accounts that waited longest, five at a time, inside 25 s, placed
  right after the database steps so provider steps cannot starve it. A job whose try failed less than an hour ago is left
  alone, except the first retry after the withdrawal's own inline try (a try within two minutes of the due time does not
  count). The step fails while any job is older than 24 hours, also on a tick that tried nothing, so the tick alert
  (policy 3, tick missing, after three ticks) opens and stays open; such a job also writes an ERROR line
  `health data erasure overdue`. A job that cannot finish by itself is run with the operator's route.
- **The manual route is cut at 60 s.** Cloud Run ends a request after 60 s (`timeoutSeconds` in `deploy/run/api.yaml`),
  so the operator's route on a large account can answer `504` even though its own limit is 2 minutes. The erasure is one
  transaction: it may be cut, with nothing half done, or finish. Check the pending query and the audit before repeating.
- **Feedback.** Feedback stays with the account (the privacy text says so), except entries with health details, which a
  server cannot recognise. The operator reads the feedback of accounts erased since the last look once a week and
  deletes what holds health details (OPERATIONS, section "Erasure after a withdrawal (automatic)").
- **Rollback and restore.** An older api revision ignores the new columns, so a job stays pending and runs when a newer
  revision serves again (see the grants pause above). The columns stay (additive migration). A restore brings the marks
  with the consent rows, and the Backups step 6 block sets them again on the reapplied withdrawals (migrate first, matching
  rows by id and account, services closed until it has run).
- **Risk we accept.** An erasure that needs more than 25 s fails on the tick until the operator runs it with the manual
  route. For the beta's account sizes this is not expected.
