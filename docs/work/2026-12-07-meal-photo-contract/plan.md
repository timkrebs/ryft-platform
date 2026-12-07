# D1 — the contract for meal recognition from a photo (v1)

Package D1 of the owner's build brief (3 Dec, section 5). **Contract and decisions only**: `docs/API.md`,
`docs/DECISIONS.md` (D370–D374, reserved, checked free on `origin/main` and every open PR on 2026-12-07), the Go wire
types in `internal/model` with their schema snapshots, the Swift mirror and its fixture check. **Nothing served,
stored or called**: no handler, no migration, no model call, no flag seeded, no Terraform. Alpha only, ships dark,
lowest priority. One PR, no merge.

## Base

`origin/main` at `cdf5dde1` (C1 #330 and the 90-day notes #331 merged). Open PRs touching API.md: #333 (goal-profile
preconditions, D381) and #234/#235 (connections). Conflicts expected only in the changelog's top rows and the Errors
prose; resolved by keeping both.

## Tickets

| # | Ticket | Owner | Acceptance |
| --- | --- | --- | --- |
| T1 | D370–D374: every owner decision of the brief and of D0 written once; every lead call marked as reversible; open items named with their owner | platform-lead | Each 5.3 row has its answer; the consent row's lawyer item and the scoring-scientist's question are named |
| T2 | API.md: section *Meal recognition from a photo* under Nutrition (four routes, the draft, the item, the candidate, the confirm body, the gate order, the four new codes as literal `APIError` blocks, the quota `429`, the lifetime), the per-purpose AI consent (`AIConsentPost.purpose`, `User.ai_consents`), `nutrition.recognition` in the flag table, a Screens row, the changelog, the Swift mirror; Go wire types + schema snapshots + `contractTypes` | api-contract-owner | `make check-api-doc` green; every new shape has an annotated `json` example decoded strictly; `check_swift` typechecks the new fixtures; no field renamed, removed or retyped; `ai_consent` keeps meaning the coach |
| T3 | Review: contract fidelity, Go types, tests | code-reviewer | Findings in `review.md`; blockers fixed and re-verified |
| T4 | Review: photo flow, consent per purpose, outflow, data rights; **decides whether the export lists drafts** | security-privacy-reviewer | Same; the export decision written into D374 |

Order: T1 → T2 → T3 ∥ T4 → fixes → PR → CI (foreground; the session is headless).

Codex (allowed by the brief for the wire types) is not used: T2's owner writes the Go types next to the text, and two
writers on `internal/model` would collide.

## Risks

- `User` gains `ai_consents` (always present, `null` until D2). The existing `User` examples must carry it, as C1 did
  for `ai_consent`.
- The new error codes cannot join the Errors tables before their constants exist (the tables are checked against the
  code): B2's precedent, literal blocks now, the tables with D2.
- The gate order deviates from the brief's (gates before the body is read): marked as the owner's call in D370.

## Rollback

Revert. Nothing is served or stored by this PR; the one new `User` field is `null` everywhere.

## Needs the owner / others (not in this PR)

- Owner: the Vertex AI `eu` Claude quota (blocks D2 going live, not D1); the alpha allow-list when D2 lands; the gate
  order (D370) and the lead calls listed in D370–D374.
- Lawyer: a consent per purpose (`coach`, `meal_photo`) as the basis, and the privacy text that names meal photos
  (Vertex AI as the route, no photo kept, drafts 24 h). Until a version names it, `NamesMealPhotoAI` is empty.
- scoring-scientist: brief 5.7 (`measured` or `estimated` for a fuel day mostly from unedited photo amounts; does the
  fuel term fire). The contract keeps `draft_item_id` on confirm so the answer can be computed; the wire marker comes
  with that decision.
