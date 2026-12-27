## Installation-bound APNs addresses (2026-12-27, D327, D429)

- **PR.** `fix/push-install-binding` and matching iOS branch.
- **Done.** Optional UUIDv4 nonce per install and sign-in. Registration and the delivery lock cover the nonce. Every APNs submission for upgraded bindings carries an opaque address. Old registrations retain D429.
- **Open.** Confirm the decision number with the architect. Recheck migration numbering before merge. Physical-device validation of delayed alerts and refreshes across a switch remains. Retire legacy addressing only after supported clients migrate.
- **Deploy.** Merge platform first. Run `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status`. Confirm migration 0127, notify and api serve the new build before releasing iOS. Old binaries ignore the column but cannot send usable alerts to upgraded clients, so keep nonce-aware versions after app release.
- **Verification.** Full local Postgres 17 run, API and notify roles, Go vet, notify race tests, lint, Cloud Run checks, local smoke and Swift decoding passed. The iOS simulator passed 140 focused tests. No production writes. D327 compares issue times only when available and strictly ordered. Tied issue times cannot establish registration order. A mismatched address always fails the upgraded client's recipient check.
