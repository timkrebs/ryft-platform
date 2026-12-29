# Review — private barcodes (a6ef39d0)

## code-reviewer: no blocker
- **S1 should-fix** — parallel tests only send identical links; the per-account lock that protects the 20/1000 limits
  is untested. Seed 19 links, N parallel links on other markets → one 201, rest 409, 20 rows; same at 999. → backend.
- N2 — API.md "does not end one" contradicts `PublicGap()` (an own link ends the gap for that account). → lead, docs.
- N3 — limits count links of inactive foods the lookup hides. → backend: count active only.
- N4 — `PublicGap()` used only in tests until #513 lands; say so in the status fragment. → lead.
- N5 — no erasure test for the link DELETE under withdrawn consent / blocked account. → backend (same as P2).

## security-privacy-reviewer: no blocker
- **P1 should-fix** — the #513 merge won't switch `len(out.Matches)==0` to `out.PublicGap()` by itself (no textual
  conflict). Whichever lands second changes it and adds a handler test (gap count 0 after linking). D477 wording: the
  miss before the link is still counted. → lead: D477/API.md wording, note to the phase-2 session, PR checklist.
- **P2 should-fix** — extend `TestBetaFlagsKeepWithdrawalAndErasure` with the link DELETE. → backend.
- N3 — decode errors don't echo a barcode (checked). No action.
- N4 — a repeat of a link whose food went inactive answers 200 (own data). → document in API.md.
- Privacy text: name linked codes in the food-diary paragraph with the next planned text change. → owner.

## Status
Round 1 fixes: see below.
- Round 1 (backend): S1 `TestBarcodeLinkLimitsHoldUnderConcurrency` (19→20 per GTIN, 999→1000 per account, 8 parallel); N3 limits count active foods only, `TestBarcodeLinkLimitCountsOnlyActiveFoods`; P2/N5 link DELETE in `TestBetaFlagsKeepWithdrawalAndErasure` + `TestBarcodeLinkBlockedAccountKeepsTheDelete`.
- Round 1 (lead): N2/P1 wording in API.md and D477 point 6; N4 repeat on an inactive food documented; P1 coordination note sent to the head architect's session and listed in the PR body.
- Postgres tests first run in CI (local container and compose lock refused headless).
