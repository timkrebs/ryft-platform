# PR #337 review (2026-12-07, commit 2a00c6af)

## code-reviewer
- **B1 (blocker)** `GET /v1/me` → `store.AIConsents` runs under `withApplyLock` (the lock a whole sync or import
  holds): on a first-day backfill `/v1/me` waits and hits the 15 s timeout. Fix: no lock; `INSERT … ON CONFLICT DO
  NOTHING`, then `SELECT`.
- **S2** `Await` uses the request context: a client disconnect after the write cancels the read, the provider still
  bills, and usage is recorded as 0 (the ceiling leaks). The send window is measured from `admitted_at` while the
  context ends at route start + 33 s, so the model can get less than 20 s. Fix: `Await` on `WithoutCancel` bounded by
  the call's own deadline; the send deadline against the request deadline; a conservative cost when written but no
  usage came back.
- **S3** `StoreRecognitionDraft` and the usage fallback both take the user lock with 2 s budgets: behind a sync both
  time out, the client gets 500 and the spend is lost. Fix: record the global spend outside the user lock.
- **S4** `TestRecognitionFinalCommitFailurePreservesClaim` never tries a second final check. After a commit abort
  `write_started` rolls back while `claimed_at` stays. Fix: test it; state the single-caller guarantee (the `Call` is
  single-use, and a replay never reaches the final check).
- **S5** `TestMealPhotoD2_InFlight` depends on a 750 ms delay. Fix: a release channel in the Recorder.
- **N6** At the deadline, a refusal (flag, ceiling, consent) becomes a counted timeout. Fix: the refusal wins.
- **N7** Re-posting the same health-consent version rotates the `meal_photo` revision. That goes beyond the contract
  (no grant is recorded) and gives an in-flight call a spurious `403 ai_consent_required`. Fix: no rotation on a no-op.
- **N8** The secret must exist before the merge (import block and version pin). Already in the PR body and STATUS.

## security-privacy-reviewer (no blocker for merging dark)
- **S1** Upload memory: about 4 copies of a body up to 5 MiB before the 2 decode slots. 40 parallel uploads on a
  512 Mi instance run out of memory. Fix: an instance upload semaphore before the body is read; fewer copies.
- **S2** The live key sits in `api` while dark. **Lead call: keep the pin at "1"** (the brief requires it). The
  owner keeps the Console spend limit small. Hardening: the key in a type that redacts itself under every fmt verb,
  with a test that formats a struct holding a `Config`.
- **S3** The privacy draft: name the usage counters, the consent history and the quota counters; mark "not kept by
  default" as unverified for counsel; the 2-year flagged retention may make Anthropic a controller; a photo sent
  before a withdrawal is processed but stores nothing; the consent text must name the market too.
- **Note** G3 undercounts on non-200, timeout or a bad envelope. The Console limit is the real backstop: say so in
  OPERATIONS (with S2's conservative estimate).
- **Note** `aigateway/recorder.go` puts `httptest` into the api binary. Move it to `aigatewaytest`; the arch test
  refuses `aigateway.With*` outside tests.
- **Note** `GET /v1/me` locks (= B1).

## Re-verification of 69d41440 (code-reviewer)
All of B1, S2–S5, N6 and N7 are fixed. One minor should-fix: if the usage write itself fails, the handler answers
`503` and the recovered `timeout` draft records no usage, so the global spend undercounts. → Fix round 2 (an estimate
on recovery, the global spend first, a `spend_recorded` flag).

CI round 2 (run 47845004442): all green, including the Postgres, pooler and smoke jobs on their first real run.

## Disposition
A Codex fix round for B1, S2–S6, N6, N7, SR-S1, SR-S2 hardening, and the recorder move. The lead fixes the privacy
draft, OPERATIONS (Console limit), D385 (the single-caller guarantee). N8 and SR-S2's pin are kept.

## Codex r2 (last round) on 4c47518d → fixed in 07b174e2 (D387)
- [high] Withdrawal under a rolled-back API left drafts → 0103 triggers (`consents.revoked_at` erase, invoker;
  `users.consent_rev` rotate, definer for ingest), one SQL erasure function; draft GET checks both consents.
  Test: `TestRecognitionLegacyHealthConsentTransactions` (origin/main SQL verbatim, as ryft_api; ingest update).
- [medium] Beta revoked before send → recheck under the users row lock. Tests: `TestRecognitionClaimRefusesRevokedBetaAccess`,
  `TestMealPhotoD2_BetaRevokedAfterClaim` (zero provider requests).
- [medium] Reservation below settlement → verified bound 7,651 in + 2,048 out at configured prices, no price
  defaults, model allow-list; no bound → 503 before admission. Tests: `TestMealPhotoInputBound`,
  `TestMealPhotoReservationCoversUsageAtEveryCorner`, `TestMealPhotoOpenNeedsVerifiedBound`.
- [medium] Account usage lost on a crash → tick repairs from the settled receipt before pruning. Test:
  `TestRecognitionTickRepairsAccountUsageBeforePruning`.
- [medium] Split nutrient fields → label+unit validated together. Test: `TestParseAnswerNutrientItems`.
- Residual (accepted, D387): the first settlement is final (a late report after a reservation-priced settle over-counts).
- Local: vet, gofmt, go test (Postgres tests skipped: no local DB), lint, check-api-doc, cloudrun-check, pkgmap, gitleaks.
  `make smoke` not runnable (no container runtime): CI.
