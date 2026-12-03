# B2 review (RFT-144)

## Required tests

Each B2 test named in D362–D365 maps to a test. Tests marked (pg) need `RYFT_TEST_POSTGRES_URL` and skip without
it; CI's Postgres 17 job is their first run.

| Contract test | Test |
| --- | --- |
| D362 table, one row per line of plan 15.4 | `internal/plus` `TestEntitlementRulesD362` (rows decided in the store name their test, D377) |
| D362 rule 5: a free and a Plus account are equal outside `plus`; `May` called by nothing but its tests | `TestPlusSandboxAllowlistAndReadIsolation` (pg), `internal` `TestPlusIsOnlyUsedByAPI`, `TestMay` |
| D362 privacy: price, currency, storefront and JWS absent from every committed row, outbox paused | `TestPlusWebhookCommitPrivacyAndProcessing` (pg) |
| D362 literal fixtures typed; codes match constants and the Swift enum | `TestAPIDocExamples`, `TestAPIDocErrorCodesMatchCode`, `TestSchemaSnapshots` |
| D363 verifier: test chain, wrong root, chain of two, expired leaf, valid at `signedDate`, bad signature, bundle, environment, product, `alg: none`, P-384, limits, markers, future date, foreign intermediate | `TestVerifiedTransaction`, `TestForeignIntermediateUnderThePinnedRoot`, `TestAppleRoot`, `TestAppleRootTamper` |
| D363 wrong kind on each route; `DID_RENEW` without renewal `bundleId` extends Plus; renewal environment mismatch (`invalid` / `422`) | `TestKindsAndRenewalIdentity`, `TestPlusWebhookCommitPrivacyAndProcessing` (pg), `TestPlusWebhookInvalidUnknownDBAndLogPrivacy`, `TestPlusTransactionsVerifyAndStoreBeforeOwnerAnswer` (pg) |
| Webhook situations (400 nothing stored, invalid, duplicate, stale, 503, 413, unknown type, unknown fields) and no IDs in logs | `TestPlusWebhookRefusals`, `TestPlusWebhookInvalidUnknownDBAndLogPrivacy`, `TestPlusWebhookCommitPrivacyAndProcessing` (pg) |
| D364 allow-list, removal, rollout only, production unaffected, `accept` refused on Cloud Run, `allowlist` pinned | `TestEntitlementRulesD362`, `TestListedIgnoresRolloutAndEnabled`, `TestPlusSandboxAllowlistAndReadIsolation` (pg), `TestPlusSandboxCloudRun`, `scripts/tests/check_cloudrun_test.sh` |
| D365 token route: stable v4, `404` off, upper case | `TestPlusTokenAndAtomicBinding` (pg), `TestPlusTransactionsVerifyAndStoreBeforeOwnerAnswer` (pg) |
| D365 rule 1: later purchase moves, old re-signed never moves back, concurrent binds one owner | `TestPlusTokenAndAtomicBinding` (pg) |
| D365 unbound fixture from two accounts: both `409 plus_unlinked` | `TestPlusTransactionsVerifyAndStoreBeforeOwnerAnswer` (pg) |
| D365 no history (refunded, `503`, resend still `503`, later notification confirms, fresh purchase) | `TestPlusNoHistoryAndProvisionalExpiry` (pg), `TestPlusPerPeriodD365` (pg) |
| D365 confirmation per period (T1/T2) | `TestPlusConfirmationPerPeriod` (pg), `TestPlusPerPeriodD365` (pg) |
| D365 provisional expiry (unavailable `503`, grace, expired) | `TestPlusNoHistoryAndProvisionalExpiry` (pg) |
| D365 order of answers, one row per step, unbound `FAMILY_SHARED` `200`, unconfirmed other account `409` | `TestTransactionAnswerOrderD365`, `TestPlusTransactionsVerifyAndStoreBeforeOwnerAnswer` (pg) |
| D365 support's link (i)–(iv), `501` without key, order ID never logged | `TestPlusSupportLinkOwnershipTimeoutResumeAndReconcile` (pg), `appstoreapi` `TestServerAPI` |
| D365 key pinned in `deploy/run` | `scripts/tests/check_cloudrun_test.sh`, `infra/gcp/tests/iam.tftest.hcl` |
| Admin grant, revoke, unbind, key-only | `TestPlusGrantValidation`, `TestPlusAdminGrantReplacementRevokeAndUnbind` (pg), `TestAdminRoutesAreClassified` |
| Deletion, merge, export | `TestDeleteUserCoversEveryUserKeyedColumn` (pg), `TestPlusLifecycleMergeDeleteAndOperatorExport` (pg) |
| Consumer idempotent; reconcile skipped without key; purge without key | `TestPlusWebhookCommitPrivacyAndProcessing` (pg), `TestPlusTickPurgesWithoutAppleKey` (pg) |

