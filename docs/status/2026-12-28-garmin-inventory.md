## Garmin: a read-only inventory for the pilot account (2026-12-28)

- **PR.** Branch `connect/garmin-inventory` from 96dd43b3; no PR number yet.
- **Done.** `garmin-replay -inventory -user <uuid> -from YYYY-MM-DD -to YYYY-MM-DD` (store
  `GarminInventory` in `backend/internal/store/garmin_inventory.go`): link, blocked, zone, consent
  naming Garmin, permission names; per local wake day, signal (HRV, respiration, SpO2) and source
  (direct, Apple Health) the delivery, its state and hours left, samples stored and in the night
  window, the day value and a reason from a closed list; the earliest usable day; the replay pair's
  readiness. One checked `READ ONLY` transaction as `ryft_ingest`; prints no value, id, payload or
  database error. `docs/OPERATIONS.md` → Garmin: the inventory (read only).
- **Day value.** `daily_scores` is not readable as `ryft_ingest`; the value is computed from the
  stored rows through scoring's read, in a new file `internal/scoring/inventory.go`
  (`DayStart`, `OvernightSpan`, `OvernightOf`, `OvernightSource`, `InventoryHRVType`); scoring's
  existing files are as on main. `OvernightSource` repeats `overnightMean`'s pick and a test pins
  it; an engine test records `loadNight`'s read bounds (Berlin nights over both clock changes, one
  from 23:30, a day without a night) and compares them. No number moves, no model version.
- **Review round 2.** A day scoring closed unscored (`closed_reason`) is `closed`, not a value;
  HRV deliveries are placed by the night's end; `window` is the window scoring reads; another
  vendor winning is `other_source_won`; a failed row without a processing time has no countdown;
  permissions print as our labels (`health`, `activity`, `other`).
- **Summary and stored scores (2026-12-30).** The day tables gain `summary` and `sum_win` for
  Garmin HRV: a stored Garmin RMSSD night summary (end after start, value above 0) on the wake day
  of its end, and whether it starts inside the window scoring reads; 5-minute points, a value of 0
  and Apple Health's HRV never count. The optional `SCORES_DATABASE_URL` (`ryft_api`, SELECT on
  `daily_scores` since 0009) adds `stored scores (daily_scores):` after the window table, one row
  per wake day (`row`, `model` as a version or `other`/`none`, `hrv_ms` presence, `hrv_metric`
  `rmssd`/`sdnn`/`none`/`other`, `coverage` `rmssd`/`sdnn`/`absent` as `GET /v1/days/{day}` returns
  it on 2026.12.5) and a counts line, read by store `InventoryScores` in its own checked
  `READ ONLY` transaction. Unset: one line, exit 0. A failed scores step exits 3, prints nothing on
  stdout, no URL, account or database error. Every read runs before anything prints.
- **Owner command (pilot window).** `DATABASE_URL=… SCORES_DATABASE_URL=… scripts/garmin_replay.sh
  -inventory -user <uuid> -from 2026-12-24 -to 2026-12-30` (placeholders; `docs/OPERATIONS.md` →
  Garmin: the inventory).
- **Not changed.** No migration, grant, decision, model version, API, deploy or config change.
- **Checks.** `make lint`, `go vet ./...`, `go test ./...`, `make cloudrun-check`. The Postgres
  tests (states, reasons, hours left, both sources, a night outside the window, an empty, a blocked
  and an unknown account, the read-only refusal, the full path with no value or id in the output;
  since 2026-12-30 the summary cases, the stored scores as `ryft_api` and their read-only
  transaction refusing a write, and the full path with `hrv_ms` 61.234 never printed and an
  unreachable scores database exiting 3) skip without `RYFT_TEST_POSTGRES_URL`; CI's `test` and
  `pooler` jobs run them, first in CI for the 2026-12-30 ones.
- **Open.** The owner runs it once against production (the command in OPERATIONS) and reads the
  replay line; the expected answer is `no`. Consent names Garmin only once 2026-12-23 is on the
  direct-connection list.
- **Open: #497.** `InventoryHRVType` is SDNN; `TestInventoryHRVTypeIsTheNights` asserts it equals
  `nightHRVType`. #497 (connect/overnight-metric) deletes `nightHRVType`: whichever PR merges second
  fails that test's compile and must adapt the constant (and, if `loadNight` changes its read, the
  helpers in `inventory.go`).
- **Deploy.** Nothing deploys: a command-line tool run from the owner's machine.
