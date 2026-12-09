# PR #345 review: merge of #350 (D429) into the guardrail gate (D423), D424

Reviewer: code-reviewer (read-only), 2026-12-09. The writer was backend-engineer, because Codex couldn't be invoked in the headless session.

## Findings

| # | Severity | Finding | Disposition |
|---|---|---|---|
| 1 | major | `service.go` ~434–447, `store/push.go` 286–306, `config.go` 244–246: notify runs with `DBMaxConns = 2`, so D429's slot capacity is 1. A guarded attempt holds connection A (the grant lock) and asks for B (the row hold). A concurrent same-user transaction that holds B and waits for `lockApply(U)` (`ObserveGuardrailPeriod`, `ClaimGuardrail`, `ReleaseNotification`) stalls the instance's pool until `PushBindingLockWait` (3s), and the guardrail is then retried. A long `lockApply` holder makes other pushes defer while the guardrail holds the only slot. There is no cross-process deadlock: deletion and merge wait for a bounded time. D424's "one connection free" was wrong. | **Blocker for the publish PR, not for this merge.** While 2026-12-08 is in force the guardrail never runs: the pilot, including the guardrail push, needs a 2026-12-17 naming grant (D422). D424 is corrected and names the fix options: one transaction for the grant lock and the row hold, or `DB_MAX_CONNS=3` with two slot tokens per guarded delivery. |
| 2 | minor | `lockorder_test.go` doesn't cover `releaseBinding()` at the top of `beforeWrite` (the transport's `GotConn`-twice retry, `apns.go` 275–280). It also doesn't check that the permit is released on a failed hold or a `late` refusal (the fake's permit is a no-op). | Fixed in this PR (round 4b). |
| 3 | minor | `service.go` 458–465: guarded binding, consent and `late` refusals come back from `Send` and count `apns_responses{label="error"}` although no request was sent. | Fixed in this PR (round 4b). |
| 4 | nit | `service.go` 358: "one pool slot covers all holds" leaves out the guarded grant connection. | Fixed with 3. |

Checked and sound: the lock order on send, `BeforeResend` and the transport retry; no leaks on any error path; both parents' behaviour is preserved (D416, D429, the `ErrConsentRequired` claim handling, `binding_deferred`, `retryServerErrors`, `stopped`); no assertion was weakened; and the order test fails on the reversed order.