The Codex draft was committed locally as `1917211`, before any push. Reviews ran in this order: the lead's
behaviour review, then `security-privacy-reviewer` (SR), then `code-reviewer` (CR). Codex r1 and r2 follow on
the PR; the head-architect runs them.

## Behaviour (lead)

I read `internal/plus`, `internal/storekit/verify.go`, `cmd/api/plus.go`, `store/plus.go`,
`store/plus_notifications.go`, migration 0098 and the wiring, against D362–D365.

| # | Finding | Holds? | Decision |
| --- | --- | --- | --- |
| B1 | Versions of one transaction are merged in SQL (`recordPlus`, `ON CONFLICT … CASE WHEN signed_at`), not in the pure function. So the table rows for "refund reversed", "out of order" and "duplicate" are trivially true in `internal/plus`, and the rows for "unknown type", "merge" and "deletion" test nothing at that layer. The real behaviour sits in Postgres tests (`TestPlusRefundReversalSurvivesRestoreOfTheRevocation`, `TestPlusWebhook*`, `TestPlusLifecycle…`), which never ran locally (`initdb` was refused), so CI is their first run. | yes: a deviation from D362's wording, not wrong behaviour | Kept. Each inert row now names the store or handler test that pins it. Recorded in D377. Codex r1 may argue for folding versions in the pure function. |
| B2 | `PLUS_PRODUCT_IDS` is empty in `config.env`. Until the owner sets it, every state notification is `invalid` (`product`) and Apple's retries are dropped as duplicates (same as SR4). | yes | Owner order: product IDs first, then the notification URL. Put in OPERATIONS and the PR body. |
| B3 | The pending-link reconcile calls `PlusToken`, which mints a token when the account has none. | yes, harmless: a link always runs after the token exists | Not fixed. |

## Security and privacy (`security-privacy-reviewer`, commit `1917211`)

No blockers.

### Verified (before fixing)

