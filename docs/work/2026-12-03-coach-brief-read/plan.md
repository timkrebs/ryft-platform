# A2 · The daily brief read from existing fields (RFT-170, RFT-204)

Package A2 of the owner's build brief of 2026-12-03. Contract on `main` (#316, A1: `docs/API.md` → Coach — the
daily brief, `docs/SCORING.md` → Daily brief, D358–D361); #314 (D354–D357, D375) on `main`. Codex drafts, the
platform lead owns it. Numbers: D376 (if needed), migration 0097 (only if unavoidable: not used). Branch
`feat/coach-brief-read` from `origin/main` `fa94b0c3`.

## Scope

`GET /v1/coach/brief[?day=]` computed on read from stored fields: stance, the D331 range after the load shift,
confidence per pillar, calibration, `setup`, `yesterday` (no decision rows exist before A3: `stance` `null`,
`effect` `[]`), levers, `stale`, the `recover` sleep window, the `fuel` block as the frozen plan serves it. Behind
`today.recommendation` (`404` without a `code` when off, after `400`/`422`); allow-list only (no flag change here).
No stored score moves, no scoring-version bump, no rescore, no migration.

**Not A2 (A3):** the fuel term's signals (`fuel_low` from `avail`, the tag, the balance), `recover` from `avail`
`RED`, guardrails, `eat_to_plan`, the deficit decision and its variants, the class from target, the decision log,
the notifications. A2's rule functions take the fuel signal as an input so that A3 plugs in the computation; the
handler passes "not low" (D376).

## Tickets

| # | Ticket | Owner | Acceptance |
| --- | --- | --- | --- |
| 1 | Plan, `.codex-prompt.md` | platform-lead | this file |
| 2 | Draft: pure rules + vectors first, store reads, handler, golden test | Codex (`--write`) | tests below exist and pass; `go vet`, `go test`, `make lint`, `make cloudrun-check`, `make check-api-doc` |
| 3 | Behaviour review (invariants 1, 3, 4, 5, 8, 9, 10) | platform-lead | `review.md` |
| 4 | Review | code-reviewer; security-privacy-reviewer (consent gates, `sex`) | no open blocker |
| 5 | Fixes, D376, STATUS, PR | platform-lead | CI green |

## Acceptance (the A2 row)

- Mara `build` 11.2–15.2 and Jonas `ease` 6.7–10.7 as drawn (pure-rule vectors F1, F2).
- No food log → `confidence.fuel` `missing`; the brief still served (F6, E6).
- `null` recovery → recovery `missing`, overall `low`, never `build` (F9, E8).
- Flag off → `404` without a `code`.
- `sex` read only under `NamesSexInCoaching` (empty): the brief equals itself with and without a profile sex.
- Every A2-relevant SCORING vector is a test; the API examples' A2 fields are produced by the handler.

## Risks and rollback

Risk: the served brief before A3 differs from the drawn Jonas (no fuel signal served): recorded in D376 and the
PR. The flag stays allow-list only. Rollback: revert the PR; nothing is stored.

## Needs the user

Nothing to run. Merge rolls `api` only (no migration).
