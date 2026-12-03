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
