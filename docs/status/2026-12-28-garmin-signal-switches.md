## Garmin overnight series made safe while off (2026-12-28, D471, D472)

- **PR.** Branch `connect/garmin-signal-switches` from 96dd43b3 (after #498). It includes the deploy half (af1cb280):
  two ingest env switches in `deploy/run` with their check and render rows.
- **Done.** Each overnight series (breathing, oxygen) has its own bound, `connect.MaxSeriesRows` = 1440, apart from
  the segments' 600. A larger series drops whole and alone. Nights of 8, 10 and 12 hours at 60 s keep both series
  and every segment, in the parser and in the consumer's screen.
- **Replace.** `Records.Series` / `DirectRecord.Series` name the series read, and the store replaces or deletes
  only those, so a switch turned off never deletes stored points. Points kept while off move to the correcting
  record, so a later correction with the switch on removes them whatever its span. A correction with the switch on
  still removes omitted series.
- **Oxygen.** A series that reads as a fraction (every value in (0,1]) is refused whole: no factor is assumed.
- **Shape line.** While a switch is off, ingest logs `garmin sleep series shape` once per row revision (series,
  points_bucket, spacing_s, unit_class; no ids, values or request fields), including rows stored in a batch. It is
  proposed; the owner may drop it.
- **Other.** Direct inserts are pipelined. Both decisions are drafted as proposed.
- **Controls.** This PR adds two ingest env switches, `CONNECT_GARMIN_SLEEP_RESPIRATION` and
  `CONNECT_GARMIN_SLEEP_OXYGEN`, both `off` in `deploy/run/config.env`. No migration, no model version, no policy
  version.
- **Open.** The owner decides D471 and D472, including whether to keep the shape line. Neither series is named in
  any privacy text for Garmin, the unmerged 2026-12-23 draft (#462) included, so activation needs a later privacy
  version. Respiration changes Recovery, its baseline and `HasNight`, so it needs a model release (number from the
  head architect) and a rescore. Oxygen is display only. Read the evidence first: spacing × hours must stay under
  1440, and unit_class must be percent before oxygen goes on. Activation is a later PR.
- **Deploy.** After review and merge: `gh run list --workflow deploy.yml --branch main --limit 3`, then
  `gh run watch RUN_ID --exit-status`. Both switches stay off. Rollback is a revert: no data or schema change.
- **Checks.** `make lint`, `go vet ./...`, `go test ./...` and `make cloudrun-check` in the worktree. The Postgres
  tests skip locally, are desk-checked here, and run in CI: store replace, relabel across off→on, long night once,
  and the consumer's switch on/off/correction.
