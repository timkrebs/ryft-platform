## Current pilot consent for coaching evaluation cohorts (2026-12-10, D432, migration 0109)

- **PR.** `coaching/evaluation-cohorts-consent` (follow-up to #363, F3).
- **Done.** Each metrics request checks current pilot consent and flag eligibility before computing
  per-account statistics. A committed withdrawal changes the next response. Older API revisions
  that omit the serving policy receive an empty cohort list. The HTTP regression passed locally
  with PGlite providing PostgreSQL over pipes.
- **Open.** CI's Postgres tests and stack smoke need to pass.
- **Deploy.** On merge to main, `deploy.yml` applies migration 0109 and rolls the API.
