# D468 step 3: the effect of applying Garmin sleep and HRV (scoring-scientist, 26 Dec)

Hypothesis: with `CONNECT_GARMIN_APPLY=on`, a Garmin direct night joins the night's source choice. It is never added
to a HealthKit night. It replaces the HealthKit night only when it has more minutes asleep, and it gives a night to
days that had none. Garmin's RMSSD is stored and moves nothing. Expected size: sleep and the outputs built on it
move by a few minutes or points. Recovery and readiness move by 1–2 points through sleep performance. HRV, resting
HR, breathing rate and strain do not move.

No constant moves and no model version is needed for this. The values below come from synthetic data only;
production data was not read.

## Who reads the rows

Scoring reads `sleep_segments` and `samples` through `SleepEndingBetween` and `SamplesBetween`
(`backend/internal/store/store.go:951-977`). Both select start, end, stage or value, and **source** only.
Neither reads `origin`, `vendor`, `record_state` or `record_id`. A direct row's source is `ryft-direct-garmin`
(`connect.SourceName`).

| Reader | Reads Garmin rows? | How |
|---|---|---|
| Sleep night (duration, stages, in bed, start/end) | yes | `loadNight` → `SplitDay` → `DedupSleepSources` (`scoring/sources.go:115`): one source per night window and one for the afternoon naps. |
| Sleep performance, quality, consistency, need, debt, nap credit | yes, through the night | `sleepNeed`; debt, consistency and need also come from the stored history of the following days. |
| Recovery | yes, through sleep performance and `HasNight` | A Garmin-only night now makes a recovery. HRV is SDNN only (below). |
| Readiness | yes, through recovery and sleep performance | |
| HRV `hrv_ms`, HRV baseline, `baseline_hrv_days`, calibrating | **no** | `n.hrv` reads `nightHRVType` = `hrv_sdnn` (`scoring/compute_steps.go:87-90`, used at `:105`). When the night's source has no SDNN (Garmin), `overnightMean` falls back to the source with the most readings (the watch). The only effect is that the averaging window follows the winning night's start and end (`overnightWindow`). That moved nothing here. |
| Breathing rate, SpO2, resting HR | no | Garmin's `daily` is still held. The window shift applies here too. |
| Strain, TRIMP, active time | no | These read heart rate, workouts and resting HR only. Sleep reaches only the details keys `heart_zone_minutes` and `hr_minutes_awake` (the awake split, `heartZoneMinutes`). |
| Coverage `sleep_origin`, `hrv_metric` | no | Not built: scoring writes `hrv_metric` NULL (the goldens show `null`). `n2r` (`store/n2r_calibration.go:28`) and `drivers` read it as `sdnn`. |
| Trends, insights, behavior, Today | indirectly | They read `daily_scores` only, so they follow the rows above after the rescore. |
| Hypnogram, `GET /v1/days/{day}` | yes, live | `cmd/api/days.go:365` → `SplitDay`. It shows the winning source's stages before any rescore. |
| N2R sleep latency | yes, any source | `n2rSleepLatency` takes the earliest `inbed` segment of **any** source within 2 h before `sleep_start`. A Garmin night without levels (A6 fallback: one `inbed` segment) can move it. |
| Recovery check-in "wearable night" | yes, any source | `wearableNightSQL` checks asleep stages of any source. It goes true once a Garmin-only night has a recovery. |

## The same night from two places

The night window runs from 20:00 the day before to 13:00. In that window `DedupSleepSources` keeps **one** source
whole and drops the others. The winner is the source with the most minutes asleep, then the most minutes in total,
then the source name that sorts first. **A night is never summed across sources.**
`TestGarminDirectNightIsOneSourceNeverSummed` pins this.

- **(a) Garmin direct only.** The day gains a night. That means a sleep score, need and debt from a measured night,
  a recovery (`HasNight`) and a readiness. `hrv_ms` stays null (no SDNN). `calibrating` is unchanged.
