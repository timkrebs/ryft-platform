## Garmin re-delivery for the pilot account (2026-12-28)

- **PR.** #511 (draft), branch `connect/garmin-backfill` from 18195cef. Plan, design, review in
  `docs/work/2026-12-28-garmin-backfill/`.
- **Done.** Key-only admin route `POST /v1/admin/users/{id}/garmin/backfill`, the call in the api (sole token
  holder; expired token refused, never refreshed; no connection write). Claim row and advisory lock before the
  call. `cmd/garmin-backfill` client: dry run by default, `-request` chunk by chunk, stops on the first refusal.
  Arrival through the inbox and D468, tested. Secrets `connect-garmin-backfill-{sleep,hrv}-url` (Terraform, not
  applied); limits empty in `config.env`, so the route answers `not_configured`. No migration, no decision number.
- **Open.** After the inbox row is purged (30 days), an older final copy replaces a newer night (D468 store ranking;
  pinned, documented). Nights before the connection date are refused (`history: none`); going further back needs the
  contract, the privacy text and a version. Postgres tests run first in CI.
- **Recommended order.** HRV first (stored as RMSSD; it scores after #497). Sleep only after D471 and the breathing
  and oxygen activation (#501): a re-delivered sleep keeps those series only if the switch is on at arrival.
- **Deploy.** Merge → `deploy.yml` rolls the api only. Then the owner: `terraform plan`/`apply` in `infra/gcp` (4 to
  add), secret versions, a config PR with the versions and limits, a dry run, `-request`, `garmin-inventory.sh` (#500).
