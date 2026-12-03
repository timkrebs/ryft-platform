# B1 review (RFT-144)

Internal read-only reviews of commit `560efd7` before the push: `code-reviewer` (CR) and `security-privacy-reviewer`
(SR). Codex r1 and r2 follow on the PR (run by the head-architect).

## Verified (before fixing)

Every finding was checked against the text of the commit. All hold: they are gaps or contradictions in the contract,
so the check is reading the cited lines.

| # | Finding | Holds? | Fix |
| --- | --- | --- | --- |
| SR1, CR2 | Ownership keyed only by `originalTransactionId`: Apple keeps it across resubscriptions in a group for one Apple Account (as known; B2 confirms), so an Apple ID that resubscribes under another RYFT account would pay, get `409`, and the old account would get the renewals. No precedence between the token and the stored binding; no word on two accounts at once | yes | D365 rewritten: a token of a live account decides (the binding moves with the newer transaction); the first-sender rule only for no token or an unknown one; one atomic bind |
| CR1 | "What the server checks" lists the token among the `422` failures; D365 and the rules say `409` | yes | Token removed from the `422` list; the `409` cases named |
| CR3 | The app sends only `product_ids`; a retired product never reaches the server | yes | The app sends every verified transaction whose product is in `product_ids` or whose subscription group is `subscription_group_id` |
| CR4 | Finishing after `422` loses a real purchase when the server is misconfigured | yes | Finish after `200` and `409` only; after `422` keep it unfinished, send again at the next launch |
| CR5 | The grant answers `AdminPlus` (Apple's IDs, the note) to an admin token, while the read is key-only | yes | The grant answers `Plus` |
| CR6 | `expires_at` undefined when a purchase and a grant both hold; merge of two grants only in D362 | yes | `expires_at` is the latest end among the sources that hold; the merge rule in API.md |
| CR7 | `will_renew` and `in_grace` come from renewal info, which a device transaction does not carry; ordering ties | yes | Optional `signed_renewal_info` in the body; defaults until renewal info arrives; each fact ordered by the `signedDate` of the object that carries it |
| CR8 | Cached `active: true` past `expires_at` | yes | Stale past `expires_at`: read again; the server gates; no leeway on the server |
| CR9 | The route inherits "unknown body field → `400`": a field Apple adds would fail every notification; `429` on the sandbox loses it | yes | The webhook ignores unknown fields in the body and the payloads; the limits stated |
| CR10, SR2, SR6 | Unbound notifications lose a refund; notification rows kept forever and not deleted with the account; outcomes lack `stale` and `invalid` | yes | The facts of an unbound purchase are kept 60 days and applied by `signedDate` at a claim; notification rows kept 30 days and deleted with the account; older outer payloads `200`, not applied (`stale`); outcomes `stale`, `invalid` |
| SR3 | The three kinds of JWS are signed by the same leaf; nothing tells them apart | yes | Required fields per kind; inner `bundleId`, `environment` and `originalTransactionId` match the outer; a JWS of the wrong kind is refused |
| SR4 | No way to correct a wrong binding but a merge or SQL | yes | Key-only, audited `POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind` |
| SR5 | No logging rule | yes | D363: no JWS, Apple ID, `notificationUUID` or token in logs, error bodies or labels; the outbox carries the row's id; a bounded `type` label |
| SR7 | privacy-lines.md: "messages deleted once processed" inaccurate; outbound flow to Apple missing; unbound retention; the note in an access request; portability | yes | Rewritten; portability is a question for the lawyer |
| SR8 | Parsing limits before verification | yes | D363: three certificates, 4 KiB each, a header cap, P-256 only, `x509.Verify` with the pinned root only, `x5c[1]` the sole intermediate, any key usage |
| CR11, SR9 | A no-op revoke "records nothing" against "every call is audited"; no `ended_reason` | yes | A no-op revoke is audited; `ended_reason` added |
| CR12 | The sandbox example renews in a month; a sandbox month is minutes | yes | Examples: production for the month, a short sandbox period |

## Re-check of the fixes (security-privacy-reviewer)

SR2, SR3, SR5, SR6, SR7, SR8 closed. SR1 partly closed, with a defect the fix introduced, verified and fixed:

| # | Finding | Holds? | Fix |
| --- | --- | --- | --- |
| SR1-r | The binding moved by `signedDate`; Apple signs old transactions again when they are fetched (restore, history), so an old transaction with X's token could move a resubscribed purchase back from Z to X, and back again at the next renewal | yes | The binding and the current period follow `purchaseDate` (ties by `transactionId`) in one conditional update; `signedDate` orders only versions of one object (D362, D365, API.md) |
| SR1-n | An unbind is undone by the next transaction carrying the old account's token | yes | Said on the unbind route and in D365 |
| SR6-r | A deleted account's renewing subscription pushed the 60 days forward forever | yes | Deleted 60 days after it became unbound, however many notifications follow |

The reviewer's answer to the abuse question: an account holding a genuine JWS with another live account's token gets
only `409`, and the facts land on the owner's own record; it cannot take anything.

## CI on #315

`secrets` (gitleaks, `generic-api-key`) flagged the example `app_account_token` UUID: a made-up value that grants
nothing, but the job scans the PR's whole history with `main`'s config, so neither a fix commit nor an allowlist in the
PR clears it, and a pushed branch is never rewritten. This PR replaces #315 from `origin/main` with the same content in
one commit and a low-entropy example token (`00000000-0000-4000-8000-000000000001`). Lesson for B2 and B3 fixtures:
example tokens and IDs under a key named `*token*`, `*key*` or `*secret*` use low-entropy placeholders.

## Codex r1 on #317 (head `f1af64d`), run by the head-architect

### Verified (before fixing)

Each finding was checked against Apple's current documentation (the JSON of each page under
`https://developer.apple.com/tutorials/data/documentation/<page>.json`, read 2026-12-03) and the contract's text.
Apple's Node library source (the review's link for finding 1) could not be read in this session (WebFetch and `gh`
were refused); Apple's own field list settles the point.

