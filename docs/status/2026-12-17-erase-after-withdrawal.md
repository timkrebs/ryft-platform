## Erasure of an account's health data on request (2026-12-17, migration 0116)

- **PR.** privacy/erase-after-withdrawal (the number follows when the draft is open). The decision file and its D
  number come from the head architect; none is taken here.
- **Done.** `DELETE /v1/admin/users/{id}/health-data` (admin key only, audited) erases what the privacy policy §8
  promises after a withdrawal and a mail to support, without deleting the account. One transaction under the user and
  apply locks, refused with `409 consent_active` while a consent is current, `404` for an unknown account or a short id,
  `200` with counts per group (zeros on a repeat). It erases Apple Health and provider data and what was computed from
  it, check-ins, status periods, RYFT Age, journal, coach state, earlier versions' meals, glucose and meal-photo drafts,
  the coaching enrolment, imported training (sessions, plans, custom exercises only they used; the records of the other
  exercises recomputed with `scoring.PersonalRecords`), and empties drinks and stickers into the tombstone form of the
  app's own delete. It clears sex, manual weight, the learned sleep need and the body weight and load of logged
  sessions. Everything else stays; `erasureTable` in `backend/internal/store/erase_health.go` classifies every table
  with a user column, and a test reads the live schema and fails when a migration adds one without a decision.
  Migration 0116 grants the api `DELETE` on `workout_folds`, the only table the api could not delete from.
  OPERATIONS → Erasure by email is the runbook; Backups step 6 covers a restore. API.md has the route, the
  `consent_active` code (and the mirror's `consentActive`) and a changelog entry.
- **Open.** The decision file (head architect). The privacy text's §8 sentence on the erasure is already in the
  2026-12-17 text; PR #430 describes this behaviour for the training import and hydration. A user who consents again
  gets no history back: a device may upload what it still has. `make smoke` cannot run on this Mac (no container
  runtime) and neither could the Postgres-backed tests: CI's `test` job runs them.
- **Deploy.** Nothing by hand: the merge to `main` runs `deploy.yml`, whose migrate job applies 0116 before the api
  rolls. Check with `gh run list --workflow deploy.yml --branch main --limit 1` and
  `curl -sS -o /dev/null -w '%{http_code}\n' https://api.ryftlab.de/health/ready` (200). The route is used by hand,
  per request, as the runbook says.
