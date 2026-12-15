# Review: PR #386 (RFT-116, D435)

code-reviewer (read-only), 2026-12-15, on 14fea601.

| # | Severity | Finding | Outcome |
| --- | --- | --- | --- |
| R1 | major | `bindingSkipped` logged the raw claim category, which carries the workout id for `ACTIVITY_SCORED`. | Fixed: `categoryLabel`, with a log test. |
| R2 | minor | Consent is read once per tick or event, not again before each APNs send of a multi-workout loop. | Open follow-up. The window is the loop's duration. Existing pushes have no gate at all. |
| R3 | minor | `NoNightCandidates` filters `daily_scores` by `day` without an index, and loads tokens before the local-hour filter. | Open follow-up. Fine at beta size. Add a partial index on `day` where `recovery IS NULL` if the tick gets slow. |
| R4 | nit | Per-workout claims are never pruned. They are the fold dedup's memory, and they go with the account (`DELETE FROM notifications_sent` on deletion). | Intended. |

Checked and sound: the CTE (one recursive reference), the grants, claim before send, release only when nothing was
delivered, the time zone window, and the deferral precedence in `refresh`.
