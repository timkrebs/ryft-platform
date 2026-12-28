## Garmin re-delivery for the pilot account (2026-12-28, follow-up 2026-12-29; D475 proposed)

- **PR.** #511 (draft), branch `connect/garmin-backfill`. Plan, design, review and ranking report in
  `docs/work/2026-12-28-garmin-backfill/`. Decision `docs/decisions/D475-garmin-redelivery.md`. Migration 0132.
- **Done.** The key-only admin route `POST /v1/admin/users/{id}/garmin/backfill` runs the call in the api, the only
  token holder. An expired token is refused, never refreshed, and nothing writes to the connection. A claim row and
  an advisory lock come before the call. The `cmd/garmin-backfill` client dry-runs by default, sends with `-request`
  chunk by chunk, and stops on the first refusal. All five settings (two URL templates, three limits) are Secret
  Manager pins by version in `config.env`, api only, pilot only, all limits or none. Ranking by the applied record
  (0132: `record_version`, `record_received_at` on `sleep_segments` and `samples`): an older arrival never replaces a
  newer one, and a provisional never replaces a final, whether or not the inbox row was purged.
- **Synthetic report.** In a 90-night pilot history, 60 of 180 stored records change: sleep on 15 nights (the newer
  final stays, 460 instead of 420 min) and HRV on 45 nights (the stored copy stays, +6 ms or +3 ms).
- **Open.** Rows applied before 0132 whose inbox row is already purged carry no version. They rank lowest, so the old
  rule applies to them until a newer copy arrives. The `garmin-replay -effect` preview still predicts stale only by
  finality (after #500). Nights before the connection date are refused.
- **Order.** HRV first (RMSSD, scores after #497). Sleep only after D471 and the #501 activation.
- **Deploy.** Merge → `deploy.yml`: the migrate job applies 0132 (10 s statement timeout; a failure rolls back and
  blocks the roll), then the api and ingest roll. Then the owner: `terraform plan`/`apply` (10 to add), five secret
  versions (values in the api's start-up range), a config PR with the five pins, a dry run, `-request`, and
  `garmin-inventory.sh` (#500).
