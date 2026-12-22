## Direct Garmin provider, RFT-111 A (2026-12-22, D451, D456)

- **PR.** `connect/garmin-provider` into `main`, D456 follow-up uncommitted.
- **Done.** Server-side OAuth, rotating refresh, deregistration retries and notice processing. Migration
  0119 lets ingest check permissions before writing every record. The generic Garmin hook answers 404.
  The activation check requires both api-only credentials pinned by number, five URLs and a cap.
  Terraform defines the client id container and grants access only to `ryft-api`. The owner added
  version 1 of `connect-garmin-client-secret`. The provider stays off.
- **Checks.** Formatting, vet, lint, the config and Garmin Go packages, `make cloudrun-check` and
  `bash scripts/tests/check_cloudrun_test.sh` passed. The sandbox blocks loopback in the full Go
  suite. The Terraform guard and IAM tests need the Google providers, unavailable offline here.
- **Open.** Run `cd backend && go test ./...` with a throwaway Postgres and loopback, then `make smoke`
  from the repository root. PR B owns delivery routes and mapping. The owner confirms provisional
  shapes and reviews activation separately.
- **Deploy.** Merge to `main` runs `deploy.yml`, including migration 0119. After merge the owner
  follows [the targeted plan and hidden prompt](../OPERATIONS.md#provision-garmin-credentials-before-activation-d456)
  to provision `connect-garmin-client-id` and run `put connect-garmin-client-id`. Only the activation
  PR pins the returned version and the client secret in `deploy/run/api.yaml`.
