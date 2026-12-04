# A3 · The loop closes: fuel term, rest-day rule, decision log, guardrail (RFT-170)

Package A3 of the owner's build brief of 2026-12-03. Contract on `main`: #316 (A1: D358–D361, `SCORING.md` →
Daily brief, vectors F1–F9, E1–E17b, E18 a–d) and #321 (A2: the read, D376). Codex drafts, the platform lead owns
it. Branch `feat/coach-loop` from `origin/main` `85d6ccb0`, worktree `.claude/worktrees/coach-a3`.

Numbers: migrations **0097** and **0100** only (0098–0099 belong to #323; the runner checks each version, so 0097
after them is safe). Decisions **D379–D380** only. No scoring `ModelVersion` bump: if a stored score would move,
stop and ask (model and score freeze from 13 Dec). The **coaching** version moves (D360).

## Tickets

| # | Ticket | Owner | Acceptance |
| --- | --- | --- | --- |
| 1 | Plan (this file) | platform-lead | criteria, owners, rollback, user steps |
| 2 | Rules 1–2, tests first: the fuel term (`fuel_low` from the gate, `avail` on complete days, the tag, the balance against `ref`, `eat_to_plan` days, the fuel reasons), the deficit decision (signals, rows 1–5, loosened = M − deficit/2, paused = M, carbs first, protein constant, fat at its floor), the class from target as a carbohydrate ceiling within the energy; the plan-side variants as pure functions | scoring-scientist | every vector E18 a–d, c′, F2's fuel block, E1–E17b's fuel rows a test; the total shift never passes −2.5; protein equal across every variant of a day; `go test ./internal/scoring/ ./internal/periodization/` green |
| 3 | Design for 3–5: where the brief is assembled so the producers can compute it, the decision log event and tables (0097, 0100), pending records and the rebind, the guardrail period, the producer consent check, `PRIVACY_POLICY_VERSION` for each producer | platform-architect | `design.md` in this folder; D379 text |
| 4 | Draft: wiring of 2 into the read and the plan variants (frozen rows, `GET /v1/coaching/daily-briefing` serves the same variant), the decision log (D361), `GET /v1/coach/decisions`, `MORNING_SCORE_BODY_BRIEF`, `COACH_GUARDRAIL`, the golden test's A3 mask table emptied, #321's Codex r2 residual store test | Codex (`--write`, from `.codex-prompt.md`) | tests in the prompt exist and pass; `go vet`, `go test`, `make lint`, `make cloudrun-check`, `make check-api-doc`; `codex-notes.md` |
| 5 | Behaviour review first (invariants 1–5, 8–10 of 4.1) | platform-lead | `review.md` |
| 6 | Review: security-privacy-reviewer (decision log, notifications, consent, logs), then code-reviewer | read-only | findings in `review.md`, no open blocker |
| 7 | Fixes, D379–D380, D376 amended ("closed by A3"), STATUS, PR | platform-lead + owners | one ready PR, CI green |

Order: 1 → (2 ∥ 3) → 4 → 5 → 6 → 7.

## Acceptance (A3's row of 4.2)

- Each `SCORING.md` vector is a test (E18 a–d every one). The total shift never passes its floor (−2.5).
- Jonas serves `ease` 6.7–10.7, deficit `loosened`; the guardrail example serves `recover` 6.0–10.0 with its
  guardrail; the API golden test's A3 mask table is empty.
- The decision log: one row per account and day through the outbox, idempotent on replay, absent before a naming
  consent (`model.NamesCoachDecisions` stays empty), deleted on withdrawal, re-consent rebinds pending work;
  D361's two scenario tests; `GET /v1/coach/decisions` as API.md says.
- `MORNING_SCORE` carries the brief body (`MORNING_SCORE_BODY_BRIEF`, one key, no argument); still one morning
  notification; API.md's five-stance payload table byte-equal. `COACH_GUARDRAIL` once per period across
  `YELLOW`/`RED`; the `YELLOW→YELLOW` vs `YELLOW→RED` byte-equal test.
- The residual: a frozen row whose shown and `recovery_off` plans differ, read with `recovery.checkin` on and off,
  exact target each time, both equal to the live walk.

## Out of scope

The app (A4), flags (no flag moves), deploy, Terraform apply. The sex rule for load (A2's finding: the brief's
load ignores sex, the day read applies the Strain sex rule; both lists empty) is an open question in the PR body.

## Risks

- A stored N2R number moving through a variant: the N2R budget and adherence must keep reading the
  rule-independent plan (test). If anything moves a stored score: stop and ask.
- A new topic or subscription needs a Terraform apply by the owner before the producer is switched on.
- Health data in logs or on the lock screen: security-privacy-reviewer.

## Rollback

Revert the PR. The tables are additive and empty for everyone (no privacy version names the log); the flag stays
on its allow-list.

## Needs the owner (filled at the end)

See the PR body.
