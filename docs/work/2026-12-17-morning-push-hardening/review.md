# Review: notify morning hardening (D435 → Hardening)

## code-reviewer (read-only), 2026-12-17, on 912ae103

Verdict: needs changes.

| # | Sev | Class | Finding | Outcome |
| --- | --- | --- | --- | --- |
| R1 | major | 4 | `retryGivebacks` runs an unconditional `UPDATE … devices=-1` / `DELETE` later; if the first write did land (error seen after commit) or the claim was retaken (guardrail after withdraw + re-grant), the retry reopens a settled claim → second push. | Fixed: `store.RetryGiveback` touches only `devices = 0 AND sent_at <= failedAt`; guardrail not queued. Tests: `TestRetriedGiveBackNeverReopensANewerClaim`, `store.TestRetryGivebackAndRegrantAsNotify`. |
| R2 | should fix | 8 | The give-back line logs the raw `err` for COACH_GUARDRAIL (D361 / security R2 log only `coach.ErrorAttribute`); guardrail releases were now retried. | Fixed: guardrail goes through `pushError`, not retried; every other give-back logs `coach.ErrorAttribute` (class/SQLSTATE). Test: `TestNotifyLogsNoHealthValuesOrTokens` (allow-list), `TestFailedGiveBackIsLogged…` (no error text). |
| R3 | minor | 10 | `noNight` sends the scored morning with `brief=false`. | Fixed: brief wording as `scored()` computes it. Test: `TestTickSendsTheScoredMorningWithTheBriefWording`. |
| R4 | minor | 7 | push.enabled off deletes a taken-over MORNING_SCORE (held path), as on main. | Residual, documented in D435 (D416). |
| R5 | nit | | The fake writes -1 for "held" while the store's -1 is "undelivered". | Commented in the fake; the fake keeps undelivered in its own set. |

## Codex adversarial review, round 1 (`--base origin/main`, on 912ae103)

Verdict: needs-attention. Log: `codex-review.log` (untracked).

| # | Sev | Class | Finding | New? | Outcome |
| --- | --- | --- | --- | --- | --- |
| X1 | high | 4/6 | A delayed give-back can reopen a newer claim (= R1), also a guardrail's after withdraw + re-grant. | new | Fixed with R1. |
| X2 | high | 1 | Withdraw + re-grant between two devices' holds lets device B get a push queued before the withdrawal; an undelivered morning claim survives withdraw + re-grant. | partly new | Fixed: `HoldHealthPushBinding` pins the first device's grant for the delivery; `NoNightCandidates` skips an undelivered claim older than the current grant. Tests: `TestNewGrantBetweenDevicesStopsTheDelivery`, `store.TestHoldHealthPushBindingAsNotify`, `store.TestRetryGivebackAndRegrantAsNotify`. |
| X3 | med | 4/6 | A lost APNs response (accepted unknown) marks the claim undelivered → a second alert. | pre-existing (C5) | Residual: same as main's release; closing it loses more mornings than it saves (owner's call). |
| X4 | med | 3/6 | 503 on every device, or every binding changed before APNs, settles the morning claim at 0: stranded. | pre-existing (C7) | Fixed for MORNING_SCORE: retried as undelivered. Test: `TestMorningAlertSurvivesAPNsBusyAndChangedBindings`. |
| X5 | med | 2/10 | The day can empty after the post-claim read, before the device hold. | narrowed | Residual: a millisecond window; closing it means reading the day under scoring's write lock. |
| X6 | med | 7 | Absent `push.enabled` sends (D416); a flag-held no-night claim is deleted, so re-enabling reopens it. | pre-existing (C4) | Residual: D416 is the owner's; brief forbids flag changes. |
| X7 | med | 8 | Health push lines carry the account from the context (C3); the give-back line printed the raw DB error. | C3 pre-existing; err new | Raw error fixed with R2; C3 residual (account-wide logging decision). |

## Codex adversarial review, round 2 (the fix only, `--base 912ae103`, on 8676bf30)

Verdict: needs-attention. Log: `codex-review-r2.log` (untracked).

| # | Sev | Class | Finding | Outcome |
| --- | --- | --- | --- | --- |
| Y1 | high | 4 | A give-back whose reply stalls: a takeover lands before notify records `failedAt`, so the retry's `sent_at <= failedAt` matches the newer claim. | Fixed: a generation, not a clock. `ClaimNotificationAt` returns `sent_at`; `RetryGiveback` requires `devices = 0 AND sent_at = gen`; only MORNING_SCORE is retried. Tests: `TestRetriedGiveBackNeverReopensANewerClaim` (takeover at the same clock time), `store.TestRetryGivebackAndRegrantAsNotify`. |
| Y2 | high | 1 | A scored-event retry takes over an undelivered claim after withdraw + re-grant (it bypasses `NoNightCandidates`); the first hold then accepts the new grant. | Fixed: the takeover requires no grant newer than the claim; the first health hold requires a grant no newer than the claim's generation. Tests: `TestUndeliveredMorningIsNotSentUnderANewGrant`, `store.TestRetryGivebackAndRegrantAsNotify`, `store.TestHoldHealthPushBindingAsNotify`. |
| Y3 | high | 1 | A failed device hold returns a nil grant and clears the pin; a re-grant before the next device sends under it. | Fixed: the pin only moves on a successful hold; the fakes return no grant with an error, as the store does. Test: `TestFailedHoldKeepsTheDeliverysGrant`. |
| Y4 | med | 7/10 | A failed flag read for the brief wording sends the readiness number to a brief account. | Fixed: nothing sent, the claim undelivered, `flag_error`. Test: `TestTickWaitsWhenTheBriefWordingCannotBeRead`. |

No third Codex round (as on #386); the round-2 fix is re-verified by a narrow read-only code review below.

## code-reviewer re-verify of round 2 (read-only, on 4529b89a)

Verdict: Y1–Y4 closed; no blocker; one major.

| # | Sev | Class | Finding | Outcome |
| --- | --- | --- | --- | --- |
| V1 | major | 6 | Y2's "a grant newer than the claim" also fires on a policy re-consent, which adds a grant row without a withdrawal (`grantConsent`): the day's morning would be lost. | Fixed: the takeover, `NoNightCandidates` and the first hold test for a withdrawal after the claim (`revoked_at > sent_at`; D319 orders consent events strictly). Tests: `store.TestRetryGivebackAndRegrantAsNotify`, `store.TestHoldHealthPushBindingAsNotify` (re-consent still sends). |
| V2 | minor | 6 | Activity give-backs are no longer retried, only logged. | Accepted: as on `main` (S2); only the morning has a generation to retry against. Documented in D435. |
