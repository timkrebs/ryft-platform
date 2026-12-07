You are implementing one ticket in the RYFT platform repository (this directory, a git worktree; your sandbox has
no git and no network).

First read `CLAUDE.md`, then `docs/work/2026-12-07-goal-profile-preconditions/plan.md` — it is the ticket and the
decided contract. Implement it exactly: the migration `0102`, the model, store and handler changes, the tests, the
`docs/API.md` section, Errors row and Changelog row, and `D381` in `docs/DECISIONS.md`. Where the plan says "the
way the repo does" (schema snapshots, error-code tables, doc checks), find the existing mechanism and follow it.

Rules:
- Go stdlib + pgx only; no new dependency. `gofmt` everything.
- Never edit an applied migration; touch nothing in `web/`, `infra/`, `deploy/`, `internal/scoring`.
- Never write AI attribution text anywhere (no "Generated with", no "Co-Authored-By", no tool or model names) in
  code, comments, docs or decisions.
- Keep the 422 age rule as is. No header must behave exactly as today.
- The compare-and-set must run inside the existing write transaction (row lock / `ON CONFLICT DO NOTHING`), never
  read-then-write across transactions.

Run before you finish, from `backend/`: `gofmt -l .`, `go vet ./...`,
`go test ./cmd/api/ ./internal/store/ ./internal/model/ ./internal/httpx/ ./internal/gate/`, and
`go test -count=1 -run 'APIDoc|DocChecker' ./internal/model/ ./internal/httpx/ ./internal/gate/`. Fix what fails.
Postgres integration tests skip without `RYFT_TEST_POSTGRES_URL`; write them anyway so CI runs them.

Finish with a short report: files changed, the tests you added (names), the check results, and anything you
could not do or decided differently from the plan (and why).
