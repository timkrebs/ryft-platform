## D424 — A guarded push takes the grant lock before the binding hold (2026-12-09)

Number from the head architect. Merging #350 (D429) into #345 (D423) put two locks on one guardrail attempt.

- **Context.** D429 holds the exact `push_tokens` row `FOR SHARE` from the binding check until APNs answers.
  D423 takes the per-user `lockApply` (the grant lock) in the transport's `BeforeWrite` and releases it after the
  request write. Merged as written, a guardrail attempt would hold the row and then wait for `lockApply`, while
  `DeleteUser` and `mergeUsers` take `lockUser`, `lockApply` and then the `push_tokens` rows. The two notify locks
  are on separate connections of one goroutine, so Postgres cannot see the cycle. An account deletion would wait
  until the notify request's context ended.
- **Decision.** A delivery with a gate (the guardrail) reads the push flag in its check but takes no binding hold
  there. Its `BeforeWrite` gives back any earlier hold, takes the grant lock (grant and quiet hours), then
  `HoldPushBinding`, then reads the guardrail's time window again while both are held. A failed hold releases the
  grant lock and maps to the binding errors. The grant lock ends after the write. The row hold ends when `Send`
  returns, and before a transport retry or a resend's next check. The order is `lockApply`, then the row, as in
  deletion and merge. A delivery without a gate behaves exactly as D429 has it.
- **Form.** The gate is `*writeGate{lock, late}`: `lock` is D423's permit, and `late` re-reads `guardrailMayGo`
  after the hold. That keeps the rule that the binding read is the last blocking call before APNs (quiet hours or
  midnight that begin during the hold stop the send), without asking for `lockApply` twice.
- **Cost, and a blocker for the publish PR.** A guarded attempt uses two connections at once (the grant lock
  outside the slot and the row hold inside it). Notify runs with `DB_MAX_CONNS=2`, so its slot capacity is 1 and
  a guarded attempt can take the whole pool. A same-user transaction that holds the other connection and waits for
  `lockApply` (`ObserveGuardrailPeriod`, `ClaimGuardrail`, `ReleaseNotification`) stalls the instance's queries
  until `PushBindingLockWait` (3 s) gives up. The guardrail is then retried. There is no cross-process deadlock,
  because deletion and merge wait for a bounded time. While 2026-12-08 is in force the guardrail never runs (D422:
  the pilot, including the guardrail push, needs a 2026-12-17 naming grant), so this merge exposes nothing. Before
  the PR that puts 2026-12-17 into force, choose one: (a) take the `FOR SHARE` row hold inside the grant
  transaction, one connection, with the grant lock then held until APNs answers (this amends D423's release after
  the write); or (b) `DB_MAX_CONNS=3` for notify, with a guarded delivery taking two slot tokens.
- **Test.** `TestGuardrailTakesTheGrantLockBeforeTheBindingHold` pins the order on a send and on an expired-token
  resend, and that an unguarded category still holds the binding before `Send`.
