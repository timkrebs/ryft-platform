## Garmin overnight series made safe while off (2026-12-28, D471, D472)

- **PR.** Branch `connect/garmin-signal-switches` from 96dd43b3 (after #498). It includes the deploy half (af1cb280):
  two ingest env switches in `deploy/run` with their check and render rows.
- **Done.** Each overnight series (breathing, oxygen) has its own bound, `connect.MaxSeriesRows` = 1440, apart from
  the segments' 600. A larger series drops whole and alone. Nights of 8, 10 and 12 hours at 60 s keep both series
  and every segment, in the parser and in the consumer's screen.
- **Replace.** `Records.Series` / `DirectRecord.Series` name the series read, and the store replaces or deletes
  only those, so a switch turned off never deletes stored points. Points kept while off move to the correcting
  record, so a later correction with the switch on removes them whatever its span. An enabled series clears old points on omission.
  Rejected series leave stored points intact.
- **Follow-up.** The 2027-01-02 revision rejects fractional and mixed oxygen series and removes
  the proposed telemetry for disabled series. See the latest #501 fragment for release conditions.
- **Other.** Direct inserts are pipelined. Both decisions are drafted as proposed.
- **Controls.** This PR adds two ingest env switches, `CONNECT_GARMIN_SLEEP_RESPIRATION` and
  `CONNECT_GARMIN_SLEEP_OXYGEN`, both `off` in `deploy/run/config.env`. No migration, no model version, no policy
  version.
- **Open.** Confirm units and cadence and follow D471 and D472 before activation. Both switches stay off.
- **Deploy.** After review and merge: `gh run list --workflow deploy.yml --branch main --limit 3`, then
  `gh run watch RUN_ID --exit-status`. Both switches stay off. Rollback is a revert: no data or schema change.
- **Checks.** `make lint`, `go vet ./...`, `go test ./...` and `make cloudrun-check` in the worktree. The Postgres
  tests skip locally, are desk-checked here, and run in CI: store replace, relabel across off→on, long night once,
  and the consumer's switch on/off/correction.
