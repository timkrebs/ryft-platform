## Erasure of an account's health data, on request and after a withdrawal (2026-12-17, D442, migrations 0116 and 0117)

- **PR.** #432 (`privacy/erase-after-withdrawal`, a draft).
- **Done.**
  - **On request (migration 0116).** `DELETE /v1/admin/users/{id}/health-data` (admin key only, audited) erases what the
    privacy policy §8 promises after a withdrawal and a mail to support, without deleting the account. One transaction
    under the user and apply locks, refused with `409 consent_active` while a consent is current and with a plain `409`
    for an account that never withdrew one, `404` for an unknown account or a short id, `200` with counts per group
    (zeros on a repeat), `?dry_run=1` as on the merge. It erases Apple Health and provider data and what was computed
    from it, check-ins, status periods, RYFT Age, journal, coach state, earlier versions' meals, glucose and meal-photo
    drafts, nutrition targets, own foods and favorites, the coaching enrolment, imported training (the records of the
    other exercises recomputed with `scoring.PersonalRecords`), and empties drinks and stickers into the tombstone form
    of the app's own delete. It clears sex, manual weight, a manual maximum heart rate, the learned sleep need, devices'
    last sync summary and, on logged sessions, the body weight, the load, and where a bodyweight exercise or a body
    weight is involved the volume and the shown targets. `erasureTable` and `erasureColumns` in
    `backend/internal/store/erase_health.go` classify every table with a user column; tests read the live schema.
    Migration 0116 grants the api `DELETE` on `workout_folds`, `nutrition.goal_revisions` and `nutrition.foods` (with row
    policies) and `UPDATE` of `devices.last_sync_summary`.
  - **By itself (D442, migration 0117).** `DELETE /v1/me/consent` sets `erase_due_at` on the rows it revokes when the
    serving `PRIVACY_POLICY_VERSION` or the row's own version is `2026-12-22` or later
    (`model.ErasesHealthDataOnWithdrawal`), and the api runs the same erasure before it answers when a cheap read finds a
    job (40 s, detached, one at a time per instance), still `204` when it fails. The tick step
    `health data erasure` (after the database steps, 25 s, five accounts, the longest-waiting first, a failed job rests for
    an hour, the step fails while a job is overdue) retries. A session save and completion recheck their grant and store no
    body weight or load without it. The merge also refuses a target that was erased and holds no consent. Before any
    rollback below this change pause grants (OPERATIONS). The erasure
    sets `erased_at` in its own transaction and does nothing when no job is pending, so runners erase once; the
    operator's real run marks the jobs done too. A grant with a pending job runs the erasure first, `503` with
    `Retry-After: 30` if it cannot, and records nothing. The admin merge refuses with a plain `409` while either account
    has a pending job. No job for withdrawals made before the policy (no backfill). Metrics `ryft_health_erasures_total`,
    `ryft_health_erasure_pending`, `ryft_health_erasure_oldest_seconds`; the ERROR line `health data erasure overdue`
    after 24 hours. Docs: API.md (consent routes, merge, changelog), OPERATIONS (Erasure by email, Erasure after a
    withdrawal, Backups step 6, which now carries `erase_due_at`), OBSERVABILITY, ARCHITECTURE,
    `docs/decisions/D442-automatic-erasure-after-withdrawal.md`. `scripts/check_api.py` checks that the withdrawal
    emptied the account's sources once the local policy is `2026-12-22` or later.
- **Open.** The privacy text that says a withdrawal erases (version `2026-12-22`) and `PRIVACY_POLICY_VERSION` move with
  another change (PR #431); until then no job is created. The app must say, next to the withdrawal, that the data is
  erased and offer the export first, and must allow at least 45 s for `DELETE /v1/me/consent`. A user who consents again
  gets no history back: a device may upload what it still has. An erasure that needs more than 25 s fails on the tick
  until the operator runs the manual route (Cloud Run ends it at 60 s: expect a `504` for a large account, then check).
  The journal routes have no consent gate: a follow-up. The weekly feedback look is a manual step (OPERATIONS). `make
  smoke` cannot run on this Mac (no container runtime) and neither could the Postgres-backed tests: CI's `test` job runs
  them.
- **Deploy.** Nothing by hand: the merge to `main` runs `deploy.yml`, whose migrate job applies 0116 and 0117 before the
  api rolls. Check with `gh run list --workflow deploy.yml --branch main --limit 1` and
  `curl -sS -o /dev/null -w '%{http_code}\n' https://api.ryftlab.de/health/ready` (200). Nothing erases by itself until
  `PRIVACY_POLICY_VERSION` is `2026-12-22` or later. The manual route is used by hand, per request, as the runbook says.
