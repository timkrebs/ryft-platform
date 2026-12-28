## What and why

D257 and D468 step 4, released as scoring model **2026.12.5** (the head architect assigned the number). The night's
HRV comes from one method. SDNN and RMSSD each have their own log-HRV baseline, calibration and trend. When a night
has both, the method scored on more of the 30 calendar days before it wins. RMSSD wins a tie. A direct Garmin night
counts its summary once, and its 5-minute points never add a reading. An optional `coverage.hrv_metric` projection
reports the method. The best-HRV insight and a behavior's HRV effect now compare one method only. D468 steps 5 and 6
are out of scope. Main (96dd43b3, #498) is merged in, with no conflict: the breathing and oxygen points are other
sample types, and HRV records keep their own 600-row limit.

## Steps before the merge
```premerge
- [ ] confirm changelog.json 2026.12.5 date is the merge day (2026-12-28 now; if the merge is later, change it in a commit and wait for green)
  run: Edit backend/internal/scoring/changelog.json "date" for 2026.12.5 to the merge day.
- [ ] confirm The TestFlight build on the owner's phone shows Today and the HRV trend for a day scored by 2026.12.5
  run: After the merge and deploy, with Garmin connected: open Today and Health > HRV for a night with Garmin HRV; the screens load, no "couldn't load" state, HRV shows a number.
```

## What the merge does (deploy.yml)
The migrate job runs with no new migration, so it changes nothing. Then api, ingest, scoring and notify roll to the
new image. The site job finds `web/` unchanged and deploys nothing. Days scored from then on use 2026.12.5. Older
days keep their 2026.12.4 numbers until the rescore runs.

## Rescore (needs its own approval from the owner; not run)
This is the one-off 455-day rescore for **every account**, from OPERATIONS.md → Rescoring → Every account on GCP. Run
it from the repository root on an up-to-date main, after the deploy:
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
The last log line `rescore done` should show `failed` 0 and `model_version` 2026.12.5. Only accounts with direct
Garmin HRV can move. Every other account rescores to the same numbers.

## Rollback to 2026.12.4
1. Revert this PR and let `deploy.yml` roll the services.
2. Wait until the 2026.12.5 revisions have no traffic left.
3. In the Supabase SQL editor of production, as postgres, run `UPDATE public.daily_scores SET hrv_metric = NULL WHERE hrv_metric = 'rmssd';`
4. Run the 455-day rescore above.

Why the clear in step 3: the 2026.12.4 upsert does not write `hrv_metric`. Without the clear, a 2026.12.4 rescore
leaves an `rmssd` label on an SDNN value, and drivers and N2R then read that value as RMSSD. Throwaway PR #499 tests
this on main's 2026.12.4 code against rows written as 2026.12.5 writes them:
- Reads come back as stored.
- Without a rescore, the baseline mixes both methods.
- Without the clear, the label goes stale.
- After the clear and the rescore, every row equals a 2026.12.4 run from scratch.

N2R's stored baselines are not rebuilt by the rescore (OPERATIONS.md).

## Golden diff
Only `model_version` changes, 2026.12.4 → 2026.12.5, on 267 rows across the six users, plus the manifest.
The golden users carry no RMSSD, and `hrv_metric` stays null, which is the legacy representation for SDNN.
CI's `test` job passed `TestGoldenScores` on 80b5a200 at 2026.12.4, so this code moves none of their numbers.
`make golden-update` could not run here (no isolated Postgres), so the files were stamped by hand. CI's
`TestGoldenScores` recomputes the users and diffs them against these files.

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
- **Builds from 90cabd83 to 2edba1d4** decode `coverage` with `try? decodeIfPresent`, and `ScoreCoverage` has one optional `hrvMetric`. The partial object decodes, and an unknown or missing value becomes nil, never an error.

Six Swift cases passed on 2edba1d4. Confirming the real TestFlight build is the owner's step above.

## Checks (on the final head)
- `make lint`
- `go vet ./...`
- `go test ./...` (the PostgreSQL tests run in CI)
- `make cloudrun-check`
- `make smoke` in CI. It could not run locally because another session's compose stack holds the ports.

Review classes, from docs/work/ci-quality/review-classes.md:

| class | status | why |
|---|---|---|
| 1 consent | not applicable | No change to gates. |
| 2 stale state | tested | Late delivery and correction (`TestNightMetricLateDeliveryAndMissingNight`, `TestOvernightMetricDeliveryAndCorrection`). |
| 3 account switch | not applicable | Server-side scoring, per user. |
| 4 once only | not applicable | No paid or notifying call. |
| 5 offline queue | not applicable | No change to it. |
| 6 failure paths | tested | Missing night; points without their summary. |
| 7 flags and rollout | tested | Rollback proof #499. No new flag. |
| 8 secrets and logs | not applicable | No new logs. |
| 9 numbers | tested | Model version 2026.12.5 from the brief. No migration or decision number added. |
| 10 copy | tested | EN/DE changelog. The insight copy is unchanged and fires only within one method. |
