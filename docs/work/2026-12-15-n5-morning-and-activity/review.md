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

## Codex adversarial review, round 1 (on 0a2b6dbd, against origin/main)

Verdict: needs-attention. Fix round 1 covers classes 1, 3 and 4, defects and copy; the rest are residuals.

| # | Sev | Class | Finding | New? | Outcome |
| --- | --- | --- | --- | --- | --- |
| C1 | high | 1 | Both new alerts (and the scored morning) send after a withdrawal between the read and APNs, also between two devices. | new (morning: pre-existing) | Fixed: `HoldHealthPushBinding` (lockApply + current consent, per device and resend) for `MORNING_SCORE` and `ACTIVITY_SCORED`; claim kept. Tests: `TestHealthPushesCheckConsentAtTheSend`, `store.TestHoldHealthPushBindingAsNotify`. |
| C2 | high | 4 | A fold or duplicate marking between the list and the claim lets two handlers claim two ids of one activity. | new | Fixed: `ClaimActivity`, the chain check and the insert under lockApply. Tests: `TestActivityClaimRefusedAfterAFold`, `store.TestClaimActivityFollowsTheChainAsNotify`. |
| C3 | high | 8 | Push log lines carry `user_id` from the context (and `device_id`). | pre-existing pattern | Residual: every category logs this way; an account-wide logging decision, not this PR's. |
| C4 | med | 7 | An absent `push.enabled` sends (D416); older app builds lack the four keys. | pre-existing | Residual: D416 is the owner's call; the app's keys must ship before merge (D435 "Not done"). |
| C5 | med | 4 | A lost APNs response releases a claim that may have been delivered. | pre-existing | Residual. |
| C6 | med | 4/6 | A failed tick releases a claim the scored event already deferred to, so the day gets no morning alert. | new | Residual: needs an in-flight state on `notifications_sent` (a schema change); narrow window. |
| C7 | med | 6 | All-device 429/503 consumes the claim. | pre-existing | Residual. |
| C8 | med | 10 | An empty day from a range rescore reads as no-night: "Your day is in" with no data. | new | Fixed: day data required. Test: `store.TestNoNightCandidatesAsNotify`. |
| C9 | med | 6/10 | Quiet hours ending 20:50 leave no tick; a late tick's frozen time. | new | Residual (15-minute tick granularity). |
| C10 | med | 3/6 | A renewed binding after the read settles the whole activity batch with no send. | new | Fixed: the batch stops and gives the claim back. Test: `TestActivityBatchStopsWithoutDevices`. |
| Perf | | | `NoNightCandidates` index | | No index at today's size; 0112 not used (D435 → Index). |

## Codex adversarial review, round 2 (the fix only, `--base 0a2b6dbd`, on ebc6d0be)

Verdict: needs-attention. Fixed only a defect the fix introduced or a privacy issue; no third round.

| # | Sev | Class | Finding | Outcome |
| --- | --- | --- | --- | --- |
| S1 | high | 4 | An announced workout A, then marked a duplicate of B, then folded by a same-source rewrite into A′: B→A is lost with A's row, and B is claimable until scoring re-marks A′. | Residual: the chain model predates the fix; closing it means the fold keeps `duplicate_of` (ingest). Scoring re-marks duplicates before it publishes the refresh, so the window is a refresh already queued. |
| S2 | med | 3/6 | The new release after "no device left" swallows a failed delete; the claim stays. | Residual: the same pattern as every release in `deliverClaimed`. |
| S3 | med | 6 | `ClaimActivity` waits on lockApply with no timeout and can hold notify's connections. | Fixed: `lock_timeout` = `PushBindingLockWait`, `ErrPushBindingBusy`, nothing written, the event is retried. Test in `store.TestClaimActivityFollowsTheChainAsNotify`. |
| S4 | med | 4/6 | A day emptied between the tick's read and its claim still sends "Your day is in". | Residual: seconds-wide window inside one tick. |
| S5 | med | 8 | The morning check's error line carries `user_id`, and only no-night days reach it. | Fixed: "morning check", without the account's fields. Test: `TestMorningCheckErrorLineNamesNoAccount`. |
