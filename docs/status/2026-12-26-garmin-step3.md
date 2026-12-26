## Garmin step 3: apply instead of hold, the replay, the delivery state (2026-12-26, D468)

- **PRs.** #488 `garmin/apply-step3` (step 3, changes scores, under the freeze) and #489 `garmin/delivery-state`
  (step 3b, migration 0123, no score change). Plan, effect and reviews: `docs/work/2026-12-26-garmin-step3/` on #488.
- **Done.**
  - `CONNECT_GARMIN_APPLY` (ingest, off by default) applies Garmin sleep and hrv through the normal direct path.
  - Ranking: final over provisional, newer arrival over older, never a sum.
  - The tick drains held rows (held → processed, never pending).
  - `scripts/garmin_replay.sh` for exactly the two failed parse rows, with read-only `-check` and `-effect`.
  - `Connection.deliveries` for the app.
  - Garmin's RMSSD is stored but moves no score until step 4.
- **Open.**
  - The owner's freeze exception for #488.
  - The replay before 30 Dec 06:00 UTC.
  - Step 4 (HRV metric), step 5 (one night per real night: the same-vendor rule in `docs/API.md` isn't
    implemented yet).
  - A published privacy text naming direct connections before anyone but the owner is applied.
- **Deploy, in order.**
  1. Merge #489 (any time): migrate applies 0123, api rolls.
  2. Freeze exception, then merge #488: ingest rolls with the switch off.
  3. `./scripts/garmin_replay.sh -user <uuid> -check`.
  4. A one-line PR setting `CONNECT_GARMIN_APPLY=on` in `deploy/run/config.env`, merged within minutes.
  5. `./scripts/garmin_replay.sh -user <uuid> -apply`.
  6. `./scripts/garmin_replay.sh -user <uuid> -effect`.
  - Rollback: the switch off, never an older ingest image.