| # | Sev. | Finding | Holds? | Decision |
| --- | --- | --- | --- | --- |
| SR1 | should-fix | After support unbinds a purchase linked through a forwarded receipt (D365's accepted residual risk), the link to the real buyer answers `409` forever: Apple's current token names the wrong account X, a live account. X's next tokened transaction, even an old re-signed one, binds it back, because an unbound purchase takes any live token (`plusOwnership`: `later \|\| owner == nil`). | Holds as a **contract gap**. D365 rule 1 and the unbind route say a tokened transaction rebinds an unbound purchase ("release only a purchase that account did not buy with its own token"). The link's step 2 refuses any live owner at Apple. So D365's stated remedy for a forwarded receipt ("support unbinds and links again") cannot work. | Not fixed: the fix (a `released_from` exception) changes the contract. It goes in the PR body as a question, and OPERATIONS names the gap. |
| SR2 | should-fix | Deleting the account erases its purchases (FK cascade). D365 says the purchase is unbound and kept 60 days, and so do the privacy lines. | Holds. D362 says "deleted with it" and D365 says "unbound": the contract contradicts itself. | Kept the erase, which is the stronger privacy reading; the reviewer judged it sound. D377 states that B2 follows D362 here. The corrected privacy lines go in the PR body. |
| SR3 | nit | Any garbage POST logs the `plus_notification_rejected` kind, and that kind feeds the notices alert, so anyone can trigger the alert. | Holds: `plusWebhook` calls `rejectPlusNotification(ctx, "malformed")` before the outer verify. | Fixed: only refusals after the outer JWS verifies write the alert kind; outer refusals are counted only. |
| SR4 | nit | A wrong or empty product configuration loses a genuine notification for good. | Holds (B2). Follows D363 as written. | OPERATIONS and the owner steps. |
| SR5 | nit | `APPSTORE_BUNDLE_ID` is optional and not pinned in `check_cloudrun.py`. | Holds. | Fixed: pinned to `dev.timkrebs.ryft`. |
| SR6 | nit | The payload's `signedDate` is parsed before the chain is checked; D363 says "in order". | Holds; needed to check the chain at the signing time. | Fixed: D363's amendment says so. |
| SR7 | nit | No test for an attacker CA with the marker OID as `x5c[1]` under the real root. The operator export carries operators' user IDs and key fingerprints. | Holds (both). | Fixed: test added; actor columns left out of the export. |

## Code review (`code-reviewer`, commit `1917211`)

The reviewer could not run anything in its sandbox and traced the code by hand. Its findings, as received (the lead's
verification follows in the next table):

| # | Sev. | Finding |
| --- | --- | --- |
| CR1 | blocker | `recordPlus`: a newer version of a transaction without `revocationDate` keeps the old revocation (`COALESCE`). Only `REFUND_REVERSED` clears it, and only when its `signedDate` is at least the row's `signed_at`. Sequence: the reversal's first delivery gets our `503`, then the app sends a newer re-signed version, then Apple retries. The purchase stays revoked for good, and `Status()` checks `RevokedAt` before Apple's status, so the reconcile cannot clear it either. |
| CR2 | should-fix | `plus reconcile` has no deadline of its own, runs before the connect steps in the same 06:00 slot, and reads items in `original_id` order with no limit. It can use up the 45 s tick budget and starve the daily connect notices, and the same first purchases are checked every day. |
| CR3 | should-fix | `PATCH /v1/me` returns a `User` without `plus` (`omitempty`), against "always present". |
| CR4 | should-fix | `TestPlusTokenAndAtomicBinding`'s race cannot fail: both goroutines bind the same stored transaction. |
| CR5 | should-fix | `eraseUser` (the `users` row, then the Plus rows) and `bindPlus` (the purchase, the token, then the `users` FK share lock) can deadlock. `DeleteUser` does not retry on 40P01; `MergeUsers` does. |
| CR6 | should-fix | The 60-day purge of unbound purchases cascades to a support link that is still pending. |
| CR7 | nit | 0098 enables RLS on every database without `DROP POLICY IF EXISTS` (0082/0083 enable it only inside the Supabase check). 0097 is skipped. |
| CR8 | nit | `previous_active` is computed for the candidate before recording, and the consumer evaluates the bound account afterwards: the transition metric can describe two accounts. |
| CR9 | nit | Apple's `404` from the status API answers `503` on the transactions route, for good; on the link route, `502` where the table says `404`. |
| CR10 | note | Before the Terraform apply, `plus.changed` outbox rows stay pending. Apply before the merge. |

### Verified (before fixing)

| # | Holds? | How verified | Decision |
| --- | --- | --- | --- |
| CR1 | yes | Read `recordPlus`: case 2 keeps the stored revocation through `COALESCE`, and case 1 needs `$15 >= signed_at`, which the app's newer version has already raised. | **Fixed.** A newer version takes its own `revocationDate`, still guarded against a re-signed revocation dated before a reversal. `REFUND_REVERSED` clears a revocation only if it is dated at or before the reversal and no later Apple evidence exists (`evidence_at`), so an old reversal never clears a later refund. New test `TestPlusNewerVersionWithoutRevocationEndsTheRefund` (the reviewer's sequence, plus a second refund). |
| CR2 | yes | `reconcilePlus` had no deadline, ran before `s.connect`, and used no limit or cursor. | **Fixed.** It runs every tick as a batch of 20, longest-unchecked first, skipping any purchase checked in the last 20 hours (`plus_purchases.reconciled_at`, new in 0098 before merge). It runs last, under a 25 s deadline. D378 and OPERATIONS updated. |
| CR3 | yes | `patchMe` never set `u.Plus`. | **Fixed.** `withPlus` is used by `GET` and `PATCH /v1/me`. |
| CR4 | yes | Both goroutines bound the same transaction, and the assertion `a \|\| b` could not fail. | **Fixed.** Two later periods with different live tokens race. The later one (by `purchaseDate`) must win, and both binds must answer it. |
| CR5 | yes, by the lock orders | `eraseUser` takes the users row and then the purchase rows; `bindPlus` takes the purchase row and then the users FK share lock. | **Fixed.** `DeleteUser` retries once on 40P01, as `MergeUsers` does. |
| CR6 | yes | The purge's `DELETE` had no link condition, and `plus_links` cascades. | **Fixed.** An unbound purchase with a pending link is not purged. |
| CR7 | partly | 0037 (App Attest) also enables RLS on every database. The policies are new in the same file, so `DROP POLICY IF EXISTS` has nothing to drop. 0097 is the architect's number for A2. | Not changed. |
| CR8 | yes, metrics only | — | Not changed: the counter is a trend, and the move case is rare. Noted for Codex r1. |
| CR9 | link: yes; transactions: yes | Read `plusLink`, `plusTransactions`. | Link: Apple's "not found" on a status read skips that purchase, so none left answers `404`. Transactions route: the contract has no answer for "Apple knows no such subscription"; the route keeps `503`. Contract question in the PR body. |
| CR10 | yes | — | PR body: apply Terraform before the merge. |

