# Review: no recovery without a night (D434)

code-reviewer, read-only, on commit 009c50fc. No blockers.

| # | Finding | Severity | Resolution |
| --- | --- | --- | --- |
| 1 | Without a sleep record the HRV/breathing window is the whole night window (20:00–13:00), so an HRV reading from the evening or morning still counts as a night for a watch charged overnight. | should-fix | Not changed: the brief defines "an overnight HRV" as what the scorer already reads. Documented as a known limit in D434 and SCORING.md; raised to the head architect as a product follow-up (a core window for HRV-only nights). |
| 2 | `BehindHistoryDays`' carried-RHR filter had no test that runs it; reverting it would rescore carried days every 15 minutes. | should-fix | Fixed: Postgres test `TestBehindHistoryDaysLeavesCarriedRHROut`; the string-only check removed. |
| 3 | Changelog copy "the day says why" before the app decodes the field. | should-fix | Fixed: copy says the scores stay empty, without promising a reason on screen. |
| n1 | Awake-only night: `HasNight` true but no `sleep_start` column, so the SQL miscounted it. | nit | Fixed: the SQL reads `details->>'sleep_start'`, set exactly when `HasNight`'s sleep test holds; HasNight's doc names awake segments. |
| n2 | SQL comment named "the first row" for a single-row query. | nit | Fixed. |
| n3 | After a rollback and a roll-forward, rows the old image rewrote keep a higher `baseline_rhr_days`; the behind-check only catches counts too low. | nit | D434 says: rerun the rescore after a roll-forward. |
| n4 | `calibration()` treated a carried RHR as the day's own (`DayRHR`). | nit | Fixed: a carried RHR is not the day's own signal; test added. |

Classes: 1 n/a, 2 today shows `no_night` until the night syncs (documented with `scoring_state`), 3 n/a, 4 push/coach marker fire once on the first recovery as before, 5 n/a, 6 rescore-loop guard now tested, 7 rollback restores recovery; roll-forward reruns the rescore, 8 clean, 9 D434 / 2026.12.4 picked by the lead (free on main and open PRs), 10 copy fixed, German complete.
