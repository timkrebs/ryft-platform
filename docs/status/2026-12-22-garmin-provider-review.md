## Direct provider review, RFT-111 A (2026-12-22, D451)

- **PR.** `connect/garmin-provider` into `main`, round 1 on `a67d2faa`. Changes are uncommitted.
- **Done.** Addressed A1–A10. The api keeps rotated credentials across consent changes, retries
  unconfirmed deregistrations and attempts cleanup after an incomplete exchange. Migration 0119
  dates permissions so delayed notices cannot undo a reconnect. Updated the provider checks,
  compose fake, account deletion contract and D451. The provider remains off.
- **Checks.** Formatting, build, vet, focused Go tests, API examples, migration numbering, lint,
  `make cloudrun-check` and `bash scripts/tests/check_cloudrun_test.sh` passed. The sandbox blocks
  loopback listeners in the full Go suite. Postgres tests skipped here.
- **Open.** The lead runs `cd backend && go test ./...` with loopback and a throwaway Postgres,
  then `make smoke` at the repository root. Endpoint confidentiality and activation remain with the owner.
- **Deploy.** No manual command. The eventual merge to `main` runs `deploy.yml`, including 0119.