## Re-check of the fixes (`code-reviewer`, narrow, uncommitted diff on `1917211`)

The revocation CASE was traced through six sequences: a late reversal after a newer version, a re-signed old
revocation after a reversal, a reversal before the refund, a second refund then an old reversal, an older version
after a refund, and a reversal still carrying a date. All hold. No app-sent JWS can clear a refund unless it is a
newer Apple-signed version (D362). `DeleteUser`, `withPlus`, the purge and the link's `404` are sound. Follow-ups,
verified and fixed:

| # | Finding | Fix |
| --- | --- | --- |
| RC1 | A stale `REFUND_REVERSED` could reach the newer-version branch (nit) | `AND NOT $16` on that branch |
| RC2 | The new test's step 4 came by notification, so `evidence_at` alone blocked the old reversal and the `revoked_at <= $15` check went untested | Step 4 sent as the app's (no evidence) |
| RC3 | A database call cut by the step's deadline returned a fresh error and logged the tick step as failed | The wrapper returns nil whenever the step's own context ended |
| RC4 | A purchase was marked reconciled before Apple's answer was stored, so a failed write skipped it for 20 hours | Marked after the record and the bind; on Apple's error, marked and skipped |
| RC5 | The binding race passes even unserialized, and would catch an older period winning only half the time | The earlier period, bound alone, must already go to the later period's owner |
| RC6 | No test for the reconcile batch | `TestPlusReconcileBatch` (limit, order, 20-hour window) |
| RC7 | The webhook's non-UUID notification ID comes after the outer verify (nit) | It writes the alert kind |

## Codex r1 (head-architect, on `7e7acbf`, 2026-12-04)

Verdict "needs-attention", as received (the architect pasted it; the lead cannot read the root workspace):

| # | Sev. | Finding (file:line on `7e7acbf`) |
| --- | --- | --- |
| X1 | high, blocks | Support's link can overwrite a newer verified owner: `beginPlusLink` checks Apple's (stale) T1 and the empty binding; a precommitted, unbound T2 carrying B's live token is not looked at, so Set App Account Token replaces B's token and `FinishPlusLink` binds A with T2 as the cursor (`store/plus_admin.go:83-108`). |
| X2 | high, blocks | An old billing failure suppresses a new paid period: `plus_renewals` is per original ID, so T1's `billing_retry` is read against a fresh T2 sent without renewal info; terminal `200` with `active: false` (`store/plus.go:128-131`). |
| X3 | high, blocks | The reconcile drops a bound subscription once its local expiry passes, so a missed `DID_RENEW` is never recovered (`store/plus_admin.go:177-186`). |
| X4 | medium, blocks | Raw original transaction IDs stay in the append-only `admin_audit.details` after account deletion (`cmd/api/plus_admin.go:174-189`). |
| X5 | medium, should fix | A signature segment with line breaks passes the encoded-length check and decodes to < 32 bytes; `sig[:32]` panics (`storekit/verify.go:313-319`). |

Owner decisions (2026-12-04), folded in this round: on deletion only a keyed hash of `originalTransactionId` stays
(server-side key, no account reference) and blocks a new binding of that purchase until support links it (X4 folds
in); Apple's "not found" at the confirm step is a stable `409` code, the app offers Restore purchases. Not in this
round: support re-link after a wrong link (follow-up after B2); no lifetime product.

### Verified (before fixing)