- **(b) Garmin direct and Garmin via Apple Health (same vendor).** These are two source names. The longer night wins.
  On a tie (an identical copy), the Apple Health name wins, because capitals sort before `r`. So nothing moves.
  If the Apple Health copy has no stages (asleep 0, in bed only), the direct night wins. **The rule "a direct night
  beats the same vendor's Apple Health night" (`docs/API.md`, Coverage → "One night, one record", and the
  2026-11-23 changelog: "with the platform PR `connect/scoring`") is not implemented.** Scoring reads no vendor or
  origin. That rule belongs to step 5 (one night per real night) and needs its own model version.
- **(c) Garmin direct and an Apple Watch night (other vendor).** The longer night wins, whole. HRV, breathing rate
  and SpO2 still come from the watch (the fallback above).

## Effect on a synthetic account

The setup is in `backend/internal/scoring/garmin_effect_test.go`, and `go test -v -run TestGarminEffect` prints the
tables. The account has 28 days in Europe/Berlin (November 2026). An Apple Watch night is missing on 4 days (the
watch charging). Garmin direct nights cover days 14–27, timed against the watch with bed ±12 min and wake ±9 min,
and Garmin records more awake minutes. Of the 14 Garmin nights, 2 are Garmin only (a), 4 are longer than the watch
night and win (c), and 8 lose (c, nothing changes that night). Every day is rescored against the days scored
before it, which is what the walk's 30-day cascade converges to.

| Output | Reads Garmin? | Days affected (of 28) | Mean dev | Max dev | Note |
|---|---|---|---|---|---|
| sleep_actual_min | yes | 6 | 8 min | 9 min | 4 replaced nights (c) + 2 new nights (a, no deviation, they appear) |
| deep / awake minutes | yes | 6 | 15 / 7 min | 15 / 7 min | The winning source's stages, whole |
| sleep_performance | yes | 10 | 1.8 pts | 3 pts | 2 appear; the rest through need and debt on later days |
| sleep_quality | yes | 11 | 1.4 pts | 2 pts | 2 appear |
| sleep_consistency | yes | 10 | 1.6 pts | 2 pts | The 7-night bedtime window carries each changed night for a week |
| sleep_need_min | yes | 10 | 8.2 min | 19 min | Through the debt term |
| sleep_debt_min | yes | 12 | 39.8 min | 110 min | Driven by (a): a missing night stops counting as debt. (c) alone: 13.5 / 18 min |
| recovery | yes | 5 | 1.0 pts | 1 pt | 2 appear (a); otherwise only through sleep performance |
| readiness | yes | 6 | 1.5 pts | 2 pts | 2 appear (a) |
| hrv_ms, HRV baseline | no | 0 | 0 | 0 | SDNN only |
| resp_rate, rhr | no | 0 | 0 | 0 | |
| strain | no | 0 | 0 | 0 | |
| calibrating | no | 0 | 0 | 0 | |
| + Garmin hrv_rmssd | no | 0 | 0 | 0 | Identical to the row-for-row variant without it |
| same vendor (b), identical copy | yes | 0 | 0 | 0 | The tie goes to the Apple Health copy |

Each case on its own:
- **(c) alone** (4 of 12 overlapping nights replaced): sleep 4 days at 8 / 9 min, performance 8 days at
  1.2 / 2 pts, consistency 10 days at 1.9 / 3, debt 12 days at 13.5 / 18 min, recovery 3 days at 1 / 1, readiness
  4 days at 1 / 1.
- **(a) alone** (2 new nights): 2 nights, recoveries and readinesses appear. Debt changes on 8 days (64 / 116 min)
  and need on 6 days (11.5 / 19 min).

How it scales: sleep performance is about asleep ÷ need, so 30 minutes more asleep against a 460-minute need adds
about 6 points of performance and about 1–2 points of recovery. Real Apple Watch and Garmin nights can differ by
more than in this synthetic account. The size of each change follows that difference, but the pattern does not
change: one source per night, and the longer night wins.

## RMSSD (verified in code)

