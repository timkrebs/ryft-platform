## What and why

Garmin HRV deliveries show as processed under "Devices & Sync", but "Health" shows no value for the day or the
seven-day view. The cause is on main: `connect/garmin/push.go` stores the night as RMSSD, while model 2026.12.4
(`scoring/compute_steps.go`) reads only SDNN for the night. A Garmin-only night therefore never gets `hrv_ms`.

This PR is D257 and D468 step 4, released as scoring model **2026.12.5** (number from the head architect, release
date 2026-12-30, D479). Each night's HRV comes from one method. SDNN and RMSSD each have their own log-HRV baseline,
calibration and trend. When a night has both, the method used on more scored days of the 30 calendar days before it
wins; RMSSD wins a tie. A direct Garmin night counts its summary once, and its 5-minute points never add a reading.
An optional `coverage.hrv_metric` reports the method. "Best HRV in 30 days" and a behavior's HRV effect compare one
method only. D468 steps 5 and 6 are out of scope.

Main 2cdc0265 is merged in (no rebase). Two conflicts were resolved:
- `docs/API.md` changelog: both rows kept, newest first.
- `docs/ARCHITECTURE.md` package map: main's rows kept (with `cmd/garmin-backfill`), then regenerated.

Everything #511 brought (D475, migration 0132) is unchanged. Nothing from #498 is carried over.

## Release note for the owner

Three separate decisions, in this order. Each is the owner's alone; approving one does not approve the next (D479).

1. **The freeze.** From the D428 check until the check after the recompute (below), merge nothing else that touches
   `backend/internal/scoring`, `backend/internal/store`, `backend/internal/connect` or `deploy/run`, and leave
   `CONNECT_GARMIN_*` alone. This keeps the recompute on one image, and leaves the after-check nothing else to explain.
2. **The model change (the merge).** From the deploy on, new days are scored by 2026.12.5. Apple Watch-only accounts
   do not move (`TestOvernightMetricEffect`). Accounts with direct Garmin HRV gain `hrv_ms`, and their Recovery and
   Readiness move (effect table below). Older days keep their 2026.12.4 numbers until decision 3 runs.
3. **The recompute.** A one-off job rescores the last 455 days of every account with current consent (OPERATIONS.md
   → Rescoring → Every account on GCP; the commands are below).
   - **Time:** an estimate, since no earlier run recorded its duration. Each account is a 31-date sleep-base pass
     plus 455 days in two chunks, roughly 10–30 s an account, so about 5–15 minutes for the beta. Count first, read
     only: `SELECT count(*) FROM public.users;`. The job's hard limit is `--task-timeout=3600s`.
   - **Cost:** 1 vCPU and 512 MiB for at most an hour, a few US cents of Cloud Run job time (likely within the free
     tier), plus ordinary write load on Supabase: one upsert per account-day, as a sync writes.
   - **How to stop it:** `gcloud run jobs executions list --job=rescore --region=$R --project=$P`, then
     `gcloud run jobs executions cancel <EXECUTION> --region=$R --project=$P`. Stopping halfway is safe. A day the
     job has not reached keeps 2026.12.4 and says so in `model_version`. Rerunning the same command finishes it,
     because the rescore is idempotent. Then delete the job.

**Rollback to 2026.12.4** (runbook: OPERATIONS.md → Rescoring → Rolling 2026.12.5 back to 2026.12.4):
1. Revert this PR and let `deploy.yml` roll the services.
2. Wait until the 2026.12.5 revisions of scoring and api have no traffic left
   (`gcloud run services describe scoring --region=$R --project=$P --format='value(status.traffic)'`, the same for `api`).
3. In the Supabase SQL editor of production, as postgres:
   `UPDATE public.daily_scores SET hrv_metric = NULL WHERE hrv_metric = 'rmssd';`
4. Run the 455-day recompute again (same commands).