Red evidence: the tests below, committed alone on `7e7acbf` and run by CI on a draft PR (no local Postgres: `initdb`
needs approval in this session).

| # | Holds? | How verified | Test (red on `7e7acbf`) | Fix | State |
| --- | --- | --- | --- | --- | --- |
| X1 | yes | read + red: link `200`, 1 Apple write, A bound | `TestPlusSupportLinkRefusesWhenALaterRecordedPeriodNamesAnotherAccount` | `beginPlusLink` and `FinishPlusLink` check the latest stored period's live token under the purchase lock (`plusLatestTokenOwner`) | fixed |
| X2 | yes | read + red: T2 `200` with `active: false`; pure `billing_retry` | `TestPlusBillingRetryOfAnEarlierPeriodDoesNotHoldBackTheNextPeriod`, `TestRenewalInfoBelongsToItsPeriod` | `plus.RenewalFor`: renewal info counts only for the period current when Apple signed it | fixed |
| X3 | yes | read + red: second reconcile never asked Apple | `TestPlusReconcileAsksAboutAConfirmedPurchaseAfterItsLocalExpiry` | `apple_answered_at`; an ended period stays eligible until Apple answered after its end | fixed |
| X4 | yes | read + red: link, pending and unbind audits hold the original ID | `TestPlusSupportLinkLeavesNoTransactionReferenceInTheAuditAfterDeletion` | audit holds outcome and count only; deletion keeps a keyed hash (`plus_erased`) | fixed |
| X5 | yes | read + red: panic `slice bounds out of range [32:15]` | `TestShortDecodedSignatureIsRefusedNotAPanic` | exactly 64 decoded bytes before slicing | fixed |

Red run: draft PR #325 (closed, branch deleted), CI run 47184262654, job `test`: exactly these six tests failed,
with the messages quoted above. Postgres tests for the fixes get their first run on #323's CI.

## Review of the r1 fixes (uncommitted diff on `fad5fb9c`)

### security-privacy-reviewer (SR-r1)

| # | Sev. | Finding | Decision | State |
| --- | --- | --- | --- | --- |
| SR8 | blocker | `plus_erased.erased_at` = `now()` in the transaction that writes `deleted_users.deleted_at` (same transaction start time): a join names the account (`store/plus_erasure.go:59`, 0098) | Holds. Drop the column; no date at all. A retention limit, once the lawyer sets one, gets a coarse bucket in a later migration | fix |
| SR9 | should-fix | Erasure covers only purchases bound to the account; unbound purchases whose transactions carry its token keep raw IDs and the token up to 60 days and get no hash (`store.go:222,296`) | Holds against the owner's "every raw identifier". Hash and delete those purchases too; null the account's token on transactions of purchases bound to others | fix |
| SR10 | should-fix | A period stored between `BeginPlusLinks` and `SetToken` still gets its token overwritten at Apple; `FinishPlusLink` refuses but does not undo | D365's recorded residual risk (link ends `failed`, audited, support resolves); the precommitted case Codex named is closed. Not changed; named in the PR body | accepted |
| SR11 | nit | `plusConfig.ErasureKey` source slice never cleared (`main.go:120`) | `clear()` it | fix |
| SR12 | nit | Without a key, existing `plus_erased` rows are silently ignored | Warn at startup (with CR-r1 8) | fix |

Privacy lines for the owner's lawyer: in the PR body.

### code-reviewer (CR-r1), no blocker

| # | Sev. | Finding | Decision | State |
| --- | --- | --- | --- | --- |
| CR11 | should-fix | Every Apple 404 is `ErrNotFound`, including retryable `errorCode`s 4040002/4040004/4040006, so a transient 404 gives a final `409 plus_purchase_not_found` (`appstoreapi/client.go:166`, `cmd/api/plus.go:214`) | Holds. Map retryable codes to `ErrUnavailable` (`503`) | fix |
| CR12 | should-fix | An ended purchase Apple answers 404 for (sandbox reset) is asked daily forever (`store/plus_admin.go:221`) | A definite not-found counts as Apple's answer | fix |
| CR13 | should-fix | One answer in billing retry (`apple_status` 3) after the end drops the purchase; a later recovery with a lost notification is missed | Keep status 3 eligible until Apple's status changes | fix |
| CR14 | nit | `FinishPlusLink`'s recheck looks at every stored period, begin only at Apple's and later ones | Anchor both on the latest period by `purchase_at` | fix |
| CR15 | nit | `FinishPlusLink` token `FOR SHARE` vs `eraseUser`: same deadlock class as CR5 (retried once) | Name it in the `DeleteUser` comment | fix |
| CR16 | nit | OPERATIONS says the check refuses either pin alone (it refuses only the App Store key alone); D377 says an erased purchase's old JWS "goes to Apple" (it answers `409 plus_unlinked`) | Fix the docs | fix |
| CR17 | nit | Tests miss the renewal `signed_at >= purchase_at` filter in SQL and the 20-hour hold-back | Add both | fix |
| CR18 | nit | A missing key logs at Info | Warn | fix |

