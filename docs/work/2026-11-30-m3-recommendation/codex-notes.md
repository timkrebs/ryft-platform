# M3 implementation notes

## Changes by file

| File | Change |
| --- | --- |
| `backend/cmd/api/main.go` | Registered the three status routes and added the injectable status policy check. |
| `backend/cmd/api/status.go` | Validates writes before applying the rollout and consent gates, serves complete status history, and keeps removal available. |
| `backend/cmd/api/days.go` | Extends the shared Fitness lookback by one day when M3 is on and passes the same load inputs to the target calculation. |
| `backend/cmd/api/today.go` | Assembles the four day fields from the batched inputs, respecting calibration, check-in availability, and status. |
| `backend/cmd/api/trends.go` | Adds overlapping status periods to trend responses when allowed. |
| `backend/cmd/api/coaching.go` | Passes the API's status policy check to the live briefing. |
| `backend/cmd/api/status_test.go` | Covers validation, route gates, removal, privacy of every captured log line and error body, and sick mode for a briefing that still covers the previous day. |
| `backend/cmd/api/today_test.go` | Covers day and Trends reads, prior-day load with a missing score row, check-in recovery of zero, calibration, and flag and consent effects. |
| `backend/internal/db/migrations/0080_today_recommendation_flag.sql` | Seeds the flag enabled at 0% with an empty allow-list. |
| `backend/internal/db/migrations/0081_athlete_status_periods.sql` | Creates inclusive periods with the status and date constraints, account cascade, API grants, and Supabase RLS. |
| `backend/internal/model/account.go` | Defines the empty naming-policy list and exact-match check for athlete status. |
| `backend/internal/model/account_test.go` | Checks the profile-body and athlete-status code lists against the published privacy versions. |
| `backend/internal/model/days.go` | Adds all four score fields, the strain target shape, and its form states and reason values. |
| `backend/internal/model/status.go` | Defines status values, payloads, the flag and briefing reason, and the local-day lookups. |
| `backend/internal/model/trends.go` | Adds the status period array. |
| `backend/internal/model/contract_types_test.go` | Registers the four new API contract structs. |
| `backend/internal/model/testdata/schemas/DailyScore.json` | Adds the four nullable score fields. |
| `backend/internal/model/testdata/schemas/Trend.json` | Adds the status period array. |
| `backend/internal/model/testdata/schemas/StatusPeriod.json` | Snapshots the period shape. |
| `backend/internal/model/testdata/schemas/StatusPut.json` | Snapshots the paint request. |
| `backend/internal/model/testdata/schemas/StatusState.json` | Snapshots the status response. |
| `backend/internal/model/testdata/schemas/StrainTarget.json` | Snapshots the strain target. |
| `backend/internal/periodization/plan.go` | Makes a sick day's live plan use the existing protective rules. |
| `backend/internal/periodization/plan_test.go` | Pins the deficit suspension and carbohydrate floor even with optimal readiness and green availability. |
| `backend/internal/scoring/sleep_regularity.go` | Computes sleep regularity and social jetlag from the main sleep windows. |
| `backend/internal/scoring/sleep_regularity_test.go` | Pins both contract tables, invalid nights, gaps, local clocks across DST, and fractional midpoints. |
| `backend/internal/scoring/strain_target.go` | Combines the eligible load parts and computes the target in integer tenths. |
| `backend/internal/scoring/strain_target_test.go` | Pins both contract tables and the clamp guard across the full recovery range. |
| `backend/internal/scoring/trends.go` | Initializes the trend period array to an empty array. |
| `backend/internal/store/status.go` | Reads and paints periods, serializes writes and rechecks consent, supports erasure, and sanitizes period errors. |
| `backend/internal/store/status_test.go` | Adds PostgreSQL cases for paint boundaries, joins, retries, timestamps, consent, deletion, and merge. |
| `backend/internal/store/today.go` | Reads main-night windows and unsuperseded check-in recovery in batches. |
| `backend/internal/store/locks.go` | Records that athlete status uses the existing account apply lock. |
| `backend/internal/store/store.go` | Erases status periods during account deletion. |
| `backend/internal/store/delete_test.go` | Includes status periods in the owned-row count. |
| `backend/internal/store/merge.go` | Checks the destination grant before consent copying, preserves destination overlaps, and counts moved and dropped rows. |
| `backend/internal/store/coaching.go` | Applies sick mode to the designated live briefing date, including a previous day with a frozen plan. |
| `backend/internal/store/n2r.go` | Passes the optional briefing date through the live calculation. |
| `backend/internal/store/n2r_guidance.go` | Reads the briefing date's status in the same database snapshot and appends the readiness reason once. |
| `docs/API.md` | Marks the M3 contract served behind the flag, annotates examples, and adds an implementation changelog row. |
| `docs/SCORING.md` | Marks both scoring sections served behind the flag. |
| `docs/STATUS.md` | Adds the requested M3 implementation entry. |
| `docs/ARCHITECTURE.md` | Regenerates the package map test counts. |
| `scripts/smoke.sh` | Checks the status refusals and clearing in apikey mode with a fresh disposable account. |