What happens to the recomputed rows: after steps 3 and 4, every `daily_scores` row equals a 2026.12.4 run from
scratch (proved on main by throwaway PR #499), and Garmin-only nights lose `hrv_ms` again, as they are today.
Without step 3, a 2026.12.4 recompute would keep an `rmssd` label on an SDNN value, and drivers and N2R would read
it as RMSSD. N2R's stored baselines are not rebuilt; the ones written under 2026.12.5 keep their RMSSD nights until
N2R next writes them. If the recompute never ran, the rollback still needs steps 1–4 for the days scored since the deploy.

## Steps before the merge
```premerge
- [ ] confirm Decision 1, the freeze: no other merge touching backend/internal/scoring, store, connect or deploy/run, and no CONNECT_GARMIN_* change, until the check after the recompute
  run: The owner ticks this box.
- [ ] confirm Decision 2, the model change to 2026.12.5 is approved
  run: The owner ticks this box.
- [ ] confirm Decision 3, the 455-day recompute for every account with current consent is approved (or the owner has decided to run it later)
  run: The owner ticks this box.
- [ ] confirm If #500 merged after this head, this PR has merged main again, InventoryHRVType is adapted, and CI is green on the new head
  run: gh pr view 500 --json state,mergedAt; gh pr checks 497
```
The D428 check, from the main checkout on an up-to-date main, after the boxes are ticked:
`git fetch origin main && scripts/premerge-check.sh 497 <head sha>`. It needs the owner's gcloud login: it mints the
smoke account's ID token, calls `GET /v1/me` and describes secret versions (read only). Its derived checks for this
PR: no secret pin, secret container or migration is added. It adds one decision number, D479; no other open PR or
main holds it.

## What the merge does (deploy.yml)
The migrate job runs with no new migration, so it changes nothing. Then api, ingest, scoring and notify roll to the
new image. The site job deploys ryftlab.de: the science page describes model 2026.12.5 (checked 30 December 2026)
and runs its live check. Days scored from then on use 2026.12.5.

## Recompute (decision 3; not run)
From the repository root on an up-to-date main, after the deploy:
```bash
P=ryftlab-prod R=europe-west1
IMG=$(gcloud run services describe scoring --region=$R --project=$P --format='value(spec.template.spec.containers[0].image)')
DBURL=$(gcloud run services describe scoring --region=$R --project=$P --format=json | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="DATABASE_URL") | .value')
POLICY=$(gcloud run services describe scoring --region=$R --project=$P --format=json | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="PRIVACY_POLICY_VERSION") | .value')
PWV=$(sed -n 's/.*name: db-password-scoring, key: "\([0-9]*\)".*/\1/p' deploy/run/scoring.yaml)
gcloud run jobs create rescore --region=$R --project=$P --image="$IMG" --service-account=ryft-scoring@ryftlab-prod.iam.gserviceaccount.com --set-env-vars="^|^DATABASE_URL=$DBURL|PRIVACY_POLICY_VERSION=$POLICY|LOG_LEVEL=info" --set-secrets="PGPASSWORD=db-password-scoring:$PWV" --args=rescore,-days,455 --max-retries=0 --task-timeout=3600s --cpu=1 --memory=512Mi
gcloud run jobs execute rescore --region=$R --project=$P --wait
gcloud run jobs delete rescore --region=$R --project=$P --quiet
```
The last log line, `rescore done`, should show `failed` 0 and `model_version` 2026.12.5.

## After the deploy and the recompute (owner-run, read only)
OPERATIONS.md → Rescoring → Checking 2026.12.5 after the deploy and the recompute:
1. **Pilot, per wake day 24–30 Dec.** Run #500's inventory with the stored-score table. Check three cases:
   - A Garmin-only night with a valid summary gives `hrv_ms yes` and `coverage rmssd` on `model 2026.12.5`.
   - A night with two sources takes the method the account's nights used more often in the 30 days before
     (`rmssd` on a tie), never a mix.
   - Missing nights are listed separately, each with its reason.
2. **Every account.** One aggregate query: counts by model version, label and `hrv_ms` present.

Never trigger a new Garmin delivery just because the screen is empty.

**Device check (TestFlight, the owner's phone).** Open "Health → HRV" and "Today → Recovery" for the same day: both
show the same value and the same method. The weekly comparison stays within one method.

## Golden diff
Only `model_version` changes, 2026.12.4 → 2026.12.5, on every row of the six users, plus the manifest. Counted on
this head: 0 changed golden lines other than `model_version`. The golden users carry no RMSSD, and `hrv_metric`
stays null, the legacy representation for SDNN. CI's `TestGoldenScores` recomputes the users and diffs them.

## Effect, 2026.12.4 → 2026.12.5 (synthetic, `go test -v -run TestOvernightMetricEffect ./internal/scoring`)
28 days per account, full rescore. Sleep, strain, RHR and breathing do not move in any account (the test pins this).
| account | output | affected days | value appeared / gone | mean dev | max dev |
|---|---|---|---|---|---|
| Apple Watch only | every output | 0 | 0 / 0 | 0 | 0 |
| Watch + Garmin nights and HRV from day 14 (#488) | recovery | 2 | 0 / 0 | 10.5 pts | 19.0 pts |
| | readiness | 2 | 0 / 0 | 6.5 pts | 12.0 pts |
| | hrv_ms | 2 | 2 / 0 | 0.0 ms | 0.0 ms |
| | hrv_baseline_ms | 2 | 0 / 1 | 6.0 ms | 6.0 ms |
| | calibrating | 2 | 0 / 0 | | |
| | hrv trend (30 d) points | 0 | 0 / 0 | 0.0 ms | 0.0 ms |
| Garmin direct only | recovery | 28 | 0 / 0 | 21.0 pts | 46.0 pts |
| | readiness | 28 | 0 / 0 | 12.5 pts | 28.0 pts |
| | hrv_ms | 28 | 28 / 0 | 0.0 ms | 0.0 ms |
| | hrv_baseline_ms | 27 | 27 / 0 | 0.0 ms | 0.0 ms |
| | hrv trend (30 d) points | 28 | 28 / 0 | 0.0 ms | 0.0 ms |
| Watch until day 13, then Garmin only (switch) | recovery | 14 | 0 / 0 | 20.9 pts | 46.0 pts |
| | readiness | 14 | 0 / 0 | 12.7 pts | 28.0 pts |
| | hrv_ms | 14 | 14 / 0 | 0.0 ms | 0.0 ms |
| | hrv_baseline_ms | 14 | 0 / 1 | 8.8 ms | 10.2 ms |
| | calibrating | 7 | 0 / 0 | | |
| | hrv trend (30 d) points | 26 | 14 / 12 | 0.0 ms | 0.0 ms |

## Compatibility of `{"coverage":{"hrv_metric":"rmssd"}}`
`APP_MIN_BUILD_HARD` is empty, so every distributed build is supported. Two kinds of app build are out there:
- **Builds before app 90cabd83 (2026-12-14)** have no `coverage` key. Codable ignores the unknown key, so they decode the day. They show RMSSD as plain "HRV … ms".
- **Builds from 90cabd83 on** decode `coverage` with `try? decodeIfPresent`, and `ScoreCoverage` has one optional `hrvMetric`. An unknown or missing value becomes nil, never an error.

The app side is proven with test data (app 1168ee85, 55 tests). The real account is the device check above.

## Checks (on this head)
- `make lint`: passed (decision_refs warnings only; `docs_fragments: … ok`).
- `go vet ./...`: clean.
- `go test ./...`: 63 packages ok, none failed. The PostgreSQL tests skip locally and run in CI.
- `make cloudrun-check`: passed.
- `make smoke`: not run locally, because the compose lock (`mkdir /tmp/ryft-compose.lock`) was refused in this
  session. CI's `smoke` job is the proof.
- `make web-build`, then `make web-test`: 861 passed, 18 skipped. 6 failed, all in `tests/app-icon.test.ts`, which
  compares against a local app checkout that is not at `web/.app-ref` (moved by #518). This PR changes no icon, and
  CI checks the app out at the pin.
- `make web-e2e`: Playwright 630 passed, links 115 ok, science docs 32 passed. Lighthouse could not start locally
  (no Chrome); it runs in CI.

Review classes, from docs/work/ci-quality/review-classes.md:

| class | status | why |
|---|---|---|
| 1 consent | not applicable | No change to gates. The recompute runs under the existing consent gate. |
| 2 stale state | tested | Late delivery and correction (`TestNightMetricLateDeliveryAndMissingNight`, `TestOvernightMetricDeliveryAndCorrection`). |
| 3 account switch | not applicable | Server-side scoring, per user. |
| 4 once only | not applicable | No paid or notifying call. The recompute is idempotent. |
| 5 offline queue | not applicable | No change to it. |
| 6 failure paths | tested | Missing night; points without their summary. |
| 7 flags and rollout | tested | Rollback proof #499. No new flag. |
| 8 secrets and logs | not applicable | No new logs. The after-check prints counts only. |
| 9 numbers | tested | Model 2026.12.5 and D479 from the brief. No migration. |
| 10 copy | tested | EN/DE changelog and the science page name the same model and date. The insight copy is unchanged and fires only within one method. |
