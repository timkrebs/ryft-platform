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

## Checked and sound (both reviewers)

The webhook's order (verify, store, `200`, process), no oracle in the `409`, the key-only read, the mirror's
optionals and snake-case conversion, the flag's scope, no field outside `plus` depending on the entitlement, no price,
currency or product name, additive only.
