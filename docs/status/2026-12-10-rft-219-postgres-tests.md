## README: how to run the Postgres-backed tests locally (2026-12-10)

- **PR.** `docs: how to run the Postgres-backed tests locally` (branch `chore/rft-219-readme-how-to-run-the-postgres-backed-te`), RFT-219.
- **Done.** README section 1 ("Backend locally") has a "Tests that need Postgres" paragraph. It starts a throwaway
  container from the same `postgres:17-alpine` digest as `ci.yml` on port 5433, sets `RYFT_TEST_POSTGRES_URL`,
  runs `go test ./...` in `backend/` and removes the container. The compose database is not used for these tests,
  because its role and volume differ from CI's and trust auth or a different role makes the password tests fail.
- **Open.** Nothing. The commands were not run here (documentation only; no containers started).
- **Deploy.** Nothing to deploy: the merge ships a README change only.
