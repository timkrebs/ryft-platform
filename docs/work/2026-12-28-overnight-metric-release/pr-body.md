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

Main 6b47f4f4 (with #500's Garmin inventory) is merged in as well (no rebase). One conflict: the
`docs/ARCHITECTURE.md` package map, regenerated. #500's inventory read one HRV type (SDNN, `InventoryHRVType`); it now
follows 2026.12.5's pick:
- `scoring.InventoryHRV` takes the method the night's own readings decide. `scoring.HRVReading` is extracted from
  `chooseHRV` and shared, so Garmin's 5-minute points are no reading in both. `chooseHRV` behaves as before.
- A night that reads both methods gets the new reason `method_undecided`: `chooseHRV` then decides by the 30 scored
  days before, which the inventory (as `ryft_ingest`) does not read. The stored-score table shows the pick.
- `TestInventoryHRVIsChooseHRVs` pins this against `chooseHRV` under five histories (none, RMSSD more, SDNN more,
  tie, unlabelled). The cases are Garmin-only (RMSSD), SDNN-only, points only, another vendor's RMSSD, and mixed
  nights; for the mixed night it asserts that `chooseHRV` really picks each method under some history. The
  engine-bounds test now checks both HRV reads. The store and garmin-replay Postgres tests expect the new reasons.

The after-check (owner's reviews, 2026-12-31): the pilot runs #524's bounded check. The every-account check
(`scripts/model_2026_12_5_check/check.sh <EXECUTION>`) judges each account by the run's own decision, read from the
job's log lines. A rescored account has its logged first day to first day + 454. Skipped, failed and `unclear` are
counted apart, and the consent now is a separate column. Its tests:
- `TestModelCheckIsTheRunsDecisionOnPostgres`: an account reached after midnight, a zone changed after the run, a
  consent withdrawn after it, a skip with a later grant, unclear accounts, an unfinished run and no run reference.
- `TestModelCheckFilesReadOnly`: read only, the reference on stdin only, and `rescore.go` still logs what `run.jq`
  reads.

The decision is durable only in Cloud Logging (14 days). A run ledger (migration 0136) is proposed to the owner in
D479, not built. D428 runs only through the launcher.

Everything #511 brought (D475, migration 0132) is unchanged. Nothing from #498 is carried over.

## Release note for the owner

Three separate decisions, in this order. Each is the owner's alone; approving one does not approve the next (D479).
None of them is approved yet. No old freeze exception carries over.

1. **The freeze.** From the D428 check until the check after the recompute (below), merge nothing else that touches
   `backend/internal/scoring`, `backend/internal/store`, `backend/internal/connect` or `deploy/run`, and leave
   `CONNECT_GARMIN_*` alone. This keeps the recompute on one image, and leaves the after-check nothing else to explain.
2. **The model change (the merge and the deploy).** The owner's D428 check runs on this PR's final head, then the
   merge. `deploy.yml` deploys it (below). From the deploy on, new days are scored by 2026.12.5. Apple Watch-only accounts
   do not move (`TestOvernightMetricEffect`). Accounts with direct Garmin HRV gain `hrv_ms`, and their Recovery and
   Readiness move (effect table below). Older days keep their 2026.12.4 numbers until decision 3 runs.
3. **The recompute.** A one-off job rescores the last 455 days of every account with current consent (OPERATIONS.md
   → Rescoring → Every account on GCP; the commands are below).
   - **When:** only after `deploy.yml` finished green and the scoring revision of this merge serves all traffic. Run
     before that, it would rescore with 2026.12.4. The freeze holds until the after-check below is done.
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
- [ ] confirm #500 is merged, this PR has merged main after it (6b47f4f4 or later), the inventory follows 2026.12.5's pick, and CI is green on the final head
  run: gh pr view 500 --json state,mergedAt; gh pr checks 497
```
The D428 check, after the boxes are ticked, runs one way only: the launcher in docs/OPERATIONS.md → GCP → Deploy,
roll back, rotate → **Before a merge** (the `premerge-launcher` block, as on main `6b47f4f4`). Run it from the
`plattform` checkout with `pr='497'` and `sha=` set to this PR's final head. It reads the checker from `origin/main`
and runs nothing from this branch. It needs the owner's gcloud login: it mints the smoke account's ID token, calls
`GET /v1/me` and describes secret versions (read only). Its derived checks for this PR: no secret pin, secret
container or migration is added. It adds one decision number, D479; no other open PR or main holds it. No exception
from #498 or an earlier head carries over.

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
gcloud run jobs executions list --job=rescore --region=$R --project=$P    # note the execution's name for the check
gcloud run jobs delete rescore --region=$R --project=$P --quiet
```
The last log line, `rescore done`, should show `failed` 0 and `model_version` 2026.12.5.

## After the deploy and the recompute (owner-run, read only)
OPERATIONS.md → Rescoring → Checking 2026.12.5 after the deploy and the recompute. Each run, and any later re-check,
needs its own approval.
1. **Pilot, local wake days 2026-12-24 to 2026-12-30: #524's bounded check.** Run it from a checkout of #524's
   reviewed head `5643a8b92da1aa39c98a965b2ebcbfd9fa167626` (scripts as at `15018a90`, the run of 2026-12-31; or main
   after #524 merges), from the repository root:
   `scripts/garmin_inventory_check/check.sh`. The account ID goes in on a hidden prompt, never as an argument. It
   reads those seven days and their night windows only; #500's `-inventory` reads the whole history and is not used.
   - Storage (`ryft_ingest`) and the stored score (`ryft_api`: `score_row`, `model`, `hrv_ms` yes/no,
     `hrv_metric_db`, `recovery` yes/no) are separate tables.
   - A valid Garmin summary inside the night window with no competing method (`summary_in_win_n` ≥ 1, `win_sdnn_n` 0):
     expect `model 2026.12.5`, `hrv_ms yes`, `hrv_metric_db rmssd`.
   - No measurement in the window: HRV stays empty (`hrv_ms no`), and the day is listed separately.
   - Both methods in the window: the 30 calendar days before decide (`rmssd` on a tie). The pilot check is not
     widened for that.
   - The API's `coverage.hrv_metric` `rmssd` is a separate proof (the device check below), listed apart from the
     database rows.
2. **Every account, by the run's own decisions:** run `scripts/model_2026_12_5_check/check.sh <EXECUTION>` from the
   repository root, within 14 days of the execution. It needs gcloud (Logs Viewer, Secret Manager read), psql and jq,
   and prints counts only.
   - The account mapping goes from the job's log lines to psql on stdin, as `ryft_api` in a READ ONLY transaction.
   - `run rescored`: `window` (logged first day to + 454) should be all `2026.12.5`. `before_window` keeps its model,
     and `after_window` holds days the deployed service scored since.
   - `skipped`, `failed` and `unclear` are counted apart, and `consent_now` is separate.
   - An unclear account or an edge day never triggers a rerun by itself.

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
- `make lint`: passed (`0 issues.`, `pkgmap: the package map is current`, decision_refs warnings only,
  `docs_fragments: 435 decisions (400 in DECISIONS.md, 35 files), 91 status fragments, ok`).
- `go vet ./...`: clean.
- `go test ./...`: 63 packages ok, none failed. The PostgreSQL tests skip locally and run in CI.
- `make cloudrun-check`: passed.
- `make smoke`: not run locally, because the compose lock (`mkdir /tmp/ryft-compose.lock`) was refused in this
  session. CI's `smoke` job is the proof.
- Web: this merge changes nothing in `web/`. On the earlier head: `make web-test` 861 passed, 6 failed in
  `tests/app-icon.test.ts` (local app checkout not at `web/.app-ref`), `make web-e2e` Playwright 630 passed.

Review classes, from docs/work/ci-quality/review-classes.md:

| class | status | why |
|---|---|---|
| 1 consent | tested | No change to gates; the recompute runs under the existing consent gate. The check keeps the run's skip apart from the consent now: a withdrawal after the run and a grant after a skip (`TestModelCheckIsTheRunsDecisionOnPostgres`). |
| 2 stale state | tested | Late delivery and correction (`TestNightMetricLateDeliveryAndMissingNight`, `TestOvernightMetricDeliveryAndCorrection`). |
| 3 account switch | not applicable | Server-side scoring, per user. |
| 4 once only | not applicable | No paid or notifying call. The recompute is idempotent. |
| 5 offline queue | not applicable | No change to it. |
| 6 failure paths | tested | Missing night; points without their summary; the inventory's points-only and mixed nights. |
| 7 flags and rollout | tested | Rollback proof #499. No new flag. |
| 8 secrets and logs | tested | No new logs. The inventory prints a closed reason more, never a value (garmin-replay's private-output check). The every-account check prints counts only, no account or value (`TestModelCheckIsTheRunsDecisionOnPostgres`, `TestModelCheckFilesReadOnly`); the account mapping reaches psql on stdin only. |
| 9 numbers | tested | Model 2026.12.5 and D479 from the brief. No migration. |
| 10 copy | tested | EN/DE changelog and the science page name the same model and date. The insight copy is unchanged and fires only within one method. |
