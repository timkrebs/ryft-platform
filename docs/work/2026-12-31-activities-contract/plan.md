# P1 · Activities contract — plan (2026-12-31)

Brief: head architect P1 (the owner's order of 2026-12-30). One PR, branch `contract/activities-p1` from
origin/main `2cdc0265`. Decisions D480, D481 (from the brief). No migration, no route served, no deploy.

| # | Ticket | Owner | Acceptance |
| --- | --- | --- | --- |
| T1 | Design: shapes, rules, access matrix, 58-term mapping (`design.md`) | platform-lead | every brief point decided or listed as a decision need |
| T2 | Go types `internal/model/activity.go`, schema snapshots, contract registry | backend-engineer | `check-api-doc` strict decode of every example |
| T3 | Pure rules `internal/activities` (validate, days, pace, decide put/delete/get, predates) | backend-engineer | fixtures green |
| T4 | GPS keys allow-list-only (`flags`), admin test | backend-engineer | rollout > 0 → 422; evaluation ignores rollout |
| T5 | Fixtures (15 cases) + reference-store runner, tests first | test-engineer | every case's steps and read state pass; mutation bites |
| T6 | `docs/API.md` → Activities, route rows, changelog 2026-12-31 | api-contract-owner | `make check-api-doc` green; planned codes outside the closed table |
| T7 | D480, D481, status fragment | platform-lead | `make docs-check` green |
| T8 | Review: code-reviewer, security-privacy-reviewer | reviewers | findings in `review.md`, blockers fixed and re-verified |
| T9 | Gate + PR + CI | platform-lead | lint, vet, test (with Postgres), cloudrun-check, smoke; CI green |

Risks: the changelog line collides with #522 (2026-12-30): expected merge order #522 → P1, the second one keeps
both entries (ours first). The allow-list guard is the only live change. Rollback: revert (docs and pure code).

Needs the user: none for the merge; the owner decisions in design §9 before P2 serves writes.