## Codex r2 (head-architect, on `e169c05`, 2026-12-04), the last round

Verdict "needs-attention", as received (seven findings). **The owner's decision of 2026-12-04 replaces r1's keyed
hash with plain erasure** (nothing kept), which **closes findings 1, 2, 4 and 6 by removal**:

| # | Sev. | Finding | Closed how |
| --- | --- | --- | --- |
| 1 | high | the hash and `deleted_users` written in one transaction: `xmin` joins them | removal: no hash, no table |
| 2 | high | a missing or blank `PLUS_ERASURE_KEY` disables the guarantee | removal: no key |
| 3 | high | deletion can miss a purchase committed while it waits | **fixed**, below |
| 4 | high | deleting a former account tombstones another account's paid period | removal: no tombstone; the other account's retry binds by its token (D365 rule 1) |
| 5 | high | a tokenless later period hides a newer verified owner from support | **fixed**, below |
| 6 | medium | rotating the HMAC key revives erased purchases | removal: no key |
| 7 | medium | a stale Apple answer ends reconciliation for a newer period | **fixed**, below |
| 8 | medium | Apple's app-level 404 (`4040003`) treated as purchase-not-found | **fixed**, below |

### Verified (before fixing)

Red evidence: the tests below, committed alone on `e169c05` (`91e801a6`) and run by CI on draft PR #327 (closed
after, branch deleted). Local Postgres refused (`initdb` needs approval); the client test was red locally too.

| # | Holds? | Test (red on `e169c05`) | Fix |
| --- | --- | --- | --- |
| 3 | yes: the deletion's search ran before its wait on `plus_tokens` | store `TestPlusDeletionWaitsForAPurchaseWriteOnItsToken` | `erasePlus` locks the account's `plus_tokens` rows `FOR UPDATE` first, then searches (after the wait), all before the `users` row; `recordPlus` and the notification path lock the carried token's mapping `FOR SHARE` before any purchase row |
| 5 | yes: begin/finish read only the latest period's token | cmd/api `TestPlusSupportLinkRefusesWhenALaterRecordedPeriodNamesAnotherAccount/a_tokenless_period_follows_it`, store `TestPlusLinkFinishSeesALiveTokenBehindALaterTokenlessPeriod` | `plusLaterOwner` = `latestPlusToken` (the app's rule) relative to Apple's verified transaction, at begin and at finish; `FinishPlusLink` takes that transaction as its anchor (the handler: the begin's; the tick: Apple's current) |
| 7 | yes: `apple_answered_at` was purchase-wide | cmd/api `TestPlusReconcileKeepsANewerEndedPeriodAfterAStaleAnswer` (+ store `TestPlusAnswerRetiresOnlyThePeriodItCovers`, written with the fix) | the answer moves `apple_answered_at` only when no stored period is later than the one it covers |
| 8 | yes: every non-retryable 404 was `ErrNotFound` | appstoreapi `TestServerAPIRefusals` (6 cases), `TestSetTokenMapsRetryable404ToUnavailable` (2 cases) | only `errorCode` 4040005/4040010 is not-found (PUT: refused); any other 404, unreadable body included, is `ErrUnavailable` (`503`, nothing recorded) |

Removed: `plus_erased` (0098 in place), `store/plus_erasure.go`, `WithPlusErasureKey`, `config.Plus.ErasureKey`,
the startup warning, `plus-erasure-key` (secrets.tf, iam test), its manifest comment and its `check_cloudrun.py`
rule and tests (all five restored to `7e7acbf`). Tests moved: `plus_erasure*_test.go` → `plus_deletion_test.go`,
`plus_link_test.go`, `plus_reconcile_test.go`; the hash tests became plain-erasure tests;
`TestPlusErasedPurchaseWaitsForSupportsLink` became `TestPlusDeletedAccountsPurchaseBindsALaterAccountBySubmission`.

