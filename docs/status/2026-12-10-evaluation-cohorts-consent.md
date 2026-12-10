## Current pilot consent for coaching evaluation cohorts (2026-12-10, D432, migration 0109)

- **PR.** #367, `coaching/evaluation-cohorts-consent` (follow-up to #363, F3).
- **Done.** Each metrics request checks current pilot consent and flag eligibility before computing
  per-account statistics. A committed withdrawal changes the next response. Older API revisions
  that omit the serving policy receive an empty cohort list. Capture now locks the live pilot flag before
  reading history. The stale-batch regression checks calibration, forecasts and evaluations after removal
  and after readmission (F2). A direct API-role test rejects a non-pilot policy and a drift test compares
  SQL’s naming versions with Go’s (F3). The plan regression measures 165 rows entering `WindowAgg` before
  withdrawal and 150 afterward (F4). All three regressions passed locally on PGlite over pipes and failed
  with their respective checks removed or the consent predicate moved past the window.
  Capture locks the account’s consent revision before reading history so a replacement grant either
  aborts stale capture or waits until capture commits (round 2, A).
  A two-connection regression checks that capture waits for an uncommitted pilot removal, aborts when
  it commits and skips the account on retry (round 2, B).
- **Open.** CI's Postgres tests and stack smoke need to pass.

  **For #363’s D432 file (F1 residual).** The ten-account threshold applies per response, so comparing
  releases before and after a withdrawal or allow-list edit can reveal one account’s contribution.
  The same admin key reads metrics and edits the allow-list, making the releases pseudonymous personal data
  for its holder. D432 defers cross-release suppression because comparing contributor sets would require
  retaining personal data with deletion and export coverage. An N-day window can be defeated by waiting
  N days or by differencing two accounts. A control that holds (calibrated noise or a fixed release
  schedule with frozen membership) needs its own decision.

- **Deploy.** On merge to main, `deploy.yml` applies migration 0109 and rolls the API.