## Implementation choices

- The day endpoints use the longer lookback when the flag is on. Sleep reads the same date window and uses each endpoint's stored offset to place it on its wake day's calendar. Seconds are discarded at minute resolution. Social jetlag keeps fractional midpoints and uses a small tolerance at the half-minute rounding boundary.
- Date input must be canonical `YYYY-MM-DD` in the supported Postgres calendar. A missing or empty status in an object fails closed-value validation. A malformed body uses a generic error message because decoder errors can echo client input. The existing HTTP body-size limit still returns 413.
- The status read for Today and Trends checks the authenticated account's naming policy again in the query that reads the periods. The live briefing checks the flag, grant, and status within its existing read transaction. Direct GET and removal follow the regular authenticated API chain and apply no M3 rollout or status consent gate.
- Paint joins touching same-status neighbors in both directions, including chains that a merge can leave adjacent. (Superseded in review: the join is backward only and `until` ends a same-status run; D332.) It preserves the original creation time for shortened, moved, or split period fragments and uses one database timestamp sampled after the account lock for changed rows. A repeat can refresh the painted row's timestamp and keeps residual rows intact. A `normal` retry with nothing left to remove has no row to update.
- Merge uses the destination's grant in force when the merge starts. A grant copied from the source later in that merge does not authorize transfer of periods. The merge result contains counts and a rule description.
- If the live briefing still describes yesterday, a current sick period for yesterday takes precedence over its frozen plan for this response only. Stored evaluations and historical plans receive no status input. Readiness and its display remain driven by the existing measurements.
- The app builds the account export from the API. The server has a Nutrition diary export, and check-ins are exposed through their own range route. The app can obtain all status periods from `GET /v1/me/status`.
- The January naming policy remains pending by contract. Tests exercise naming consent through injected policy checks.

## Verification

Go commands used `GOPROXY=off GOSUMDB=off GOCACHE=/private/tmp/ryft-m3-go-cache`. Lint also used `GOLANGCI_LINT_CACHE=/private/tmp/ryft-m3-lint-cache`.

| Command | Result |
| --- | --- |
| `cd backend && go test ./internal/model -run '^TestSchemaSnapshots$' -update` | Passed and regenerated the affected snapshots. |
| `cd backend && go test ./internal/scoring ./internal/periodization ./cmd/api ./internal/store -run 'Test(StrainTarget\|SleepRegularity\|SocialJetlag\|ParseNight)'` | Passed. This first focused run selected the scoring tests. |
| `cd backend && go vet ./... && go test ./...` | Vet passed. The test suite exited 1. Existing HTTP tests hit loopback bind failures, and service lifecycle tests timed out waiting for their listeners. |
| `cd backend && go vet ./... && GOFLAGS=-timeout=30s go test ./...` | Vet passed again. The bounded suite exited 1. Existing HTTP tests hit `bind: operation not permitted` and `internal/app` reached the timeout. Model, periodization, scoring, and store packages passed with the PostgreSQL cases skipped. |
| `cd backend && go test -count=1 -v ./cmd/api ./internal/model ./internal/periodization ./internal/scoring ./internal/store -run 'Test(Status\|TodayRecommendation\|StrainTarget\|SleepRegularity\|SocialJetlag\|ParseNightClock\|SensitivePolicyVersions\|SchemaSnapshots\|ContractTypes)'` | Passed all selected offline cases. Six PostgreSQL-backed M3 tests were skipped because `RYFT_TEST_POSTGRES_URL` was unset. |
| `make lint` | Passed after adding exported constant comments. The decision-reference check reported 17 warnings on existing decisions. |
| `make check-api-doc` | Passed. |
| `make pkgmap-check` | Initially found stale counts. `./scripts/pkgmap.sh` regenerated the map and the rerun passed. |
| `bash -n scripts/smoke.sh` | Passed. The live smoke requires a running stack and was not run. |
| `git diff --check` | Passed. |

Local PostgreSQL was unavailable. The throwaway attempt used `m3_pg=$(mktemp -d /private/tmp/ryft-m3-pg.XXXXXX)`
and `initdb -D "$m3_pg/data" -U postgres -A trust > "$m3_pg/init.log"`. PostgreSQL 14's bootstrap was denied
the `shmget` shared-memory call, so it never reached startup. The new migrations, transaction SQL, and endpoint
integration tests still need execution against PostgreSQL.
