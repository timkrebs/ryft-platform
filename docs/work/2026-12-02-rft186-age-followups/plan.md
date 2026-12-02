# RFT-186: RYFT Age follow-ups before testers (2026-12-02)

Brief: head-architect, from RFT-186 (the remainder of the #301 and #303 review rounds). Branch `age/rft186-followups`
from `origin/main` e894ffc2 (#305 included).

## Tickets (one PR)
| # | Item | Owner | Acceptance |
|---|------|-------|------------|
| 1 | Resting HR: latest positive same-day reading; admission rejects nonpositive `rhr` | Codex draft → lead | test fails on main, passes after; omitted and late-zero cases |
| 2 | Rescore chunks on civil UTC dates | Codex → lead | Santiago midnight transition at a chunk boundary: every date once |
| 3 | Check-in delete invalidates held weeks + `age_rev` | Codex → lead | delete removes the window's weeks, bumps rev; stale save refused |
| 4 | Equal-timestamp HR records collapse to the positive one | Codex → lead | both orders same zone minutes |
| 5 | In-bed-only sources ranked by union | Codex → lead | nested record no longer wins; Sleep/Recovery unchanged without in-bed-only data; goldens |
| 6 | Hint for zeros-only day; `locked` vs stored age; no-consent rebuild | Codex → lead | per item, or described |
| 7 | Weigh-in eligibility at one post-lock timestamp | Codex → lead | future-dated weigh-in case |
| 8 | Flag update vs weight re-send | Codex → lead | simplest safe rule or described |
| 9 | OPERATIONS line: rollback targets all have the `age_rev` check | lead | doc line |

Versioning: scoring model `2026.12.2`, D351, API.md changelog, SCORING.md. Migration 0093 only if needed.

## Verification
`make lint`, `go vet ./...`, `go test ./...`, `make cloudrun-check`; CI green incl. `pooler` twice; code-reviewer on
the diff. Store integration tests run only in CI (no local Postgres).

## Owner, after merge (not in this PR)
deploy.yml rolls the services; then the rescore job (OPERATIONS → Rescoring → Every account on GCP), `-days 455`
unless the review says otherwise.

## Fix round: architect's Codex review of 30d385a5 (2026-12-02)
One round, commits on top, no force push. Tests first (each fails on 30d385a5).
- **F1 (backend-engineer)**: a check-in delete erases Age weeks and the next read rebuilds only back to the oldest
  surviving row or 12 weeks. Fix: the delete records the earliest erased week (`users.age_rebuild_from`, migration
  0093) with the `age_rev` bump; the next read's range reaches back to it (within the 52-week retention); a successful
  save clears it under the same revision guard. Test: 26 stored weeks, delete the oldest week's Sunday check-in, the
  next read rebuilds all 13.
- **F2 (scoring-scientist)**: night and nap cutoffs from the civil date and their clock times, not elapsed hours from
  the day start. Test: America/Santiago 2026-09-06, a 40-minute block ending 20:30 counts in one window only.
- **F3 (scoring-scientist)**: workout coverage from the intervals the day curve integrated (crossing the boundary
  included); the average-HR fallback only for uncovered time. Test: the training-load total for 18:00(0)/18:07/18:12
  with a workout ending 18:10 counts 18:07–18:10 once. `cmd/api/days.go` is RFT-188's: not touched.
- Goldens: no stored Sleep, Recovery or Strain change outside these cases. Lead: D351, STATUS, review.md, CI ×2.