`loadNight` reads the night's HRV from `nightHRVType` (`backend/internal/scoring/compute_steps.go:87-90`, used at
`:105`; before this PR it was the literal `model.SampleHRVSDNN` on that line). No reader in `internal/scoring`
reads `hrv_rmssd`. Garmin's rows (one sample over the night plus 5-minute points with start == end,
`connect/garmin/push.go:436,462`) are stored and move nothing: not recovery, `hrv_ms`, its baseline, readiness or
calibrating, and not on a Garmin-only night either. `TestGarminRMSSDDoesNotMoveRecoveryWhileSDNNPath` pins this.
Step 4 changes that test, the model version and `SCORING.md` together.

Note for step 4: `overnightMean` would count Garmin's night average as one reading next to about 100 five-minute
points. A source's reading count also decides the fallback, so Garmin would outrank the watch by count alone.

## `-effect`: what it counts, and what it misses (`store/garmin_replay.go:131`)

The days are right as the **days queued for rescoring**. They follow `insertDirect` exactly: a night's segment
end, a sample's start, and the next day for HRV (spill), in the account's current zone. They are not the days
whose numbers change:
1. **HRV records queue 2 days and change none** in step 3. A night starting at 23:00 on D−1 queues D−1 and D.
   `with a HealthKit HRV` therefore means nothing for the score now. The PR must not claim that HRV changes on
   these days.
2. **A queued night day changes only if Garmin wins** (case a, or c/b with more asleep minutes). `with a HealthKit
   night` is any non-direct segment of **any stage** (in bed, awake, a nap at 15:00) ending on the **calendar** day.
   It does not separate the same vendor (`vendor='garmin'`, case b) from another vendor (c), and it does not say
   who wins. Applied to the HRV row's D−1, it counts the night before.
3. **The cascade is missing.** A changed night rescores up to 30 days after it (`walk`). Debt, need and
   consistency moved on 10–12 days in the synthetic run for 6 changed nights.
4. **Earlier Garmin rows are missing.** Rows that `replaceOverlap` / `replaceRecord` would delete are not read. If
   `-effect` runs after the drain has applied the held rows, the replayed night may replace a stored Garmin
   record. A provisional record that would be `stale` against a stored final one is still counted. `Final` and
   `Provisional` count records, not nights.
5. **Screens are missing.** Rows the apply would drop (consent, link, permission, a blocked account, paused) are
   counted.

Needed changes (backend-engineer, store code, not done here):
- Label the count "days queued for rescoring", not "days that would change".
- Count sleep **nights** by scoring day: the day whose 20:00–13:00 window holds the end, as `wearableNightSQL`
  does in SQL. For each night, report: Garmin only; with a same-vendor Apple Health night (`origin='healthkit' AND
  vendor='garmin'`); with another vendor's night; and **would win** (Garmin asleep minutes (deep, core, rem,
  asleep) greater than the best non-direct source's, by source, in that window). Report the HRV nights as "stored,
  not scored before step 4".
- Add "replaces a stored Garmin record: n" (a direct garmin row overlapping the span, with the stale case apart).

## How the owner reads `./scripts/garmin_replay.sh -user <uuid> -effect` today

`rows: held H (sleep S, hrv V), failed-parse F; days queued for a rescore: D; of them with an Apple Health night: N;
with an Apple Health HRV: R; nights final a, provisional b[; not parsed u]` (labels as renamed by the lead; a
"would win" count follows below if the store change lands)

- `D` is the days queued for rescoring, not the days that change. In step 3 only the nights can change a number.
- Expect for the two failed rows (one sleep, one hrv): `D` = 2–3 (the night's day, and the HRV row's start day
  plus the day after).
- If `N` = 0 for the night's day, the night is new (case a). That day gains a sleep score, a recovery and a
  readiness, and the following week's debt, need and consistency shift (up to about 2 h of debt for that week, see
  (a) above).
- If `N` ≥ 1, the change happens only if Garmin's night is longer asleep than the Apple Health night. The output
  cannot show which one wins. Check the day after the replay: `sleep_actual_min` either stays (Apple Health won)
  or takes Garmin's minutes, never their sum. Expect a few minutes of sleep and 1–3 points of sleep performance,
  0–2 points of recovery and readiness, and nothing on HRV, resting HR or strain.
- Ignore `R` for now: RMSSD does not reach any score until step 4.
- If `not parsed u` > 0, those rows change nothing.