| # | Finding | Holds? | Why (doc checked) |
| --- | --- | --- | --- |
| C1 | Renewal info has no `bundleId`; D363 required it to match the outer payload | **holds** | `appstoreserverapi/jwsrenewalinfodecodedpayload`: the properties are `appAccountToken`, `appTransactionId`, `autoRenewProductId`, `autoRenewStatus`, `currency`, …, `environment`, …, `originalTransactionId`, …, `renewalPrice`, `signedDate`; no `bundleId`. `appstoreservernotifications/data` has `bundleId` and `environment`; the transaction payload has `bundleId`. D363 and API.md required the renewal info's `bundleId` to equal the outer one: every genuine `DID_RENEW` would have been `invalid` |
| C2 | An unbound purchase goes to the first sender | **holds** | `appstoreserverapi/set-app-account-token`: "customers can purchase … outside of your app, for example, by redeeming an offer code in the App Store. In that case, the original transaction doesn't include an app account token." D365 rule 2 bound such a purchase to whoever sent its JWS first; possession of a JWS (shareable bytes) proves nothing about the buyer |
| C3 | The 60-day purge makes a refunded purchase replayable | **holds** | D365 and API.md: an unbound record is deleted 60 days after it became unbound; the claim compared only with retained facts; the reconcile was optional and asynchronous. A pre-refund JWS (Apple's `revocationDate` is set only on a re-signed transaction) then reads as a live period. C2's fix closes the submission path; the gap remains for a purchase whose record is gone and whose transaction carries a live token (an operator's unbind, then 60 days) |
| C4 | The sandbox is accepted globally in production | **holds** | Apple, "Testing subscriptions and in-app purchases in TestFlight" (HTML, read 2026-12-03): TestFlight apps "operate in a sandbox environment". D364's `PLUS_SANDBOX=accept` counted every verified sandbox purchase for every account; the flag gated only the routes, not the webhook's bind or the entitlement |
| C5 | Storing the raw webhook payload contradicts the no-price rule and the notice | **holds** | `appstoreserverapi/jwstransactiondecodedpayload` has `price`, `currency`, `storefront`, `storefrontId`; renewal info has `currency`, `renewalPrice`; the notification's `data` carries both JWS. API.md and D363 stored the row with the payload until processing; `privacy-lines.md` said "Nothing is collected before … `plus.enabled` is on" and "RYFT receives no price", both false for the webhook, which is not behind the flag |
| C6 | The mirror throws on an unknown code; fixtures with ellipses | **holds** | Swift's synthesized `Decodable` for `var code: APIErrorCode?` uses `decodeIfPresent`, which returns nil for a missing or null key but throws `dataCorrupted` for a string that is not a raw value: "a build reads them as no `code`" was false (for Connections' codes too). Six Plus excerpts (`GET /v1/me` → `plus` ×3 blocks, `GET /v1/config` → `plus` ×2, the `PlusToken` `http` block) were not parseable JSON. The enum itself cannot gain the cases before B2: `apidoc_errors_test.go` pins it to the Go constants |

### Fixed, and the test each fix requires

| # | What changed | B2 / B3 test the contract now requires |
| --- | --- | --- |
| C1 | D363 (payload checks per kind, kinds, Apple pages), API.md (transactions route, webhook processing): app identity on the outer payload and the transaction; renewal info verified on its own and tied by `environment` and `originalTransactionId` to its transaction | B2: a valid `DID_RENEW` whose renewal info has no `bundleId` extends Plus; renewal info whose `environment` differs from its transaction's is refused (`invalid` on the webhook, `422` on the app's route) |
| C2 | D365 rule 2: no token (or a dead one) and bound to none → nobody gets it from a submission, `409 plus_unlinked` (new code, additive); linked only by a live token (rule 1) or by support's new key-only `POST /v1/admin/users/{id}/plus/link` (the buyer's Apple order ID → Look Up Order ID → verify → current state → bind → Set App Account Token). API.md: Errors, `plus` rules, token route, transactions route, unbind, link, account deletion | B2: the same unbound signed fixture sent by two accounts: both `409 plus_unlinked`, neither unlocks, the facts stay unbound; the link route with Apple stubbed binds to the named account only and `501` without the key |
| C3 | D365 "No history": a purchase without a record and with a `purchaseDate` more than 24 hours old counts only after Apple's Get All Subscription Statuses; meanwhile nothing unlocks and the app's route answers `503` (the transaction stays unfinished); the link route always asks Apple | B2: an authorised claim (the caller's own token) with a pre-refund fixture, no record, old `purchaseDate`: Apple stubbed as refunded → `active: false`; Apple unavailable → `503`, nothing unlocked, and the same JWS again still `503` (R1 below); a fresh first purchase activates without the call |
| C4 | D364 (architect's ruling): `PLUS_SANDBOX` = `refuse` / `allowlist` (production) / `accept` (compose and CI only; B2 refuses it on Cloud Run, `check_cloudrun.py` pins `allowlist`); a sandbox purchase counts only for an account on `plus.enabled`'s allow-list at evaluation, never by percentage; App Review accounts are named on the same list. API.md: `plus.environment`, rules, flag | B2: the same valid sandbox purchase unlocks for an allow-listed account, not after its removal, not for an account inside the rollout percentage only; a production purchase is unaffected |
| C5 | D362 privacy, D363 notification route, API.md webhook: outer and inner JWS verified in the request; one DB transaction commits the row, the allowed facts and the outbox event before `200`; nothing raw anywhere; `privacy-lines.md` rewritten (webhook intake while dark, price received and dropped, the order ID, the order of owner steps, a fourth question for the lawyer) | B2: a notification whose transaction carries `price`, `currency`, `storefront`, with the outbox worker paused: the committed rows hold none of them and no JWS |
| C6 | Literal `json` fixtures for `Plus` (×5), `PlusToken`, `PlusConfig` (×2) and the three error bodies; the API doc test allow-lists them as `literal:` (parsed now; each entry fails once B2 adds its type). Swift: `APIErrorBody` decodes `code` leniently and keeps `rawCode`; `scripts/swift/CheckMirror.swift` asserts an unknown code decodes as nil with `requestId` | B2: annotate each Plus block with its `model.*` type (the test forces it). B3: the documented `409 plus_other_account` body decodes to `.plusOtherAccount`; an unknown code decodes with `code == nil`, `rawCode` and `requestId` kept |

The Swift mirror was **not compiled** in this session (`swiftc` needs an approval the headless session does not
have); `make check-api-doc` (the Go doc tests) is green.

### Internal re-check of the fixes (`code-reviewer`, commit `a776f4a`)

No blocker. Each finding verified against the text of the commit; all hold and are fixed before the push.

| # | Finding | Holds? | Fix | B2 test |
| --- | --- | --- | --- | --- |
| R1 | The no-history check keyed on "no record": the `503` stored the facts, so the same JWS sent again found a record and skipped Apple (reopens C3) | yes | D365, API.md: facts stored **unconfirmed**; only Apple's API or a later notification confirms; a resend never does | the same JWS sent again after `503` is still `503` |
| R2 | The rules need Apple's in-app purchase key, which stayed optional: a late first send would `503` forever, support could not link | yes | D365: the key is a precondition of a rollout percentage above 0; B2 wires it as a pinned secret with its `check_cloudrun.py` row; owner step | config check: the key's secret is pinned in `deploy/run` |
| R3 | No order when a transaction matches several rules (an unbound `FAMILY_SHARED` purchase would send a family member to support) | yes | D365 and API.md: verify → store → unlocks-nothing `200` → owner `409`s → unconfirmed `503` → bind `200` | one row per step, with an unbound `FAMILY_SHARED` fixture (`200`) and an unconfirmed purchase of another account (`409`) |
| R4 | `plus_unlinked`'s advice is wrong for a test purchase (Look Up Order ID is production only) | yes | Errors, the route's table: "a test purchase cannot be linked: buy again in the app" | — |
| R5 | "verify, store, `200`, process" below contradicts C5 | yes | Marked superseded below | — |
| R6 | The order ID is a bearer secret too (a forwardable e-mail) | yes, as a residual risk | D365: accepted residual risk; a link never moves a bound purchase; unbind and relink are audited | — |

## Codex r2 on #317 (head `fb6608f`), the last round

### Verified (before fixing)

Against Apple's current documentation (the JSON of each page under
`https://developer.apple.com/tutorials/data/documentation/<page>.json`, read 2026-12-03) and the contract's text.

| # | Finding | Holds? | Why (doc checked) |
| --- | --- | --- | --- |
| C7 | An older renewal's notification confirms a later, refunded period | **holds** | D365 kept "confirmed" on the purchase record (the original transaction ID, which renewals share) and D362 selects the current period by `purchaseDate`, so a notification about T1 signed after the record cleared the gate for T2. `appstoreservernotifications/data`: `status` is the subscription's "as of the signedDate", naming no period; `appstoreserverapi/lasttransactionsitem`: "the most recent App Store-signed transaction information and … renewal information" with `status` (1 active, 2 expired, 3 billing retry, 4 grace, 5 revoked; `appstoreserverapi/status`) |
| C8 | Support's link can replace a live owner's token at Apple | **holds** | `appstoreserverapi/set-app-account-token`: `PUT …/transactions/{originalTransactionId}/appAccountToken`; "the endpoint replaces the existing value with the new value you supply"; for a subscription it "applies the appAccountToken to the current renewal transaction and subsequent renewals". The route checked only the local binding, so a purchase whose current transaction carries A's token, before A's send or notification arrived, could be linked to B |
| C9 | A timeout at Set App Account Token strands a half-done link | **holds** | API.md bound locally, then wrote to Apple, and promised "`502` … nothing changes", which the order of writes cannot keep (Apple may apply the token and lose the answer). Apple's page says nothing about idempotency; a `500` reads "Try again later"; the write sets a value, so repeating the same value converges |
| C10 | A grace-period restore gets a terminal `200` | **holds** | `storekit/transaction/currententitlements`: "the latest transaction for each auto-renewable subscription that has a RenewalState state of subscribed or inGracePeriod". With no confirmed history and no renewal info, step 2 called the purchase over by the transaction's own `expiresDate` and answered `200` (finish) before step 4 could ask Apple |

### Fixed, and the test each fix requires

| # | What changed | B2 / B3 test the contract now requires |
| --- | --- | --- |
| C7 | D365 "Confirmation is per period": the unconfirmed flag is per transaction; T counts only with the status API (Apple's most recent transaction and its status) or a notification signed after T's record about T or a later period; a notification about an earlier renewal, and `data.status`, confirm nothing. API.md step 1 | B2: renewals T1, T2 under one original ID, no record; T2 with Apple unavailable → `503`; a later-signed notification for T1 → T2 again still `503`, Plus off; a notification for T2, or the status API with T2 active, activates |
| C8 | D365 "Support's link" step 2, API.md link route: the app account token of Apple's most recent verified transaction and RYFT's binding are both checked; another live owner, or a pending link to another account → `409 plus_other_account`, audited, no binding change, no write to Apple | B2: Apple's current transaction carries live A's token, no local binding, link to B → `409 plus_other_account`, audited, no binding, the Set App Account Token stub never called |
| C9 | D365 "Support's link" steps 1–4 and the resolution, API.md "The order of writes", the status table and `AdminPlus.links` (`pending`, `failed`): Apple read first; a pending link (audited, unlocks nothing) before Set App Account Token; bind and done in one DB transaction after Apple's `200`; a refusal fails the link; an unknown outcome leaves it pending and answers `502`; the same request resumes it (completes without a write when Apple already holds the token, else sets the same value again); the daily reconcile completes or, after 7 days, fails it. Residual risk recorded (a new purchase with A's token between check and write) | B2: (ii) the stub applies the token, then times out → `502`, link pending, nothing bound; the same link again → `200`, one owner, the stub's token equals B's; (iii) pending to B, link to C → `409`; (iv) the reconcile completes a pending link whose token Apple holds |
| C10 | D365 "An expiry seen only in an unconfirmed transaction is provisional"; API.md steps 2 and 4: a transaction past `expiresDate` is over only by Apple's confirmed renewal state (the request's `signed_renewal_info` does not count); otherwise step 4 asks Apple: grace → active, `in_grace: true`; expired, retry without grace, revoked → `200` inactive; unreachable → `503`. Applies within 24 hours too | B2: restore with the caller's token, `expiresDate` past, no renewal info, no confirmed history: Apple unavailable → `503`; stubbed grace → `200`, `active: true`, `in_grace: true`; stubbed expired → `200`, `active: false`. B3: on `503` the transaction stays unfinished (already the rule) |

No new decision number, no migration, no new error code (`plus_other_account` is D362's). `make check-api-doc`
green.

## Checked and sound (both reviewers)

The webhook's order (verify, store, `200`, process; **superseded by C5**: verify everything in memory, commit the row,
the facts and the outbox event, `200`), no oracle in the `409`, the key-only read, the mirror's
optionals and snake-case conversion, the flag's scope, no field outside `plus` depending on the entitlement, no price,
currency or product name, additive only.