## Review of the r2 fixes (uncommitted diff on `91e801a6`)

### code-reviewer (CR-r2), no blocker

| # | Sev. | Finding | Decision | State |
| --- | --- | --- | --- | --- |
| CR19 | should-fix | `StorePlusNotification` inserts and locks the purchase, then takes the token `FOR SHARE`: the lock order the comments claim is false on the main production writer; a notification and its account's deletion can deadlock (retried, not lost) | Holds. Lock the carried token's mapping first there too (shared helper) | fix |
| CR20 | nit | `store.go`: "The user row is locked first" is stale | Reword | fix |
| CR21 | nit | API changelog "a purchase stored while the deletion runs is erased with it" overstates: a write that waits stores an unbound record with the dead token | Reword | fix |
| CR22 | nit | a token minted after `erasePlus`'s lock is not covered | Holds, needs a token minted and used within the deletion's milliseconds; the later `DELETE FROM plus_tokens` removes it | document |
| CR23 | nit | an unbound purchase is deleted whole when any period carries the account's token, including another account's later unbound period | Holds; the brief closes Codex finding 4 by removal: that account's next submission or notification binds by its token | document (D377) |
| CR24 | nit | `mergePlus` moves purchases before tokens; `recordPlus` now locks token first: a new deadlock window | `MergeUsers` retries on 40P01 | comment |

### security-privacy-reviewer (SR-r2), no blocker

| # | Sev. | Finding | Decision | State |
| --- | --- | --- | --- | --- |
| SR13 | should-fix | same as CR19, from the privacy side: a notification for A's new period arriving during A's deletion is stored unbound with A's token | Holds (CR19); after the fix such a write either commits before the search (erased) or waits and stores a record whose token maps to nobody, as any notification after the deletion | fix |
| SR14 | should-fix | API.md and OPERATIONS say "nothing is kept" without the notifications Apple keeps sending for an uncancelled subscription (unbound records with Apple's IDs and the dead token, 60 days, recreated per notification) | Holds | fix (both, and the privacy lines) |
| SR15 | nit | = CR23 (also cascades another account's pending link) | document | fix (D377) |
| SR16 | nit | `secrets.tf` comment order and `iam.tftest.hcl` messages without the App Store key (as on `7e7acbf`) | Fix the order and the messages | fix |
| SR17 | nit | if `plus-erasure-key` was ever applied from this branch, the plan destroys it | It was never applied by the fleet (Terraform is the owner's); the owner's step 1 says to expect it in a destroy only if applied | PR body |

### Red run and resolution

Draft PR #327, run 47200413620 on `91e801a6`: `test` and `pooler` failed on exactly the new tests:
`TestPlusDeletionWaitsForAPurchaseWriteOnItsToken`, `TestPlusLinkFinishSeesALiveTokenBehindALaterTokenlessPeriod`,
`TestPlusReconcileKeepsANewerEndedPeriodAfterAStaleAnswer`,
`TestPlusSupportLinkRefusesWhenALaterRecordedPeriodNamesAnotherAccount/a_tokenless_period_follows_it`,
`TestServerAPIRefusals` (6 subtests), `TestSetTokenMapsRetryable404ToUnavailable` (2 subtests). `lint` failed on the
pkgmap's test-file count only; `smoke` passed.

All review rows above are done: CR19/SR13 by `lockPlusToken` (`store/plus.go`), called first by `recordPlus` and
`StorePlusNotification`; there is no separate race test for the notification path (the function owns its transaction,
so the test has no seam to hold it open; the lock and its order are the same code as the tested `recordPlus` path).
CR20/CR22/CR24 in the `DeleteUser` and `MergeUsers` comments; CR21 and SR14 in API.md (the deletion paragraph and the
r2 changelog row), OPERATIONS and the PR body's privacy lines; CR22/CR23/SR15 as accepted residuals in D377 and
`erasePlus`'s comment; SR16 in `secrets.tf` and `iam.tftest.hcl`; SR17 in the PR body's step 1.
