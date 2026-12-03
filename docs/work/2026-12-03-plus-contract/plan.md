# B1 · RYFT Plus, the contract (RFT-144)

Package B1 of the owner's build brief of 2026-12-03 (coach build and meal photo), plan section 15 (and 14.8 for the
flag), and Deliverable 1 of the 30 November Plus brief. Deliverable 2 is package B2 (Codex draft after this merges);
the app's half is B3. Written by the platform lead; reviewed by Codex r1 and r2 (run by the head-architect).

**Numbers:** D362–D365. **No migration.** Branch `docs/plus-contract`, worktree from `origin/main` at `c9b2377`.
Open PRs holding other numbers: #314 (D354–D357), A1 (D358–D361, the same `docs/API.md`): merge `origin/main` into
this branch if A1 lands first; never rebase.

## Tickets

| # | Ticket | Owner | Done when |
| --- | --- | --- | --- |
| 1 | Read Apple's current pages for the signed transaction, the renewal info, the notification payload, the types and subtypes, the changelogs, the app account token | lead (web-fetch) | Each shape in the contract cites the page it comes from (D363); what could not be read is marked unverified |
| 2 | `docs/API.md`: `User.plus` (always present), `RemoteConfig.plus` (product IDs, subscription group, feature map with `nutrition.photo`), `GET /v1/me/plus/token`, `POST /v1/me/plus/transactions`, `POST /v1/webhooks/app-store`, `403 plus_required`, `409 plus_other_account`, the admin grant, revoke and read, the flag `plus.enabled`; examples per shape; changelog row; Swift mirror | lead | `make check-api-doc` green; the Swift mirror compiles (`swiftc`); no price, currency or product name anywhere |
| 3 | `docs/DECISIONS.md`: D362 entitlement model, D363 verification on the standard library, D364 sandbox rule, D365 purchase token | lead | Each entry says what, why, the alternatives, and what B2 and B3 must do |
| 4 | Privacy lines for purchase data | lead | In this folder (`privacy-lines.md`) and in the PR body; the privacy text and `PRIVACY_POLICY_VERSION` stay the owner's PR |
| 5 | PR `docs: the RYFT Plus contract (RFT-144)` | lead | One push, CI green in the foreground, `RFT-144` in the body, no AI attribution |

## Invariants the contract pins (for B2 and B3)

1. The platform decides; the app never unlocks from a local purchase alone.
2. No field outside `plus` ever depends on the entitlement (brief 4.1 rule 5). No guardrail, target, reason, history or
   export asks the gate.
3. When Plus ends nothing is deleted.
4. No price, currency, storefront or product name is stored, served or written down. Product IDs are configuration.
5. `plus` on `GET /v1/me` and on `GET /v1/config` is served whatever the flag; the flag gates the purchase surface and the
   two purchase routes only.

## Risks

- **Apple's root and leaf marker unverified from Apple's pages** (the PKI page and the library source could not be fetched
  this session). D363 marks them; B2 confirms them against Apple's App Store Server Library before pinning.
- **App Review buys in the sandbox against the production server.** D364 keeps sandbox purchases accepted in production
  until the owner decides otherwise.
- **The doc tests pin the Errors tables and `APIErrorCode` to the code's constants.** The two new codes are written as
  prose in Errors and next to the mirror's enum; B2 adds them to both tables and the enum with the constants.

## Rollback

Docs only: revert the merge commit. Nothing is served, stored or deployed by this PR.

## Needs the owner (after merge, not now)

See the PR body: App Store Connect steps that follow from the contract, and the privacy lines for the lawyer.
