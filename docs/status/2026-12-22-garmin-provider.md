## Direct Garmin provider, RFT-111 A (2026-12-22, D451)

- **PR.** `connect/garmin-provider` into `main`, working tree only.
- **Done.** Server-side OAuth, rotating refresh, deregistration retries and notice processing. Migration
  0119 lets ingest check permissions before writing every record. The generic Garmin hook answers 404.
  The deployment check requires the api credentials, URLs and cap together when activating.
- **Open.** Run `cd backend && go test ./...` with a throwaway Postgres and loopback, then `make smoke`
  from the repository root. PR B owns delivery routes and mapping. The owner confirms provisional shapes,
  provisions a secret version and reviews activation separately. The provider stays off.
- **Deploy.** No manual command. The eventual merge to `main` runs `deploy.yml`, including migration 0119.
