## Garmin overnight series made safe while off (2026-12-28, D471, D472)

- **PR.** Branch `connect/garmin-signal-switches` from 96dd43b3 (after #498). Go half only; deploy templates and
  check scripts are not touched.
- **Done.** Each overnight series (respiration, oxygen) has its own bound, `connect.MaxSeriesRows` = 1440, apart
  from the segments' 600. A larger series drops whole and alone. Nights of 8, 10 and 12 hours at 60 s keep both
  series and every segment, in the parser and in the consumer's screen. `Records.Series` /
  `DirectRecord.Series` name the series read, and the store replaces or deletes only those, so a switch turned
  off never deletes stored points. A correction with the switch on still removes omitted series. An oxygen series
  that reads as a fraction (every value in (0,1]) is refused whole: no factor is assumed. While a switch is off,
  ingest logs `garmin sleep series shape` (series, points, spacing_s, unit_class; no ids, values or request
  fields). Direct inserts are pipelined. Both decisions are drafted as proposed.
- **Controls.** `CONNECT_GARMIN_SLEEP_RESPIRATION` and `CONNECT_GARMIN_SLEEP_OXYGEN` stay off. No migration, no
  model version, no policy version, no config change.
- **Open.** The owner decides D471 and D472. Neither series is named in any privacy text for Garmin, so activation
  needs a new privacy version. Respiration changes Recovery, its baseline and `HasNight`, so it needs a model
  release and a rescore. Oxygen is display only. Read the shape lines for cadence and unit first: a cadence under
  60 s can push a long night over 1440. Activation is a later PR.
- **Deploy.** After review and merge: `gh run list --workflow deploy.yml --branch main --limit 3`, then
  `gh run watch RUN_ID --exit-status`. Nothing to switch. Rollback is a revert: no data or schema change.
- **Checks.** `make lint`, `go vet ./...`, `go test ./...` and `make cloudrun-check` in the worktree. The Postgres
  tests (store replace, long night once, consumer switch on/off/correction) skip locally, are desk-checked here,
  and run in CI.
