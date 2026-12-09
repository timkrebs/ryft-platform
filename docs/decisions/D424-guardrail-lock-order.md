## D424 — A guarded push takes the grant lock before the binding hold (2026-12-09)

Number from the head architect. Merging #350 (D429) into #345 (D423) put two locks on one guardrail attempt.

- **Context.** D429 holds the exact `push_tokens` row `FOR SHARE` from the binding check until APNs answers.
  D423 takes the per-user `lockApply` (the grant lock) in the transport's `BeforeWrite` and releases it after the
  request write. Merged as written, a guardrail attempt would hold the row and then wait for `lockApply`, while
  `DeleteUser` and `mergeUsers` take `lockUser`, `lockApply` and then the `push_tokens` rows. The two notify locks
  are on separate connections of one goroutine, so Postgres cannot see the cycle. An account deletion would wait
  until the notify request's context ended.
- **Original decision.** A delivery with a gate (the guardrail) reads the push flag in its check but takes no binding hold
  there. Its `BeforeWrite` gives back any earlier hold, takes the grant lock (grant and quiet hours), then
  `HoldPushBinding`, then reads the guardrail's time window again while both are held. A failed hold releases the
  grant lock and maps to the binding errors. The grant lock ends after the write. The row hold ends when `Send`
  returns, and before a transport retry or a resend's next check. The order is `lockApply`, then the row, as in
  deletion and merge. A delivery without a gate behaves exactly as D429 has it.
- **Original form.** The gate is `*writeGate{lock, late}`: `lock` is D423's permit, and `late` re-reads `guardrailMayGo`
  after the hold. That keeps the rule that the binding read is the last blocking call before APNs (quiet hours or
  midnight that begin during the hold stop the send), without asking for `lockApply` twice.
- **Cost.** Option (a) resolves the pool stall before publication. A guarded attempt uses one connection and
  holds the grant lock for the APNs round trip. Notify keeps `DB_MAX_CONNS=2` and a slot capacity of 1.

### Amended 2026-12-09

- Option (a) takes `lockApply`, checks the admitting grant and the time window, holds the exact binding row
  `FOR SHARE`, then reads the live push flag. All three database checks use one transaction inside the
  `PushBindingSlot`. The time window is checked again after the row and flag reads.
- Both locks are held until APNs answers or the transport fails. This amends D423's release after the request
  write. Each `BeforeWrite` gives back any previous hold and reads the flag in the new transaction. An
  expired-token resend also releases the previous transaction before preparing the next attempt.
- Once a request is in flight, a same-user observer waits at most for that attempt's APNs round trip. The
  sender already has its connection, so there is no cycle with an observer on the second connection. That
  connection is available for ordinary queries whenever another operation has not taken it.
- `TestGuardrailTakesTheGrantLockBeforeTheBindingHold` covers the send, both retry paths and the unguarded hold.
  `TestGuardrailTransportRetryHonorsPushKillSwitch` covers disabling push between transport attempts.
  `TestGuardrailHoldsGrantAndBindingUntilAPNsResponse` checks the hold through the response.
  `TestGuardedPushBindingKeepsAConnectionForNotify` checks the two-connection pool and the live flag in PostgreSQL.
