# C1 — the coach note's contract: fields, AI consent, the model gateway's gates (RFT-169)

Package C1 of the owner's build brief (3 Dec). **Contract and decisions only**: `docs/API.md`, `docs/DECISIONS.md`
(D366–D369, reserved), `docs/COACH.md` (new), `docs/SCORING.md` (CB1's definition), the Swift mirror and the Go wire
types (types only, D358's precedent). No handler, no store, no migration, no service, no Terraform: that is C2. One
PR, `RFT-169`, ready, no merge. Codex r1/r2 are the architect's.

## Base

- `origin/main` at `85d6ccb0` (A1, A2, B1 merged). A3 (#324, `feat/coach-loop`) and B2 (#323, `feat/plus-entitlement`)
  are in review: C1 builds on their contract text (the decision log D361, the feature map D362). D366–D369 go after
  D365 (not at the end, where A3 and B2 append). **Textual conflicts expected** (code review, CR5): the consent
  withdrawal line (#324), the Screens table next to #323's row, and the changelog's top rows (all three). **One
  semantic one:** #324 rewrites the brief's `Served.` paragraph to end "No field asks the entitlement."; whichever PR
  merges second appends "except `plus` (D366)". The example tests survive either order (they compare maps, and the
  new fields are `null` on both sides).

## Tickets

| # | Ticket | Owner | Acceptance |
| --- | --- | --- | --- |
| T1 | D366–D369 and `docs/COACH.md` (the gateway, the gates, the prompt's fixed requirements, the validator, the test set's contract) | platform-lead | Every owner decision of the brief is written down once; the gates list has one test named per gate for C2 |
| T2 | API.md: `CoachBrief.plus` (`CoachPlus`, `CoachNote`, `CoachNoteSegment`), `POST /v1/coach/note`, `GET /v1/coach/notes`, the AI consent (`User.ai_consent`, `POST /v1/me/ai-consent`), `coach.enabled`'s text, the Screens table, changelog, Swift mirror; the Go wire types in `internal/model` with schema snapshots; CB1–CB6 answered | api-contract-owner | `make check-api-doc` green; every new shape has an annotated `json` example decoded strictly; the nine brief examples carry `"plus": null`; `check_swift` typechecks; no field renamed or removed |
| T3 | Review: contract fidelity and the Go types | code-reviewer | Findings in `review.md`; blockers fixed and re-verified |
| T4 | Review: consent, the processor, outflow, the gates | security-privacy-reviewer | Same |

Order: T1 → T2 → T3 ∥ T4 → fixes → PR → CI (foreground).

## Risks

- The brief's examples are counted by `scripts/check_swift.sh` (9 + 1): C1 keeps the count and adds `"plus": null`
  to each, and puts the note's shapes in their own blocks.
- A3 (#324) edits the brief section's header and a few lines of the brief text; C1 edits other lines. A conflict
  is resolved by keeping both.
- `User` gains `ai_consent` (pointer, always present, `null`): the current server serves `null` from the merge on,
  which is true (nobody has decided). Same for `CoachBrief.plus` (`null`: the coach is off for everyone).
- Model freeze 13 Dec – 1 Jan: nothing here moves a stored number or a model version. CB1 adds a value computed on
  read (no rescore) and is served by C2, not by this PR.

## Rollback

Revert the PR. Nothing is served, stored or called by it; the two new wire fields are `null` everywhere.

## Needs the owner (not in this PR)

- Vertex AI quota (Google sales) and the decision to switch `COACH_MODEL_CALLS` from `off`.
- The privacy text that names the coach (Vertex AI as the route, the AI consent, the notes, their retention) and the
  lawyer's answer to plan section 10, before `NamesCoachAI` gets a version.
- The questions in the report (D366–D369 → "Owner questions").
