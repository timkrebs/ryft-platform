# RYFT — scoring inputs

How scoring treats the raw HealthKit data before any formula runs, how logged
strength sessions become load (**Strength**, below), what an imported training history
changes (**Imported history**, below), how a night becomes need,
quality, consistency and naps (**Sleep**, below), and why a day is calibrating
(**Calibrating and its reason**, below). The other formulas
(recovery, readiness, strain, sleep need) are described in
[`ARCHITECTURE.md`](ARCHITECTURE.md#scoring-internalscoringalgorithmsgo-unit-tested); the
code is in `internal/scoring`.

## Several sources, one reading

The app uploads every source HealthKit has for a sample type: an iPhone and an Apple
Watch both count steps, and a Garmin or a ring can write heart rate and sleep next to
the watch. HealthKit only promises that one source's own samples do not overlap. So
scoring never sums or mixes sources that overlap; it picks one.

| Data | Unit of decision | Winner | Code |
| --- | --- | --- | --- |
| `heart_rate`, `steps`, `active_energy`, `basal_energy` | each sample type, each clock hour | the source with the most samples in that hour; tie: the name that sorts first | `DedupSources` |
| sleep segments | one night (the night window of a day) | the source with the most asleep minutes (deep + core + REM + asleep), then the most minutes overall, then the name. A source with time in bed and no asleep minutes ranks by the union of its in-bed intervals | `DedupSleepSources` |
| `hrv_sdnn`, `respiratory_rate`, `spo2` | each signal, in the overnight window | the sleep source when it has usable samples of that signal; otherwise the most usable samples, ties to the name that sorts first. A reading ≤ 0 is unusable: it neither ranks a source nor enters the mean, and a night with none usable has no value | `overnightMean` (D342) |
| workouts, **same source** | D146 finds candidate components by same source and activity, starts and ends within 120 s, overlap ≥ 50 % of the shorter. D427 requires every pair to match within 1 s at each end and 1 m distance, or both distances absent. | the copy uploaded last (`created_at`), tie by higher `id`. Ingest deletes confirmed older copies and keeps ambiguous components intact. | `workoutdup.PlanFolds` |
| workouts, **different sources** | recordings of one activity: different `source`, same `activity` (or either is `other`), overlap ≥ 80 % of the shorter one | a specific activity before `other`, then ≥ 2 heart-rate samples **from its own source** inside its window, then the longer one, then the lower `id`; scoring **hides** the others (`duplicate_of`) | `workoutdup.CrossSourceDuplicates` |

Why hours and not days: the watch charges for an hour, and the phone's samples are all
there is for that hour. A per-day rule would throw them away. Within an hour where both
recorded, the denser source is the one that was worn. For sleep, a phone that only logs
time in bed always loses to a tracker that measured sleep.

Where it applies:

- **Day strain** uses the de-duplicated heart rate of the local day.
- **Workout load and the workout curve** (`GET /v1/workouts/{id}`) load the whole hours
  around the workout (`SampleWindow`), de-duplicate them, then cut them to the workout
  window (`WorkoutSamples`). So a workout always uses the same source per hour as the
  day it belongs to, and its load matches its curve.
- **Sleep totals, stages and the hypnogram** use the night's winning source.
- **Steps and active energy** are summed per local day after de-duplication (below).

### Workouts: one activity, one workout

Two ways one activity reaches the server twice, two rules (D146, D147; the user's decisions U3 and U3b), model
**2026.10.3**. Both are pure
functions in `internal/scoring/workoutdup`, a package of its own so that ingest and the store can use them
without importing the scoring engine (which imports the store).

**Same source (fold, D146 and D427).** A source can rewrite a recording in Apple Health under a new
HealthKit id. D146 finds candidate components using the same source and activity, starts and ends within
120 seconds, and at least 50% overlap of the shorter workout. D427 permits a deletion only if every pair
matches the rewrite fingerprint. Starts and ends can differ by at most one second and distances by at
most one metre. Two missing distances match. A single missing distance or any pair outside the tolerances
leaves the entire component intact. `ryft-session` workouts are excluded.

The newest upload stays by `created_at`, with ties going to the higher id. Sync and the one-off correction
apply the same rule under the account lock. Sync remembers folded ids and explicit HealthKit deletions
(D425), so stale uploads do not add workouts or scoring days. A rescore follows the fold records when
moving a Train session's rating to its selected workout. The fold can correct inflated workout counts,
distance and training load's average-HR fallback (D321). The scoring model version is unchanged.

**Different sources (hide, D147).** A watch and a second tracker (Apple Watch and Garmin, a watch and a phone
app) that both recorded one run are one workout. Nothing is deleted; scoring sets `workouts.duplicate_of` to the
primary on every recording but the primary.
- *Match:* different `source`, the same `activity` or either one `other` (a source that does not know the
  sport), and an overlap of at least **80 % of the shorter one's duration** (integer arithmetic, so 80 % exactly
  matches and 79.97 % does not). Two watches started a minute apart on a 45-min run overlap by > 95 %; a walk that
  only touches the end of a run does not reach 80 %. `ryft-session` workouts and workouts without a positive
  duration never match (API.md: a `ryft-session` workout is never hidden).
- *Primary:* rank by (1) a **specific activity before `other`** (U3b): it says what was done, and a strength
  session can only attach to a strength workout, so a Watch "strength" hour and a tracker's "other" of the same hour
  keep the strength one even when the "other" is longer and has heart rate; `other` still matches anything, but it is
  only ever hidden behind a specific activity, never hides one, and two `other`s rank by the rest; (2) at least
  **2** heart-rate samples **from the recording's own `source`** inside its window [start, end], counted on the
  raw samples (`OwnSourceHR`; after `DedupSources` both would share one window and the rule would decide
  nothing); one sample is a spot reading, two make a curve, and `Strain` needs two points too; (3) the longer one;
  (4) the lower `id`. The best-ranked undecided recording becomes a primary and
  every undecided recording that matches **it directly** points at it; repeat. So every duplicate points at a
  primary (no chains), and a recording is hidden only behind one it overlaps itself: if the Watch split a run in
  two halves and Garmin kept one long recording, Garmin with heart rate hides both halves; Garmin without heart
  rate is hidden behind the first half and the second half stays.
- *When:* `computeDay`, before the strength sessions are attached. It reads every workout that overlaps the day
  ±12 h (hidden ones too, so both days of a 23:58/00:01 pair decide alike). The store reads by start, so the read
  starts 36 h earlier and keeps what ends inside the window: a recording up to 48 h long that began before it (a
  24-h race) is part of the decision; a longer one stays shown. Heart rate comes in **one** query over the
  recordings that have a match and is counted per recording in memory. Above **200** workouts near one day (a
  broken source or a bulk import; a real day has a handful, and the pairing is quadratic) the decision is skipped:
  the day's `duplicate_of` is cleared, everything is shown as before the rule, and only the count is logged.
  Otherwise it writes `duplicate_of` for **the day's own workouts only**, clearing it on
  every other workout of the day (`store.SetWorkoutDuplicates`). So each row has one writer, and late heart rate
  or a deletion heals on the next pass of the day. A deleted primary shows its duplicate at once (readers treat a
  `duplicate_of` without its row as visible).
- *What it changes:* the visible list (`GET /v1/days/{day}`, `GET /v1/workouts`, with `also_recorded_by`),
  `details.workouts` (the day's visible workouts), and which workout a strength session attaches to: the
  candidates are the visible workouts (`store.VisibleWorkoutsBetween`), so the load never lands on a hidden copy.
  **Unchanged:** the day's strain, TRIMP, heart-rate minutes and zones (the de-duplicated heart rate of the day,
  whatever rows exist), and every workout's own load: each row, hidden or not, keeps its strain from its time
  window (the same de-duplicated heart rate), and `GET /v1/workouts/{id}` still answers for a hidden one.
- *Tests:* `TestCrossSourceMatchBoundary` (80 vs 79 %, 80 % of the shorter but not of the longer, the wildcard,
  same source, `ryft-session`, zero length), `TestCrossSourceDuplicates` (Watch with HR vs Garmin without, both
  with HR, equal length, 1 vs 2 samples, three sources, the split run both ways; every case also reversed),
  `TestCrossSourceDuplicatesHealsOnRescore`, `TestOwnSourceHR`; through the engine (Postgres)
  `TestEngineHidesCrossSourceDuplicates` (day and workout strain unchanged, late Garmin HR flips the primary, a
  deleted primary), `TestEngineAttachesSessionsToTheVisibleWorkout`, `TestEngineKeepsTheSpecificActivityOverOther`
  (Watch "strength" + Garmin "other", longer and with heart rate: the strength workout stays visible and keeps
  the session), `TestEngineSeesALongWorkoutStartedEarlier` (a 30-h hike that began the day before hides a
  phone app's hour) and `TestEngineSkipsTheDecisionAboveTheCap`. The U3b cases are in `TestCrossSourceDuplicates`
  too (specific before `other` with and without heart rate, two `other`s, an `other` between a run and a ride).

**Stored numbers either rule can move** (model **2026.10.3**; `affects` is empty because no trend metric moves;
see Model version):
- `daily_scores.details.workouts`: copies no longer count (fold) and hidden duplicates no longer count (hide).
- Strength attachment: `workouts.session_id`, `workouts.muscular_load` and that workout's `strain` (which
  includes the muscular load) move to the kept copy or to the visible primary; `sessions.workout_id` follows; a
  `ryft-session` workout is created or removed as the match changes. The **day's** strain does not move (the
  muscular load joins the day once, whichever workout carries it).
- `workouts.duplicate_of` (new, cross-source only); folded rows are gone with their own strain, TRIMP and zones.
- Outside the stored scores: the max-HR-observed card reads the peak over every workout window, hidden ones
  included, so only a fold can move it, by the samples in at most 120 s at a copy's edges.

**Golden fixtures** (`internal/scoring/testdata/sources/*.json`): what HealthKit hands
over for four set-ups, Apple Watch + iPhone, Oura + iPhone, iPhone only (eight days, no
sleep tracking), Garmin one day and Apple Watch the next. Each file says in its `notes`
what must happen and works the numbers out: heart-rate hours per source, minutes, zone
minutes and the strain (constant heart rate per stretch makes it arithmetic), resting
heart rate, steps, energy, the night's source and minutes, each workout's curve source,
`User.sources`, the no-heart-rate card. Nothing is snapshotted from the code.
`TestSourceFixtures` runs them through the functions `computeDay` uses (no database, so
always); `TestEngineSourceFixtures` stores them as ingest does and lets the engine
score them (with `RYFT_TEST_POSTGRES_URL`), adding readiness and state: iPhone only stays
`calibrating` with no readiness on day 8 as on day 1. A change to a source rule shows up
here first.

**No heart rate** (`no-heart-rate-source`, info): data arrived in the last 7 days but no
heart rate (an iPhone alone, or a tracker that does not share it with Apple Health).
The card explains which scores a heart-rate source can help fill. Time in bed alone
gives estimated Sleep and leaves Recovery and Readiness empty.

### Overnight HRV selection (D257, D468 step 4, model 2026.12.5)

On each wake day read SDNN and RMSSD in the existing overnight window. For direct Garmin RMSSD, use
the summary interval alone. The simultaneous five-minute points are detail, never additional votes.
Apply the existing sleep-source preference, count and source-name tie break within each metric.
With both available, choose the method used on more scored days of the preceding 30 calendar days.
RMSSD wins equal counts. One available method wins by itself. With neither, leave HRV absent and
keep the most recent method for calibration. A missing method on an older measurement means SDNN.

Only the chosen method supplies log-HRV history and its baseline. A switch therefore starts short
history if fewer than seven prior measurements of that method exist. RHR and respiration keep their
own histories. Replacing a method invalidates later scores even if the numeric value stays the same.
HRV trends use the latest measured day's method within the range, with gaps for other methods.
The stored RMSSD label reaches the client through coverage.hrv_metric. SDNN retains the legacy
representation. No conversion. Model 2026.12.5 ships it with the 455-day rescore (OPERATIONS.md →
Rescoring); a rollback to 2026.12.4 clears the `rmssd` labels before its rescore (same section).
The insight "Best HRV in 30 days" and a behavior's HRV effect compare only nights of the newest night's method
(`TestBestHRV30dOneMethod`, `TestImpactsHRVOneMethod`); recovery needs no such care, as each method's night is
scored against its own baseline.
The rule is pinned in `overnight_metric_test.go` (selection, missing night, summary and points once, overlapping
sources, start times, separate baselines, the effect against 2026.12.4) and `night_metric_test.go` (switch, late
delivery, trend, PostgreSQL); the golden users have no RMSSD, so their files move only by `model_version`.

## Steps and active energy

`daily_scores.steps` and `active_kcal` are the local day's de-duplicated samples, summed
and rounded to whole numbers (`DayTotal`). A sample counts on the day it starts, so a
step sample from 23:55 to 00:05 belongs to the earlier day. `NULL` when no samples of
that type arrived. They feed `DailyScore`, `DayDetail.strain` and the trend metrics
`steps` and `active_kcal`. Active energy also feeds `DailyScore.energy`.

## Net energy

The API assembles `DailyScore.energy` on read. The stored `daily_scores.resting_kcal`
is the local day's `basal_energy` total, using the same `DayTotal` source
de-duplication, start-day assignment and rounding as `active_kcal`; a total outside
0–20 000 kcal (`MaxRestingKcal`) is stored as missing (a broken source). Only samples
in kcal count, and only while the account's current consent is to a policy version that
names basal energy (`model.NamesProfileBody`); the consent is checked again under the
consent lock when the row is stored. A pass under a grant that changed, or without one, skips
the total: the row keeps the total it held (none for a new row); only a pass under the current
grant stores its total, or clears it when it found no usable samples (D310).
A measured total takes precedence over a resting estimate. The diary contributes the known
energy subtotal when it is enabled and the day has a logged meal. Net energy is
intake minus the sum of active and resting energy, when all three are known.

For a resting estimate, Henry's 2005 Oxford weight-only equations give MJ per
day, with weight `W` in kg and age equal to the score day's year minus birth year.

| Age | Male | Female |
| --- | --- | --- |
| 18–29 | `0.0669 × W + 2.28` | `0.0546 × W + 2.33` |
| 30–59 | `0.0592 × W + 2.48` | `0.0407 × W + 2.90` |
| 60 and older | `0.0563 × W + 2.15` | `0.0424 × W + 2.38` |

For unspecified, missing or unknown sex, take the mean of the two equations
for the age band. The estimate requires age 18 or older, a birth year and a
positive weight. The weight and sex are the profile's manual ones and are read only
under a consent that names them (the same list); a HealthKit weight never feeds it. Multiply by `239.006` kcal/MJ. For today, multiply by the
elapsed fraction between the first instants of today's and tomorrow's local dates
(`DayStartIn`), accounting for DST: a day that starts at 01:00 because its midnight is
skipped (America/Santiago) is 23 hours from 01:00 (D349, `TestEnergyDayProgressSkippedMidnight`). Past
days use the full estimate. Round the resulting estimate and the diary subtotal
to whole kcal, with halves rounded away from zero.

Confidence is `null` when any of the three totals is missing. With all three,
count the unmet conditions among measured resting energy, at least two meals
and a finished day. Zero unmet conditions gives `high`, one gives `medium` and
two or more gives `low`. Drop confidence one step, to a minimum of `low`, if any
logged item lacks kcal. A day with logged items and no energy total has an
incomplete subtotal of zero; a day whose meals have no items is complete at zero.

## Fitness tiles (VO2 max, heart-rate recovery, active time)

On a stored day, the API reads the caller's samples by start time in the caller's local calendar
(D311). All windows include the first local midnight and exclude the last. PostgreSQL hands the rules
below one number per local day (the newest plausible VO₂ max, the mean of the plausible recovery
readings) instead of every reading; the results are the same (D311, Codex round 3 on #271).

- **VO₂ max (`vo2max`)** is the latest reading in ml/kg/min from the start of day − 29 to the
  start of day + 1. The larger value wins when two readings share a start time. Without a reading,
  the tile is `null`.
- **7-day change (`vo2max_delta_7d`)** is the shown value minus the value **shown for day − 7**: that
  day's own `vo2max` by the rule above (the latest reading from the start of day − 36 to the start of
  day − 6), from whichever source it came. It is the change the user saw: a switch to a second device
  with a different estimate shows as a change, as both values were shown. Both values are rounded to
  one decimal as shown before subtracting, so the change is exactly the difference of the two tiles.
  `null` when day − 7 had no value, `null` when day − 7 has no stored score (no tile was ever published
  for it, so there is nothing the user saw to compare with; `TestVO2MaxDeltaNeedsAScoredWeekAgo`, Codex
  round 2 on #271), and `null` unless the shown reading falls from the start of
  day − 6 to the start of day + 1 (an older reading alone is not a change). This replaced a
  same-source comparison before the model shipped (Codex round 1 on #271, finding 10): `API.md`
  promised "the same value as of 7 days earlier", and the same-source rule answered `null` or a
  different number after a device switch (`TestVO2MaxDeltaAgainstPublishedValue`).
- **Heart-rate recovery (`hrr_bpm`)** uses the day's plausible `heart_rate_recovery` readings in bpm.
  It is the sum of the readings divided by their number, rounded once to one decimal, half away from zero
  (the day routes average and round in PostgreSQL `numeric`: 19.8, 18.0, 18.3 and 18.1 give 18.6).
  The day is the local date from its first instant (`DayBoundsIn`): a day whose midnight is skipped
  starts at the transition (`TestDaysFitnessTilesHRRDayAndRounding`, `TestDayBoundsIn`; the mean is PostgreSQL's
  alone since D352). The tile is `null` without a usable reading.
- **Plausibility bounds** (D307 leaves the range check to the readers): a VO₂ max reading counts only
  from **10 to 100 ml/kg/min** and a recovery reading only from **0 to 120 bpm**, both inclusive
  (`vo2MaxMin`/`vo2MaxMax`, `hrrMin`/`hrrMax` in `fitness_tiles.go`; `TestVO2MaxOn`,
  `TestDaysFitnessTilesHRRDayAndRounding`). A reading outside them is ignored as if it had not arrived. HealthKit's
  estimates lie around 15–90 ml/kg/min and the one-minute drop around 5–80 bpm, so the bounds drop
  only sensor or unit errors. Recovery's lower bound is **0**, the bound ingest stores (D312): a 0 bpm
  drop is a stored reading and counts in the mean (it was 1 before the model shipped; Codex round 1
  on #271, finding 11). NaN and negative values stay out.
- **Active time (`active_min`)** uses the same de-duplicated heart rate, resting heart rate and
  maximum heart rate as day Strain. From each sample at 50% of heart-rate reserve or higher, count
  up to the next sample, capped at five minutes. Nonpositive gaps contribute zero. Heart rate
  contributes zero when maximum heart rate is at or below resting heart rate. Combine those
  intervals with every visible workout that **overlaps** the local day, clip to the day and count
  overlapping time once: this date's workouts (with the duplicates this pass decides) and those that
  started up to **48 hours** before midnight (`activeLookback` = `dupMargin` + `dupLongest`, the longest
  workout the duplicate decision sees whole) and run past it, visible as their own date's pass stored
  them. A 23:20–00:40 run counts 40 minutes on each date
  (`TestEngineActiveMinutesClipAWorkoutAcrossMidnight`). Round the total to whole minutes. With fewer
  than two heart-rate points and no workout, the result is `null`. With data but no credited time, it is zero.
  A workout's dates are queued for rescoring on add, move, delete and fold, and a Train session's on an
  edit or delete: every local date its interval overlaps (`model.LocalDatesOverlapping`, stepped by
  calendar date, so a whole 23-hour spring-forward day is included; an end at midnight adds no date;
  only the dates whose midnight is at most 48 hours after the start, the horizon active time counts,
  plus the end date), plus the date 24 hours after the start (sleep need), and for a move or an edit the
  old interval's too (D311). **Edge:** a workout longer than 48 hours is not counted on a date whose
  midnight is more than 48 hours after its start; completing a Train session announces only its start
  date (`session.completed`), so a session completed across midnight has its end date rescored only
  when something else queues it.
- **Active time needs a consent that names it.** Scoring computes and stores `active_min` only when the
  user's current consent is to a policy version in `model.NamesProfileBody` (2026-11-28 names active
  time, 2026-11-26 does not), whatever `CONSENT_ENFORCE` says; otherwise the column is `NULL`
  (`activeGrant`, `TestActiveGrant`, `TestEngineActiveTimeNeedsANamingConsent`). The rest of the
  day is scored as before. A later consent to an older version clears it on the day's next pass.
  The grant travels with the row: `UpsertDailyScore` takes the consent lock and stores `active_min`
  only while that grant is still the current consent, else `NULL` (a withdrawal during the pass
  stores nothing; `store.ScoreRow.ActiveGrant`, Codex round 2 on #271).
  The golden users consent to 2026-11-28, so the files pin active time.

Model **2026.11.2** stores active time when scoring a day. Older rows have `null` until rescored, and the
day routes serve `active_min` only from rows of model 2026.11.2 or later (`scoring.ActiveMinModel`,
`ModelAtLeast`): after a rollback, an older image's rescore keeps the column a newer pass wrote under its
own older `model_version`, and that value is not served. The sample-based fields reflect late arrivals
and deletions on the next read. A never-scored day has `null` for all four tiles.

**Consent.** All four tiles (`vo2max`, `vo2max_delta_7d`, `hrr_bpm`, `active_min`) are served only
while the caller's current consent is to a policy version that covers them (`model.NamesProfileBody`,
the list ingest's Fitness gate reads), whatever `CONSENT_ENFORCE` says; otherwise they are `null` and
no VO₂ max or recovery sample is read (Codex round 1 on #271, finding 7; `vo2max` since round 2: the
2026-11-28 policy lists the VO₂ tile and its change as computed).

## RYFT Age (D333–D336)

Computed by the api on read (`internal/ryftage`, pure functions of the stored day rows), never by scoring; the full
model with every constant, source and vector is `docs/RYFT_AGE.md`. In short:

```
delta = 10 · Σ w_i · ln R_i        age = max(18, calendar_age + delta)        calendar_age = year(E) − birth_year
```

| Input | `ln R` | `w` | Source of the ratio |
| --- | --- | --- | --- |
| Resting HR `r` | 0 to 60; `(r−60)/10 · ln 1.08` to 70; `ln 1.08 + (r−70)/20 · ln(1.33/1.08)` above, no cap | 0.7066 | Zhang et al., CMAJ 2016 |
| Steps `s` a day | `(min(s, 9000) − 8000)/1000 · ln 0.88` | 0.4773 | Master et al., Nat Med 2022 |
| Sleep `h` hours | `(6 − h) · ln 1.20` below 6; `(h − 9) · ln 1.34` above 9 | 0.8790 | Daghlas et al., JACC 2019 |
| Heart-zone minutes a week | linear (115, 0), (245, ln 0.76), (418, ln 0.71), (500, ln 0.68), flat outside | 0.6950 | Kany et al., Circulation 2024; Wei et al., EHJ 2026 |
| VO₂max (optional) | `(m − e)/3.5 · ln 0.88`, `e = 79.9 − 0.39·age − 13.7·female − 0.127·kg·2.2046226` | 1.0 | Mandsager et al., JAMA Netw Open 2018; FRIEND |
| Sleep regularity (optional) | linear (30, 0), (60, ln 1.16), (90, ln 1.52), (120, ln 2.11), capped | 1.0 | Huang et al., JACC 2020 (MESA) |

Model and weights: Lee, Esmaeilpour et al., arXiv:2611.08568v1 (2026), effective age with `G = 0.1` (Spiegelhalter
2016); the scoring-scientist's check of the constants against the PDF (Methods 4.1.1–4.1.5, Supplementary Table 1) is
**still open** (the PDF lies outside this repository). A missing input is 0 years with the weights unchanged.

- **Window (D333):** E a finished local day (yesterday for the headline, a Sunday for a stored week); 91 days in 13
  seven-day blocks back from E; a complete day has steps > 0 and a main night (a device night from model ≥ `ryftage.FirstZoneModel`, else the check-in); a valid
  week ≥ 2 complete days; `ok` ≥ 5 valid weeks, `preliminary` 2–4, else `locked`. **Unavailable** unless
  `model.RyftAgeAdult(year(E), birth_year)` (certainly 18 on E); `locked` without a birth year.
- **Inputs (D339):** RYFT Age reads resting HR, device nights and heart-zone keys from model ≥ 2026.12.3
  (`ryftage.FirstZoneModel`; 2026.12.1 until 2026.12.3 moved the resting-HR fallback behind the zone minutes, D341).
  Scoring takes the latest positive resting-HR reading on the local date, falling back to the previous date's
  latest positive reading for daily scoring (two positive readings at that instant: the higher, so row order never
  decides, `lastRestingHR`). RYFT Age admits only positive readings from the date itself and is
  `missing` under 4 readings. Heart-zone minutes are `missing`
  under 4 days with a value. Regularity is the n − 1 SD of the midpoint on the noon-to-noon axis and is `missing`
  under 7 nights. In-bed-only device nights use time in bed: `details.sleep_in_bed_union_min`, the union of the
  night's in-bed records, so overlapping records of one source count once (23:00–05:00 and 00:00–06:00 are 420
  minutes; `SleepTotals.InBedUnionMin`, rounded once on the union, ≤ `InBedMin`, written exactly when
  `sleep_in_bed_only` is). In-bed-only sources also rank by that union before rounding. Sleep and Recovery totals
  use the selected source's existing sum (D339, D351). The heart-zone
  average leaves out days without heart rate; steps and sleep still use those days. Sleep and regularity are
  `estimated` when at least 25 % of nights are in-bed-only nights or check-ins.
- **Confidence, range, trend, what-if (D335):** one point per core input `estimated`/`missing`/`limited` and one for
  `preliminary` (0 high, 1 medium, ≥ 2 low); a 90 % percentile bootstrap over the counted days, B = 1000, xorshift64*
  seeded with FNV-64a over (account id, `ryft-age`, E), `sorted[50]`/`sorted[949]` widened to the point; components
  in tenths by largest remainder so they sum to the shown delta; the trend 4 blocks − 13 blocks over common inputs
  only, for a full age with ≥ 3 of the 4 newest blocks valid; what-if over steps, sleep and heart-zone minutes in
  units of the user's own weekly SD (floors 500 steps, 15 min, 30 min/week), ranked by gain per unit.
- **Weekly rows (D336):** `ryft_age_weeks` keeps the unrounded result; a row is due on another `model_version`, a
  changed `inputs_digest` (SHA-256 of the window's day inputs and its VO₂max reading, canonical encoding version 1,
  **no profile field**: `ryftage.Inputs.Digest`, `TestDigestCanonical`) or a changed fitness component.
- **Changing a constant here moves every age:** it follows the bump rule below (a `ModelVersion` bump makes every
  stored week due on its next read; no rescore of the day rows unless the day keys change).

## Heart-zone minutes per day (D334, D336, D339, D351)

RYFT Age's activity input (D333) is weekly minutes at a moderate or vigorous effort by the source's rule: a minute
at 40–59 % of heart-rate reserve counts 1, at ≥ 60 % counts 2. `zone_minutes` starts at 50 %, so the value is
computed when the day is scored (`scoring.heartZoneMinutes`, `heart_zone.go`), in the strain step:

- **The curve:** the same points Strain integrates (the local day's heart rate after `DedupSources`, sorted) with the
  same `rhr` (`strainRHR`) and `maxHR`. The curve keeps the highest BPM at each timestamp after source selection,
  so a simultaneous zero never replaces a positive reading. Day and workout Strain, active minutes and workout
  coverage use that same collapse. Each interval runs from a point to the next, capped at 5 minutes
  (`maxSampleGap`), at the point's reserve `clamp((bpm − rhr)/(maxHR − rhr), 0, 1)`: weight 1 for `0.40 ≤ hrr <
  0.60`, 2 for `hrr ≥ 0.60`. The day's last point credits nothing; `maxHR ≤ rhr` credits nothing.
- **Usable interval (D339):** an interval `[p, next)` counts (zones, awake time, whether the day has heart rate)
  only when `p.bpm > 0` and `next` is later than `p` (`heartRateInterval`, the one rule). A 0 is a missing reading
  (an omitted value decodes as 0). Strain credits observed minutes only from usable intervals, so a zero-only day
  gives RYFT Age the same missing-input hint as a day with no heart rate.
- **Average-only workouts:** a visible workout (not a hidden duplicate) with `avg_hr > 0` (a 0 average is missing)
  whose samples hold no usable interval that starts at or after `start` and whose next point is before
  `WorkoutWindowEnd` (`sampledWorkout`: two samples at one instant or zero readings do not hide a valid average),
  this date's or an earlier date's that runs past midnight (the active-time lookback, 48 h), counts its duration
  clipped to the day at its average's weight. Overlapping workouts use the highest weight for each instant. The
  sample curve counts only the parts of capped intervals outside the union of those workout spans (D339). RPE
  contributes no zone minutes (D293).
- **Missing data:** both keys are absent without a usable sample interval or a counted average-only workout, so
  RYFT Age's heart-zone average leaves those days out (six 60-minute days and six days of zero readings average
  420 min/week, not the 210 that stored zeroes would give) while steps and sleep still use them. A lone sample is
  insufficient. A measured day can have zero qualifying minutes (valid readings below 40 % of reserve: a measured
  0, not missing). Two times the local day's length bounds the weighted total, including 23- and 25-hour DST days.
- **Rounding:** the fractional minutes summed, rounded once, half away from zero.
- **Across midnight:** each date integrates its own samples (a sampled run loses the ≤ 5-minute interval that spans
  midnight, as `zone_minutes`); an average-only run is clipped and counts on both dates.
- **`hr_minutes_awake`:** the same intervals, unweighted, whose point lies outside the day's main night
  `[sleep_start, sleep_end)` (all of them without a measured night). It tells a watch worn only in bed (≈ 60 awake
  minutes) from a quiet day. RYFT Age calls a day **heart-rate covered** at ≥ 300 and the component
  `limited` when fewer than half of days with a value are covered (a RYFT heuristic, D334; it moves a label only).

**Lookback at scoring time (D432).** Both keys can be computed for local today and the preceding
400 calendar dates, including day 400. Scoring checks the local date under the account lock shared with
timezone changes. A pass that found no usable heart rate clears both keys if it writes on day 400.
If local midnight moves the write to day 401, it retains eligible stored values, even when the pass
computed neither key. A rescore outside the window can retain values only from a row already scored by
model 2026.12.3 or later. This is the RYFT Age reader's floor for the resting-heart-rate fallback used in
zone minutes. The naming grant must still match, the birth year must qualify for the scored day and the
row must have been computed at or after the last withdrawal. Below the model floor, an out-of-window
rescore drops both keys.
Withdrawal, a disqualifying birth-year change and account deletion erase the values.
The 455-date rescore still supplies the other inputs
for RYFT Age (D339). Its weekly average excludes dates without these keys. With fewer than four counted
days with a zone value, the component is `missing` and has no value.

**The storage gate (D336, review S-B1):** both keys are written to `daily_scores.details` only when the day's pass
holds a current consent to a version in `model.NamesRyftAge` **and** the account has a birth year with
`model.RyftAgeAdult(year(day), birth_year)`, i.e. `year(day) − birth_year ≥ 19` by the day's local calendar year
(`scoring.heartZoneGrants`, `TestHeartZoneGrantAdultRule`: born 2008, no key through 2026-12-31, keys from 2027-01-01).
The grant travels with the row (`store.ScoreRow.HeartZoneGrant`); `UpsertDailyScore` rechecks the grant and the birth
year under `lockApply`, as `active_min`. A day also needs heart-rate data. The API reads
the keys only from model 2026.12.1 or later, RYFT Age only from 2026.12.3 (`ryftage.FirstZoneModel`, whose resting-HR
fallback its weeks must not mix with an older one), so previous ambiguous zeroes and overlaps are excluded until rescored.
The grant gate applies independently of `age.enabled` and `CONSENT_ENFORCE`. Pins: `TestHeartZoneMinutes` (every row of D334's table);
the wiring (the night, the 48-h lookback, hidden duplicates, `rhr`/`maxHR`) `TestHeartZoneOverlappingWorkouts` and,
on Postgres, `TestEngineHeartZoneWiring` (140 heart-zone and 59 awake minutes on one day); missing versus measured
`TestHeartZoneMissingIsNotMeasured` (zero readings and a 0 average: no key; readings below 40 %: a measured 0;
equal-timestamp samples in a 30-minute vigorous workout: 60). The in-bed union: `TestSummarizeSleepInBedUnion` and,
on Postgres through `store.ReadRyftAge`, `TestEngineAgeInBedUnion` (720 in bed stored, a 420-minute RYFT Age night).
No golden user's consent names RYFT Age, so the golden files carry neither heart-zone key.

## Strength (Train, M3b)

Logged strength sessions (`PUT /v1/sessions/{id}`, completed with `…/complete`) become a
**muscular load** on the TRIMP scale. It joins the day's heart-rate TRIMP *before* the
strain compression, so a day with only a logged session has a strain, and a day with
both gets more than either alone. Code: `internal/scoring/strength.go` (pure, tested) and
`strength_day.go` (the day pass). Decisions: D58–D63, D134–D138 (model 2026.10.2).

**Per set** (completed sets only, `completed_at` set):

| Load type | Set load before the scale |
| --- | --- |
| `weight`, `bodyweight` | `reps × (weight / e1RM)² × muscleFactor`, intensity capped at 1 |
| `time` | `duration_sec / 60 × 0.5 × muscleFactor` |
| `distance` | `distance_m / 100 × 0.4 × muscleFactor` |

- **Weight** is the bar for `weight` exercises; for `bodyweight` ones body weight ×
  `bodyweight_factor` plus any added load (a belt), minus any assistance (`assist_kg`,
  below), never below 0. Body weight is the session's `bodyweight_kg`, else the last one
  logged on an earlier session, else **75 kg**.
- **e1RM** is Epley, `weight × (1 + reps/30)`, with reps capped at **12**: the athlete's
  best over the completed working sets of that exercise in the **90 days** before the
  session's history ends, the session's own sets always included (so intensity never
  exceeds 1, and a first session, or the first after 90 days without the lift, is scored
  against itself). The history ends at the session's `ended_at`, or at its last
  completed set when that is later (`HistoryUntil`): a set stamped after `ended_at` is
  still the session's own. Why 90 days and not the best ever: below.
- **Unilateral** exercises log reps per side: × 2. **Warm-up** sets count × 0.25 and
  never set records.
- **muscleFactor** = (Σ primary muscle mass + ½ Σ secondary) × the exercise's
  **load factor**. Muscle mass, relative to the quads:

  | quads, glutes | hamstrings | chest, lats | lower_back, upper_back | adductors, traps | front_delts, triceps | side_delts, biceps, calves, abs | rear_delts, obliques | forearms |
  | --- | --- | --- | --- | --- | --- | --- | --- | --- |
  | 1.0 | 0.8 | 0.7 | 0.6 | 0.4 | 0.35 | 0.3 | 0.25 | 0.2 |

  Load factor by kind (custom exercises get these): barbell 1.0, dumbbell and
  kettlebell 0.9, machine 0.8, cable 0.7, bodyweight 0.32, cardio 0.3. Built-ins may set
  their own: the Olympic lifts and their variants **1.15** (speed and the whole body),
  weighted pull-ups and dips 0.6.

**Per session**: `muscular_trimp = Σ set load × 0.6`, one decimal; `strain` is that alone
on the strain scale (`21 · (1 − e^(−TRIMP/80))`); `volume_kg` is Σ reps × weight of the
completed working sets (both sides when unilateral).

**Calibration**, pinned by `strength_test.go` on the real seed library:

| Reference session | Muscular TRIMP | Strain |
| --- | --- | --- |
| 60 min, 5 × 5 back squat, bench press, barbell row at 80 % of e1RM, 80 kg athlete | 59.3 | **11.0** |
| 12 singles at 90 %: 6 snatches, 6 clean & jerks | 38.1 | **8.0** |
| 20-min bodyweight circuit: 4 × (10 push-ups, 15 bodyweight squats, 45 s plank), no history | 22.3 | **5.1** |

The spec gave the first one as "TRIMP ≈ 85 → strain ≈ 11", but 85 is strain 13.7 on the
existing compression; the strain values are what the user sees, so they are the anchors
(D59). Without a per-exercise load factor the formula puts the circuit near 15 and the
singles near 6.

**The day.** Scoring's pass for a local day takes the completed sessions *started* that
day and, for each one:

1. computes its load as above and stores `muscular_trimp`, `strain`, `volume_kg` on the
   session;
2. attaches it to **one workout**: a HealthKit workout of activity `strength`,
   `functional_strength` or `crossfit` that overlaps at least **half** of the session
   (largest overlap wins), else a workout scoring creates for it (`source = 'ryft-session'`,
   activity `strength`, the session's times, a fixed id), so the Strain screen lists it.
   The workout's `muscular_load` and `session_id` are set; its strain becomes
   `strain(heart-rate TRIMP + muscular load)`. Every pass re-decides: when the watch's
   workout syncs later, the load moves to it and the created workout is deleted;
   a deleted or discarded session's load comes off again;
3. adds the load to the day: `strain = strain(heart-rate TRIMP + Σ muscular_trimp)`,
   `strength_min` (minutes of those sessions), `volume_kg`, and
   `details.strength_week` (minutes, sessions and volume per muscle — primary in full,
   secondary half — over the 7 days ending that day).

Sessions are recomputed whenever their day is: after `…/complete`
(`ryft.session.completed`), after an edit or delete of a completed session
(`ryft.ingested`, reason `session`), after an import (`ryft.ingested`, reason `import`,
scored like a sync's days), and by `scoring rescore`. So a change to these constants takes
effect for history with a rescore (`OPERATIONS.md` → Rescoring).

**Records** (`PersonalRecords`), recomputed from all completed working sets of an exercise
whenever a session with it is completed, edited, deleted or imported: `e1rm` (Epley as
above), `max_weight`, `max_reps` and `max_volume` (reps × kg in one set) for `weight`
exercises; `max_reps` (and `max_weight` of added load) for `bodyweight` ones; none for
`time` and `distance`. Records are all-time: the 90-day window is only the reference for
intensity. An assisted set holds no record. The first set to reach a value keeps the
record. The insight `pr` reports one set today or yesterday, of a session logged in RYFT
(imported records are silent, **Imported history** below).

**Progression** (`NextTargetKG`, the `target_kg` of `GET /v1/plans/today`), rounded to
2.5 kg:

- `pct_1rm`: `target_value` % of the current e1RM, the best of the last 90 days (as
  above); none without a logged set of the exercise in that window, so a plan never
  prescribes a share of a max from long ago.
- `kg`: `target_value`, moved by a linear progression replayed over the history of that
  plan exercise (oldest first). Each attempt is compared with the weight it was shown
  (the target rounded to 2.5 kg). An attempt is met when at least the prescribed number
  of completed working sets reach `reps_max` or more at the shown weight or higher,
  with a 0.01 kg tolerance. A met attempt adds `increment_kg` to the unrounded target.
  A miss repeats the shown weight. After `deload_after` misses in a row (default 3), the
  new target is 10 % below the shown weight, rounded to 2.5 kg (`TestNextTargetKGAsShown`).
  An attempt whose session started before the plan's `progression_as_shown_from`
  (migration 0092: the migration's instant for plans that existed, none for later ones)
  keeps the rule it was shown under: compared with the unrounded target, the
  deload 10 % off it. So no target a user has already seen moves
  (`TestNextTargetKGLegacyHistory`). Other progression types keep `target_value`.
- `rpe`, `bodyweight`: no kg target.

An attempt is a completed session whose exercise names the plan exercise
(`plan_exercise_id`), or — when it names none — the same exercise on a session started
from that plan day.

**The shown weight is stored, not used (D352).** A session exercise carries `shown_target_kg`, the
weight the app showed when the session started. The replay does not read it: every attempt, including one
synced late, is replayed in start order against the replay's own weight, the rule above
(`TestNextTargetKGIgnoresShown`). So a session synced late can still be judged against a weight it was
not shown: a plan at 100 kg with `increment_kg` 5 and `deload_after` 2, two sessions both shown and
met at 100 kg, the first synced after the second, replays as 100 met → 105, then 100 against 105, a miss
(one of two): the next target is 105 kg and the late session is not credited.
A rule on the shown weight alone cannot fix that without a worse error. The shown weight is rounded
to 2.5 kg, so it carries neither the unrounded target, the miss streak nor the plan revision it was served
under, and the replay rebases on the current `target_value` (an edit is retroactive), so a snapshot from
before an edit cannot be told apart from a current one. The RFT-188 review sequence
(`TestNextTargetKGLateSyncAfterDeload`): `target_value` 101, `increment_kg` 1, `deload_after` 1; B (shown
100) meets 100 → 102.5 is served; C (shown 102.5) lifts 100 → miss → 92.5 is served; then A (started
before B, shown 100) misses and syncs late. Crediting B against its shown 100 advanced from 100 to 101,
then C's shown 102.5 was no longer a weight that replay produced, C counted as met at 100, and the
plan served 102.5 instead of 92.5. Judging every attempt against its shown weight and deloading
off the shown weight loses a plan edit (100 → 80 replayed from the old 100); deloading off the replay's
weight ends the review sequence at 80 instead of 92.5. The replay above gives 92.5 (A misses 100 → 90;
B meets 90 → 91; C meets 90 → 92 → 92.5). Using the field needs the progression state and plan
revision stored with each prescription (a token the app echoes, or a server-side prescription log): a
later model change.

**Assisted sets** (model 2026.10.2, D134). `Set.assist_kg` is the support a `bodyweight`
set had: an assistance machine's counterweight or a band, in kg (validation keeps it to
bodyweight exercises, 0–200, and never together with an added load; API.md → `Set`).

| | Rule | Why |
| --- | --- | --- |
| Weight | `max(0, body weight × bodyweight_factor + added − assist)` | The support acts on the moving body (the knee pad, the band under the foot), so it comes off the moved load kilogram for kilogram; the factor is the share of the body that moves, which the support does not change. At or above that share nothing is lifted. |
| Volume | reps × that weight | As for every set. |
| Muscular load | `reps × (weight / e1RM)² × muscleFactor`, unchanged | Intensity is relative to what the athlete can do, so the formula needs no special case. |
| e1RM reference | counts, with its weight | A user who only does assisted pull-ups needs a reference; an unassisted set (more weight) outweighs it anyway. |
| e1RM chart | no point | As for every unloaded bodyweight set (the chart shows `weight` and loaded `bodyweight` sets only). |
| Records | none | Twelve reps with 30 kg of support are not more than eight without, and there is no record kind for "least support". |

`assist_kg` null and 0 mean no support: every number is what model 2026.10.1 gave
(`TestAssistNilOrZeroChangesNothing`: 500 random sets and the three anchors). Calibration
(`strength_import_test.go`): pull-up (factor 1.0, muscleFactor 0.44), 80 kg athlete, 3 × 8
with 30 kg of support:

| Case | Weight | e1RM | Muscular TRIMP | Strain | Volume | Records | 2026.10.1 (support ignored) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Nothing else in the window | 50 kg | 63.3 | 3.9 | 1.0 | 1200 kg | none | 3.9, 1.0, 1920 kg, max_reps 8 |
| A week after 5 unassisted reps | 50 kg | 93.3 | 1.8 | 0.5 | 1200 kg | max_reps 5 (the unassisted set) | 3.9, 1.0, 1920 kg, max_reps 8 |
| 80 kg of support or more | 0 | none | 0 | 0 | 0 | none | as unassisted |

On its own, an assisted session loads like the same reps unassisted, because both are
measured against the athlete's own sets; next to harder sets it weighs what it is, less. The
built-in `assisted-dip` is a `weight` machine exercise whose number the machine shows as
support, so there a higher number means *less* work. The app maps an imported assisted dip
or pull-up to `dip` / `pull-up` with `assist_kg`, not to `assisted-dip` (D134).

**Why the e1RM reference is the last 90 days** (model 2026.10.2, D135). Model 2026.10.1 took
the best over every set ever logged. With RYFT's own history (the beta began on 2026-10-20)
that was the recent best. An import brings years: a lifter whose squat peaked two years ago
at 140 × 5 (e1RM 163.3) and now squats 5 × 5 at 100 kg (e1RM 116.7) would see that session
fall from strain 6.9 to 3.9, and every later squat session with it, until the old peak is
beaten. For the reference session (5 × 5 squat, bench and row at 80 %) next to peaks 25 % higher
two years earlier: 11.0 with the window, 7.9 against the best ever. A best from before a long
break does not describe what the athlete can lift now: maximal strength declines measurably
after a few weeks to months without training (Mujika & Padilla 2000; Bosquet et al. 2013).
Ninety days holds a training block and a rotation of lifts (a back-squat block, a
front-squat block, back squats again), and it bounds the days an import can move (below). It
is a window, not a decay: one constant, the same answer on every rescore (it is anchored at
the session's end, not at today), and a first session after a break is scored against
itself, as a first session always was. Sources: I. Mujika, S. Padilla, "Detraining: loss of
training-induced physiological and performance adaptations. Part II: long term insufficient
training stimulus", *Sports Med* 30(3), 2000, 145–154; L. Bosquet et al., "Effect of
training cessation on muscular performance: a meta-analysis", *Scand J Med Sci Sports*
23(3), 2013, e140–e149. They support the direction (strength fades over weeks to months),
not the exact 90: that is a judgement, pinned by the tests and open to the beta's data.

| Calibration (`TestE1RMWindow`, `TestHistoryUntilAndAssumedDurations`, `TestEngineScoresAgainstTheE1RMWindow`) | 2026.10.2 | 2026.10.1 |
| --- | --- | --- |
| 5 × 5 squat at 100 kg, a 140 × 5 two years (engine: 200 days) before | TRIMP 32.0, strain 6.9 | 16.3, 3.9 |
| Reference session; peaks 25 % higher two years before, its anchors a week before | strain 11.0 | 7.9 |
| A set exactly 90 days before the session's end / a minute inside | out / in | in / in |
| 4 × 5 at 100 kg and a 110 × 3 at +70 min, `ended_at` +45, +60 or +120 min | TRIMP 28.1 each | 30.2, 30.2, 28.1 |
| The three anchors (11.0, 8.0, 5.1) | unchanged | |

## Muscle freshness (D309)

`GET /v1/days/{day}` computes `DayDetail.muscles` on read in `internal/scoring/freshness.go`.
For today, the evaluation time `t` is the request time. For any other date, `t` is the next
midnight in the account's timezone: the first instant of the next date, which is the zone
transition where that midnight is skipped (America/Santiago springs forward at 00:00). The result is `null` until the account has a completed
session, then one entry per muscle in contract order, including on unscored days. No stored
scores move, so no model-version bump is needed.

A working set has a completion time strictly before `t`, belongs to a completed session,
uses a built-in exercise or the account's own exercise, and is outside the warm-up. The
hard-set count matches how training volume is prescribed and keeps the read path free of
e1RM history. Reps, weight and intensity are outside this calculation. A unilateral set
counts once. Each primary muscle gets weight `w = 1` and each secondary muscle gets `w = 0.5`
to give indirect work partial credit. A muscle in both lists gets the primary weight once.
A set of a `cardio` exercise (rowing, jump rope, the sled) weighs `× 0.3`, Strength's cardio
load factor: an interval tires a muscle less than a hard set. It still counts in `sets_7d`
and `last_trained_at`. The model uses the closed 18-muscle vocabulary.

Fatigue and freshness for muscle `m` are:

```text
F_m(t) = Σ w × exp(−(t − completed_at) / τ_m), for t − 14 × 24 h < completed_at < t
τ_m = 24 h + 24 h × muscleMass[m]
K = 10 / ln(2.5) ≈ 10.9136
freshness = clamp(round(100 × exp(−F_m / K)), 0, 100)
```

The 14-day window bounds the fatigue calculation. At that age even a primary set for the
largest muscles contributes about `exp(−7) ≈ 0.00091` to fatigue. The time constant uses the
relative muscle masses from Strength so larger muscles recover more slowly in the heuristic.
For example, quads and glutes use 48 h, chest uses 40.8 h, and forearms use 28.8 h. `K` sets
the anchor at 40 immediately after ten primary working sets, since `100 × exp(−10 / K) = 40`.
Rounding is half away from zero. The rounded score determines `state`: 80–100 is `fresh`,
50–79 is `recovering`, and 0–49 is `fatigued`.

`sets_7d` counts each working set that loads the muscle once, including secondary load,
over the open interval `(t − 7 × 24 h, t)`. `last_trained_at` is the latest working set
that loads the muscle in `(t − 90 × 24 h, t)`, older than the fatigue window included, or
`null` with no such set: not trained recently. The 90-day lookback keeps the read bounded on
a multi-year history; nothing that old moves the freshness.

| Reference (`freshness_test.go`) | Freshness | State | `sets_7d` |
| --- | --- | --- | --- |
| No working sets | 100 | `fresh` | 0 |
| Ten primary chest sets, 1 s old | 40 | `fatigued` | 10 |
| Ten primary quad sets, 24 h old | 57 | `recovering` | 10 |
| Ten primary quad sets, 48 h old | 71 | `recovering` | 10 |
| Ten primary quad sets, 72 h old | 82 | `fresh` | 10 |
| Ten primary quad sets, 6 days old | 96 | `fresh` | 10 |
| Ten primary chest / forearm sets, 24 h old | 60 / 67 | `recovering` | 10 each |
| Ten secondary-only triceps sets, 1 s old | 63 | `recovering` | 10 |
| Ten cardio calf intervals (jump rope), 1 s old | 76 | `recovering` | 10 |
| Ten primary quad sets, exactly 7 days old | 97 | `fresh` | 0 |
| Four primary quad sets, 8 days old | 99 | `fresh` | 0 |
| 100 primary quad sets, just inside / exactly at 14 days old | 99 / 100 | `fresh` | 0 |
| Training history last seen 15 days ago | 100 | `fresh` | 0 |

## Imported history (TI-1)

`POST /v1/train/import` (API.md, D124–D130) stores another app's history as completed
sessions with `origin = import`. Scoring treats them as logged sessions. This section says
what that means, with the decisions behind it (D134–D138).

**History changes once.** An import is a change to the past: records, e1RM references, the
next mornings' sleep need. It happens at the import and is then as stable as any other
history. The request queues the days whose stored numbers can move and sends one `ingested`
event (reason `import`), which scoring handles like a sync's days (`ComputeDays` over the
explicit list, then the stored days after a change; D100):

1. the local day of every created or updated session;
2. the days of `unchanged` sessions that an interrupted attempt queued and scoring has not
   finished;
3. the **dependent days** (`scoring.DependentScope`, D135): the user's other completed
   sessions started after the oldest changed one that
   - share an exercise with the changed sessions and start before the newest changed
     session's end + 90 days (later than that, no imported set is in their e1RM window), or
   - have no `bodyweight_kg` of their own, hold a bodyweight exercise and start after the
     oldest changed session with a body weight (their body weight is the last one logged
     before them, which may now be an imported one).

   The replaced version of an updated session counts as changed too. The store's query may
   return more days, never fewer: scoring an unaffected day again changes nothing. Days
   before the oldest changed session never depend on it, because every input looks back.

Only days in the 400 days ending today are scored (`MaxRangeDays`, as in a sync's window).
Older sessions are stored and count for records and the e1RM chart (and, within 90 days,
for the reference of later sessions); their `muscular_trimp`, `strain`, `volume_kg` and
`workout_id` stay `null`. Records are recomputed once per affected exercise.

**Why the dependent days are rescored, not left as scored.** A session's load is a pure
function of the stored history before it. A stored number that disagreed with that function
would move at the next edit of its day, a recompute or a rescore (`OPERATIONS.md` → Rescoring), at a time
nobody could explain. Rescoring at the import moves it once, when the user did something,
and `days_touched` names the days. The 90-day window keeps the reach to 90 days after the
imported sessions; with the best-ever reference it was everything after them, for good.

**Days that hold only imported sessions** (D137) are what a day with only a logged session
already is: a strain from the muscular load alone (a floor: without heart rate there is no
cardio or everyday movement in it), `strength_min` and `volume_kg`, a created `ryft-session`
workout, no recovery, no readiness, state `calibrating`. They feed what a logged session
feeds, and nothing more, because there is nothing more: the model has no strain baseline.

| Input of later days | From imported days | |
| --- | --- | --- |
| Yesterday's strain → sleep need (3 min per point, at most 60) and the readiness penalty | yes | the user trained that day |
| `details.strength_week` (7 days: minutes, sessions, volume per muscle) | yes | |
| The learned sleep baseline's qualifier (a strain under 10 the day before) | yes | |
| The HRV, resting-HR and breathing baselines | no | the days have none of them |
| `calibrating_reason`'s `W` (days with data) | yes: a logged session's strain is data | after a long import it can name `no_hrv` / `no_rhr` from the first synced day, which is then true of that account; a first night with HRV is still `short_history` |
| Sleep debt | no | it uses recorded Sleep with a need over seven calendar nights; gaps contribute zero |

Scoring stores at most one row per calendar day. Imported days with no overnight readings contribute
no readings to the 30-day baselines. The import walk re-scores stored days within 30 calendar days
of every changed input, up to the configured cap. An imported session can change the next night's
need through the day's Strain, and each changed history input extends the walk in the same way.

**Imported records are silent** (D136): no `PR` push and no `pr` card, however recent
(`store.PRsSince` leaves out records held by an imported session). They are history the
user already saw in the other app, and an import arrives in batches: a record on a card
after the first batch may belong to an older session in the next one. They are records
everywhere else (`GET /v1/exercises/{id}/history`, `Session.prs`, `pr_count`). An import can
take a record away from a session logged in RYFT (an older set with a higher value, or the
same value first); that record's card then goes too, which is right.

**Assumed durations** (D138). When the file has no duration, the app sends `ended_at` =
`started_at` + 60 min. Strain, muscular load, volume, e1RM and records do not read the
duration: a set's load comes from its reps and weight, and the history ends at the last set
when that is later than `ended_at`. The assumption shows in minutes only: `strength_min` (a
trend metric), `strength_week.minutes`, `SessionSummary.duration_min`, and the session's
workout window (which HealthKit workout it joins, by at least half an overlap, and the
span of the created one). No contract flag for now. If the app finds that most imported
sessions lack a duration, an optional flag on the import's session lets scoring leave their
minutes out (`null`) instead of counting 60.

**Not de-duplicated:** a workout logged in RYFT and also in the imported file becomes two
sessions, and both add their load to the day (a strain-11 session twice is 16). The app's
import skips a file workout that overlaps a session logged in RYFT (it has them from
`GET /v1/sessions`) and says so; scoring adds a rule only if the beta shows such pairs (D137).

## Heart-rate strain (D343)

Strain credits effective intensity `i = max(0, HRR − 0.25) / 0.75`. Each minute at that intensity
adds `i × a × exp(b × i)` to TRIMP. The day and workout paths use the shared Banister coefficients
`a / b`: 0.64 / 1.92 for male and 0.86 / 1.67 for female. Both the serving policy and the account's
health-processing consent must name sex for Strain (`model.NamesSexInStrain`, D310). Privacy 2026-12-17 is the first such version
(D432). Other grants and an unspecified, absent or unrecognised sex use the midpoint, 0.75 / 1.795.

With `CONSENT_ENFORCE=on`, both the Train session pass and the daily write recheck the grant that
admitted the day, including midpoint Strain and days without workouts. Train checks under the account
apply lock before changing session loads, attaching workouts, moving ratings or releasing attachments.
Sex-specific Strain also rechecks its grant at the daily write in every mode. A withdrawal or replacement
that wins the account lock rejects the corresponding transaction with `ErrConsentChanged`. Redelivery
reads consent again. The daily score and workout loads commit together, including crossing workouts.
When a Train-owned workout follows an edited session, the session pass records its new start and end and
its five stored load fields. If the daily write has no replacement for that workout, it clears the old
load only while both times and all five fields still match. A difference in any field skips the reset.
A score committed before withdrawal retains its Strain.

The conversion `21 × (1 − exp(−TRIMP / 80))` retains its existing scale.

| Example (resting HR 60, max HR 190) | Male Strain | Female Strain | Midpoint Strain |
| --- | ---: | ---: | ---: |
| Sitting below 25 % HRR | 0.0 | 0.0 | 0.0 |
| 60 min at 40 % HRR | 2.8 | 3.5 | 3.1 |
| 60 min at 75 % HRR | 14.4 | 15.3 | 14.9 |
| 120 min at 85 % HRR | 20.4 | 20.6 | 20.5 |
| Five minutes credited at 75 % HRR across a sample gap | 1.9 | 2.2 | 2.1 |

Like a change to max HR, a change to profile sex (or to the consent that lets it count) moves stored days and
workout loads only through a recompute (`POST /v1/recompute`) or a rescore. The Fitness RPE fallback reads the
current sex (under the same consent) at once, so until that recompute a rated workout and a heart-rate workout of
the same days can use different curves. The scale of 80 and its anchors were set on the male curve; validating
them for the female curve remains open. Nutrition's strain budget (`nutrition/score/strain_budget.go`) still
compares workout strain with the male curve's 0.7317 TRIMP/min at 60 % HRR (D343).

## Sleep (M4)

Code: `internal/scoring/sleep.go` (pure, tested in `sleep_upgrades_test.go`),
`compute.go` and `compute_steps.go` (the day pass), `learn.go` (the weekly estimate). Decisions: D65–D68.

**The night and the naps.** Day D's night window is D−1 20:00 to D 13:00 local (as
before); its segments come from one source (`DedupSleepSources`). Every cutoff (D−1 20:00,
D 10:00, D 13:00, D 20:00) is that clock time on that civil date (`sleepCutoff`,
`localClockIn`), not hours elapsed since the day's first instant: a clock time the zone
skips resolves to the transition, a repeated one to its first occurrence, the rule
`DayStartIn` uses for midnight. So day D's windows end exactly where day D+1's begin and a
segment counts on one day only, also across a clock change (RFT-186 F2). Before, a DST day
moved its later cutoffs by the hour: in America/Santiago on 2026-09-06 (midnight skipped)
the naps closed at 21:00 while the 7th's night opened at 20:00, so a 40-minute doze ending
20:30 was the 7th's sleep and also the 6th's nap, cutting 40 minutes from the 7th's need;
on a fall-back day (Europe/Berlin 2026-10-25) 19:00–20:00 belonged to no day
(`TestSleepWindowsTileAcrossTransitions`, `TestSkippedMidnightSegmentCountsOnce`,
`TestEngineSkippedMidnightSleep`). On a day without a transition between D−1 20:00 and
D 20:00 nothing moves (`TestSleepWindowsOnRegularDays`, a year in five zones). The day
start may be `DayStartIn`'s or `time.ParseInLocation`'s (the api's day view): the date is
the one 12 hours after it, so both name the same day. They are grouped into
blocks: a pause of **60 min** or more between one segment's end and the next one's
start ends a block. The block with the most minutes asleep is **the night**. Another
block that ends at or after **10:00** is a morning nap. Every other block stays with the
night, so dozing on the sofa at 21:00 still counts as before. A late sleeper's single
block ending at 11:30 is the night, not a nap.

D's naps are those morning blocks plus the sleep ending **13:00–20:00** local (which no
night window covers), also from one source. Pauses under **30 min** join one nap; a nap
counts from **20 min** asleep; the day's total is capped at **90 min**. That is
`daily_scores.nap_min` (`0` without naps).

A night recorded only as time in bed estimates asleep minutes at 90 % of that time. The night still
has sleep need, debt, performance and quality, and carries `sleep_estimated: true`.
Estimated sleep performance drops out of both Recovery and Readiness. Recovery renormalises
over available HRV, resting HR and respiratory rate. Without those signals both scores are null.
Readiness with any Recovery uses the same path as a night without sleep, including the overreach penalty.

**Need, term by term.**

| Term | Value | Column |
| --- | --- | --- |
| base | `users.sleep_base_min` (below) | `sleep_need_base_min` |
| strain | `min(60, 3 · yesterday's strain)`, rounded | `sleep_need_strain_min` |
| debt | `min(60, 0.3 · debt)`, rounded; debt over 7 calendar nights (0.7/day decay; a missing night contributes zero) | `sleep_need_debt_min` |
| nap credit | **yesterday's** naps (day D−1), at most 90 | `sleep_need_nap_min` |

`sleep_need_min = base + strain + debt − nap credit`. Each top-up is now rounded on its
own (it was the sum), so the terms the API reports add up; a need can differ by a minute
from before. The credit is computed from D−1's raw segments when D is scored, so a nap
that synced late counts as soon as D is scored again.

**Quality.** `quality = round(0.6 · performance + 0.2 · efficiency + 0.2 · restorative)`,
stored as `sleep_quality`. Restorative is `min(100, (deep + REM) / asleep / 0.40 · 100)`;
without stages it equals performance. Pins: the brand board's 82 % "good" is
performance 72, efficiency 95, restorative 100; the API example 91 is 87 / 95 / 100. It
used to be equal to performance. The Sleep screen reads the stored value and computes it
from the stored totals for nights not rescored yet.

**Consistency.** `100 − 0.5 · (σ bedtime + σ wake time)`, minutes, population standard
deviation on a noon-to-noon axis (23:30 and 00:30 are an hour apart), clamped to 0–100,
over the **7 nights** ending on D (D's own included) with at least **5** having data;
else `null`. Bedtime and wake time are the night's first and last segment. Pins: ± 15 min
around the same times → 85, ± 45 min → 55.

**Learned baseline.** Every Sunday from **04:00** local (scoring's 15-minute pass, once
per user and Sunday; skipped when the last estimate is younger than 6 days):

1. take the last **30 calendar days** through today, and the day before them for its strain only;
2. a measured night *qualifies* when that morning's recovery is **≥ 67** and the day before had a
   strain **< 10** (no score that day counts as easy; the oldest night's day before is the extra
   day read in step 1, `TestLearnedSleepBaseReadsTheDayBeforeItsWindow`);
3. with at least **14** measured nights and **7** qualifying ones, the estimate is the
   median minutes asleep of the qualifying nights, clamped to **360–570**;
4. it is stored as `sleep_base_learned_min` / `_at`. Unless the user set the baseline by
   hand (`sleep_base_source = manual`, which wins), it becomes `sleep_base_min` with
   source `learned`, and when that value moved the **last 7 days** are rescored in the
   same process, oldest first.

With too few nights the weekly estimate keeps the stored one. The rescore job does not (D340): before an
account's range it rescores the learner's window and runs the estimate on it (`ReconcileLearnedBase`); an estimate
the measured nights cannot confirm is dropped (`sleep_base_learned_min` / `_at` cleared) and a base not set by hand
goes back to 460, so the range is scored with it. A base set by hand stays
(`TestRescoreResetsALearnedBaseThatMeasuredNightsCannotConfirm`).

`scoring learn-baselines` runs the estimate for every user at once (`OPERATIONS.md`).
`PATCH /v1/me` with `sleep_base_min` makes the source `manual`; `sleep_base_manual:
false` goes back to the estimate, or to 460 without one. Migration 0013 marks users who
had already changed 460 as manual.

**Planner** (`GET /v1/sleep/plan`). Tonight's need from the baseline, **today's** strain
so far, the debt including last night and today's naps; time in bed = need ÷
efficiency, with efficiency the mean of available readings in the last 7 calendar nights through today, **90** without any and never
below **85**; bedtimes `wake − share · in bed` for 100, 85 and 70 %. Pin: the API example
(need 512, 569 in bed, 19:31 / 20:56 / 22:22 for a 05:00 wake).

**After a deploy that changes these rules**, rescore history (`OPERATIONS.md` → Rescoring)
so stored quality, consistency, naps and the need terms are filled for past days; days
not rescored report the whole need as base.

## Journal (M5)

Code: `internal/behavior` (pure, `behavior_test.go`), the api's
`cmd/api/journal.go`. Decisions: D74–D77.

**Which morning.** A journal entry is about a day: what the user did on day D (the
morning sheet asks about yesterday). Its effect shows the **morning after**: the
recovery and HRV of day D+1 (the night that ends on D+1) and that night's sleep
performance. Pairing an entry with its own day's morning would measure the night
*before* the behavior.

**Yes, no, unknown.** A saved day (`PUT /v1/journal/{day}`) holds exactly the
behaviors the sheet showed: `value_bool` true is a yes, false a no, for every kind (a
`count` behavior is yes when it happened at all, a `time` behavior when it happened
at that time). A behavior not sent on a saved day, and every day never saved, is
unknown and does not count.

**The effect.** For each behavior, over the entry days of the last **90** days whose
morning after is scored:

| Metric | Statistic |
| --- | --- |
| recovery | mean(yes) − mean(no), points |
| HRV | (mean(yes) − mean(no)) ÷ mean(no) × 100, % (nights with HRV only) |
| sleep performance | mean(yes) − mean(no), points |

A behavior is **unlocked** with at least **5** yes and **5** no days with a scored
recovery; HRV and sleep performance need 5 + 5 of their own and are `null` otherwise.
The interval is a **90 % percentile bootstrap**: both groups resampled with
replacement **1 000** times, the 5th and 95th percentile of the statistic. The
generator is seeded with the user, the behavior and the metric, so the same data gives
the same interval on every request. `significant` = the interval excludes 0. One
decimal.

**Order.** Unlocked behaviors first, by the size of the recovery effect; then locked
ones, fewest days still needed first. The list covers every enabled behavior and every
behavior with entries in the window (deleted custom behaviors excepted).

**The card** `behavior-impact` (notice): among the behaviors logged as done for
yesterday, the one with the most negative recovery effect that is unlocked and
significant.

**Computed on request**, not stored (D76): ~44 ms of CPU for 75 behaviors at once, under
15 ms for 25 (`BenchmarkImpacts75x90`). `ryft_behavior_impact_seconds` watches it.

## Max heart rate

Strain and the zones use heart-rate reserve, so they need `max_hr`. It comes from one of
three places (`users.max_hr_source`, migration 0019, D81):

| Source | `max_hr` | When |
| --- | --- | --- |
| `default` | 190 | nothing is known |
| `estimated` | `round(208 − 0.7 · age)` (Tanaka), age = this year − `birth_year` | `PATCH /v1/me` with a `birth_year`, unless manual |
| `manual` | what the user set | `PATCH` with `max_hr` (or `max_hr_manual: true`) |

`scoring.EstimatedMaxHR` computes it in integer tenths, so 35 years (183.5) rounds up to
184 for certain (`TestEstimatedMaxHR` pins seven ages). The estimate is taken when the
birth year or `max_hr_manual: false` is sent, not every January: a stored number never
moves by itself. Accounts that had changed `max_hr` from 190 before the migration are
`manual`. Changing it does not rescore history (`POST /v1/recompute`).

**The card** `max-hr-observed` (info): the highest heart-rate sample inside a workout,
per local day, over the last 90 days (`store.WorkoutPeakHR`: the samples, not the app's
`max_hr`, so every source counts the same). When two different days reach `max_hr + 3`
or more, the card suggests the lower of the two highest days, rounded. One day above can
be a strap glitch; two are a pattern. Nothing changes until the user sets it; the cards
are recomputed after every `PATCH /v1/me`.

## No night, no recovery (D434)

RYFT scores Recovery, and with it Readiness, from the night. A day **has a night** when the user's device recorded
any one of these (`scoring.HasNight`, a pure function of what `loadNight` already reads):

- a sleep segment of the day's night (`SplitDay`: a segment ending in the day's sleep window, from the one source
  picked for the night) of any stage, awake and in bed included (`details.sleep_start` is set exactly then);
- an overnight HRV (`overnightWindow`: the night as slept, or the night window without a sleep record);
- an overnight respiratory rate (the same window).

A known limit: without a sleep record that window is 20:00 to 13:00, so an HRV read in the evening or the morning
still makes a night (a watch charged overnight but worn in the evening). A core window for such nights is a
follow-up (D434).

A day without a night has **no recovery and no readiness** (`null`, `state` `calibrating`), whatever resting HR the
day has, and says why: `details.no_night`, served as `recovery_missing: "no_night"` (API.md → `DailyScore`). Strain,
steps, energy, sleep need and every other score are unchanged; the day's `rhr` is stored and shown as before.

**Why.** A resting HR is not a night. Some sources write one daily value for the whole day (one at local midnight,
uploaded in the morning), and on a night the watch was not worn that value comes from waking hours. Scored as the
night's resting HR against an overnight baseline, a daytime value well above it gives a large negative `rhr_z` and,
as the only signal present, a Recovery near 1: a red score that describes nothing the night did. Comparable products score
recovery from the night and show no score without one; RYFT now does the same.

What stays: a night with sleep but no HRV still scores from resting HR, breathing rate and sleep (the no-HRV path,
D294); a night recorded only as time in bed is a night (D340: Recovery then uses the HRV, resting HR and breathing
rate it has). An SpO2 alone is not a night: it never entered Recovery.

**Carried resting HR stays out of the baseline.** A day with no resting HR of its own shows the day before's
(`restingHR`, `details.rhr_carried`), because a watch writes the resting HR later in the day than the morning score.
That value is the day before's reading again, so from model 2026.12.4 it no longer counts in the following days'
resting-HR baseline: not in its mean or SD, not in `R` (`baseline_rhr_days`), and not in `W` (`store.History.HasData`
leaves a carried `rhr` out). Counted, one reading entered the baseline twice and a gap in wear looked like a night.
The 15-minute pass's behind-history check (`store.BehindHistoryDays`) counts resting-HR nights the same way, so it
does not take a carried day for a missing one. For `calibrating_reason`, a carried resting HR is not the day's own
signal either (`DayRHR`).

## Usual range per driver (D437)

`scoring.Drivers` compares a stored value with its own recent history for `GET /v1/days/{day}`. HRV, resting HR,
sleep performance and respiratory rate use the requested day and the preceding 30 calendar days (day − 30
through day − 1). Previous-day strain uses the stored value from day − 1 and its preceding 30 days (day − 31
through day − 2). A missing or invalid current value omits the driver. HRV, resting HR and respiratory rate need
a positive value. Sleep performance and strain also accept zero.

The requested day's driver values and eligibility flags come from the score served in the same response.

The usual range runs from the 20th to the 80th percentile of the usable values. Sort them and linearly interpolate
at ranks `(n − 1) × 0.2` and `(n − 1) × 0.8` from zero (Hyndman–Fan type 7). The middle 60% is robust to a single
sick night or a long-haul flight and needs no normality assumption for bounded or skewed measures like sleep
performance and strain. The range and position need at least 14 usable days, otherwise both are `null`.
`usual.days` counts usable values only.

HRV history uses the selected day's metric (SDNN or RMSSD). Legacy rows with no metric are read as SDNN. A carried
resting HR is excluded as both a current and historical value (D434). In-bed-only nights are excluded from sleep
performance history. The current day's estimated sleep performance can still be compared, with `sleep_estimated`
on the score.

Round value and bounds half away from zero, to whole numbers for HRV, resting HR and sleep performance and to
one decimal for strain and respiratory rate. Compare those displayed numbers for `below`, `within` or `above`.
Equality with either bound counts as `within`. Recovery z-scores still use their existing means and standard
deviations. The API computes the ranges on read and leaves all stored scores and the model version unchanged.

## Calibrating and its reason

Recovery compares each overnight signal with readings from the **last 30 calendar days** before the scored day
(`store.ScoreHistory`). Three counts come out of that window:

| Count | What it is | Stored as |
| --- | --- | --- |
| `W` | days in the window with data: an overnight HRV, a resting HR of the day's own (not one carried from the day before, D434) or a respiratory rate, a strain (heart-rate minutes or a logged session), a measured night's sleep, steps, active energy or resting energy (`store.History.HasData`), 0–30. A day with only an SpO2, a nap, estimated sleep, a single heart-rate sample or a workout without heart rate does not count: rare, and it errs toward `short_history` | not stored |
| `H` | of them, days with an overnight HRV (`hrv_ms > 0`): the N of the ln-HRV baseline | `baseline_hrv_days` (migration 0027) |
| `R` | of them, days with a resting HR of their own (`rhr > 0`, not `details.rhr_carried`, D434): the N of the resting-HR baseline | `baseline_rhr_days` (0027) |

`baseline_days = min(H, R)` (0006) and `calibrating = baseline_days < 7`
(`MinBaselineDays`). While a baseline has fewer than 7 values its SD is not the user's
but a population spread (0.18 in ln HRV, 3.5 bpm, 1.0 breath/min), and the state is
`calibrating`, though recovery and readiness may already be there (mostly sleep).

**Why it calibrates** (`calibrating_reason`, `scoring.CalibratingReason`, a pure
function of `W`, `H`, `R` and whether the day itself has an overnight HRV and a resting
HR), in this order:

1. `min(H, R) >= 7`: `null`, not calibrating;
2. the day brings a signal its window never had (`H == 0` and the day has an HRV, or
   `R == 0` and it has a resting HR): `short_history`, for both signals;
3. `W >= 7`, `H == 0` and the day has no HRV either: `no_hrv`;
4. `W >= 7`, `R == 0` and the day has no resting HR either: `no_rhr`;
5. otherwise `short_history`.

The question it answers for the app is "does waiting end this?". `short_history`: yes,
after `7 − baseline_days` more nights with both signals. `no_hrv` / `no_rhr`: no, not
until a source writes that signal to Apple Health (an iPhone alone, a watch that does not
share HRV). The decisions behind the rule (docs/API.md → `calibrating_reason`):

- **`W` decides when a missing signal counts as missing**, with the baselines' own bar
  of 7. A new account has `H = R = 0` because nothing is there yet, so it is
  `short_history` until its 8th day with data, the same day a complete account stops
  calibrating. Counting calendar days instead would call a user who synced once a
  month ago `no_hrv` on a single night.
- **`W` counts days with data, not every stored row.** A range or a rescore stores
  every day it covers, also the days before an account's first data
  (a rescore goes 400 days back), with nothing in them. Counted, they
  would make a watch user's first night `no_hrv` (30 rows, none with an HRV), and in
  the synthetic run below the two empty leading days would start `no_hrv` on the 6th
  day with data instead of the 8th. An iPhone alone still counts: its days have steps.
- **The day's own signal counts, and a new one names nothing missing.** The window
  holds only the days before, so on the first morning of a new source (a watch after
  ten phone-only days, or back after 30 days off) it has no HRV yet, though the night
  has one. That morning is `short_history` for both signals: a source has appeared and
  its other signal may simply not be synced yet. A watch writes the HRV in the night
  and its resting HR later in the day, so a score at 07:00 has the one and not the
  other; calling that `no_rhr` would say "no resting-HR source" until the next sync.
  The next morning the new signal is in the window (`H = 1`), and a signal still
  missing then, in the window and on the day, is named (`no_rhr`).
- **Only `H == 0` is `no_hrv`.** One to six HRV nights in the window are sporadic data
  (a watch worn some nights), and more nights do end them; calling that "no HRV
  source" would be wrong and would flip with every night.
- **`no_hrv` before `no_rhr`** when both are 0: HRV carries 0.45 of recovery against
  resting HR's 0.25, and `baseline_rhr_days == 0` shows the second gap.
- It is a classification of a state the engine already had, from counts it already
  had, not a new estimate: no published method applies, nothing is fitted, and the
  threshold is `MinBaselineDays`, unchanged.

**Stored, not derived on read**: `W` exists only while the day is scored, so the reason
and both counts are written with the row. They are results, not history inputs: a
change to them does not re-score the days after (`store.ScoreWrite`). Whether a day
has data is an input, though: steps or active energy appearing on a day that had none
re-score the days after it, as a changed HRV does (only their presence counts, so the
steps a day gains with every sync do not). Rows scored before 0027 have `NULL` in all
three, served as `null` ("unknown", not a fourth reason) until a rescore fills them. A
row an older scoring image wrote again after this one (a rollback re-pins images; that
image leaves the columns as they were) no longer agrees with its `baseline_days` and
`calibrating`, so the store serves it as unknown too (`store.knownCalibration`). That
check cannot see everything: when the older image's write happens to keep the same
`baseline_days` and `calibrating` (a re-score that changed neither), the counts and the
reason it left are served though they may be stale (a count above `baseline_days`, or a
reason that `W` or the day's own signal would now change). The next score by the
current image corrects them. A day that was never scored has all three `null`.

**The safety net** (`store.BehindHistoryDays`, the 15-minute pass) also compares the two
counts with the nights their window holds now: `baseline_hrv_days < n_hrv` or
`baseline_rhr_days < n_rhr` picks the day. `baseline_days` is the smaller count, so the
larger one (and its baseline) could move without it, as after a lost re-score; that row
is picked once and, re-scored, has the window's counts and is not picked again
(`TestEngineRescoreBehindSeesAStaleCount`). Rows scored before 0027 (`NULL` counts) are
not picked for that: filling them through the pass would spend its 50 days a pass on
the whole history of every active user for hours after the deploy, ahead of the days
that are really behind, for a field the app reads as "unknown" anyway. They are filled
by the next score of their day or by a rescore (`OPERATIONS.md` → Rescoring). `W` is not stored, so a
reason stale only in `W` is left to the re-score after a change (which treats a day's
data appearing as a change); the pass re-scores today and yesterday anyway.

**Calibration**, pinned without a database by `calibrating_test.go`: every branch
(day one `W = 0` → `short_history`; `W = 30, H = 0` → `no_hrv`; `W = 30, R = 0` →
`no_rhr`; both 0 → `no_hrv`; `H = 3` of 30 → `short_history`; `H, R >= 7` → `null`; the
7th window day as the edge; a new source's first morning, `H = R = 0` with the night's
HRV and with or without its resting HR yet → `short_history`; the next morning, `H = 1`
and still no resting HR → `no_rhr`) and, over every reachable state
`0 <= H, R <= W <= 30` with and without the day's own signals, that the reason is `null`
exactly when `Recovery` says not calibrating and that a signal is called missing only
when neither the window nor the day has it and the day brings no signal its window
lacked. With
`RYFT_TEST_POSTGRES_URL`, `TestEngineCalibratingReason` scores 40 nights for four
set-ups (both signals; no HRV, the report that started this; no resting HR; neither):
`short_history` through the 7th day (`W = 6`), the reason from the 8th (`W = 7`) on, and
`baseline_days = min(H, R)` on every day. The iPhone-only source fixture says the same:
days 1–7 `short_history`, day 8 `no_hrv`. `TestEngineCalibratingReasonIgnoresEmptyDays`:
31 empty stored days before the first night change nothing (the first night is
`short_history` with `W = 0`, not `no_hrv`). `TestEngineLateStepsRescoreTheReason`: a
week of steps synced late for days stored empty turns the 8th day from `short_history`
to `no_hrv` in the same pass. `TestEngineCalibratingReasonNewSourceMorning`: 10 phone-only days, a watch, 35
phone-only days, the watch again: `no_hrv` on the phone days from the 8th on,
`short_history` on each first watch morning. `TestEngineCalibratingReasonBeforeTheRestingHR`:
the first watch night scored at 07:00 with its HRV and without its resting HR is
`short_history`, and stays so once the resting HR syncs; a watch that never writes one
is `no_rhr` the next morning. `TestEngineCalibratingReasonFollowsTheRescore`:
a day scored before its history goes from `short_history` (0/0) to `null` (30/30) when
the history arrives. `TestEngineSafetyNetConvergesOnFreshScores`: on freshly scored
accounts (in order, no HRV, days missing, empty leading days, a backfill newest first)
every row's counts equal its 30 rows before, and the safety net picks nothing.

**Model version: unchanged** (2026.10.1). Nothing that was stored moves: recovery,
readiness, state, `calibrating` and `baseline_days` are computed as before, and the
tests that pin them pass unchanged. Before/after over the synthetic generator
(`scripts/synth.py 60`, scored as a 62-day range, in four set-ups: as generated, HRV on
every 4th night, no HRV, neither HRV nor resting HR): none of the 31 `DailyScore`
fields the api served before (`details` included) differs on any of the 248 days. The
new fields there: as generated, `short_history` on the 9 calibrating days (2 empty, 7
with data), `null` from the 8th day with data; no HRV and neither, `short_history` for
those 9, then `no_hrv` on the other 53; HRV every 4th night, `short_history` until the
7th HRV night, then `null`. The three fields are new and say what was already true. A
bump would announce moved numbers in `GET /v1/model` where none moved, and rows without
the fields are found by `baseline_hrv_days IS NULL`, not by their version.
**Rescore**: the 15-minute pass re-scores today and yesterday of every active user, so
the Today screen has the reason within a pass of the deploy. Older days keep `null` until a rescore (`OPERATIONS.md` → Rescoring)
(optional; it moves no stored number, it fills the three fields).

## A score that stays low (RL D.1)

`TestLowBandPersonas` scores 60 nights each for three people at their own usual values, with day-to-day
variation. A has low HRV (around 20 ms). B has only sleep and resting HR. C usually sleeps from 02:00
to 10:00. B stays calibrating by design because the source supplies no HRV (`no_hrv` after seven nights).
For B the test starts counting once the resting-HR baseline has seven readings. For A and C it starts
when calibration ends. Each person's time asleep varies around the default base of 460 minutes
(standard deviation 45 minutes, limited to 300–600 minutes), with another 15–30 minutes awake in bed.

Every day counted must have a Recovery. At most 10% may be low (1–33), with fewer than five low days
in any seven consecutive days. The 10% limit allows for occasional noise. The seven-day check catches
a bad week even when the overall share is small. It counts only days after calibration as defined above.
The [operations query](OPERATIONS.md#recovery-stuck-low-rl-d2) also counts lows during calibration for `low_5_of_7`.

HRV, resting HR and breathing rate are compared with personal baselines, so a usual reading scores near
50 even when absolute HRV is low. With usual sleep, red generally takes several signals well over one
standard deviation worse together. For A and C at 90% sleep performance, moving all three signals one
standard deviation in the adverse direction gives Recovery 40. At 1.6 standard deviations each scores
about 13 (`logistic(-1.6)`), bringing Recovery to 32.

For B, resting HR and sleep carry equal weight. Even a resting HR component near zero leaves Recovery
at 34 or higher when sleep performance is at least 67%. B needs both a short night and high resting HR
to reach red. That follows from the weights regardless of the random draw.

## Nutrition-to-Recovery

N2R 1.2.0 combines food quality, CGM impact, fuel adequacy and penalties based on dose and timing.
A night's caffeine evidence is every logged item after the previous night's bedtime through this night's selected
bedtime, by instant (measured, else expected; with no earlier bedtime the window opens at the intake date's start), so
an after-midnight coffee counts for exactly one night (D375). The item counts whatever date it was logged under. A
bedtime measured after one of two adjacent nights was saved moves their shared boundary. The night with the stale
boundary then loses its calibration pair (its score stays), so one item never feeds two pairs. Wake and intake dates are civil dates in the account's
zone, also across a skipped midnight. The same
nighttime calibration applies to every enrolled account and uses a fixed five-hour reference exposure. A night
adds a calibration pair only when every item logged up to bedtime has a known caffeine amount. A night with an
unknown amount shows its partial subtotal. It supplies no calibration pair and does not advance the tuning
watermark (D346, D354). Tuning admits pairs from verified model versions, currently 1.2.0. Verified pairs outside a
bounded rebuild can still tune within each rewritten night's 29-day lookback. The learned half-life, its watermark
and a saved night's half-life snapshot count only when a verified version wrote them (`calibration_version` and
`calibration_verified_through`, migration 0096); anything older reads as the prior, on the live tick too (D375). Alcohol uses the common dose and
timing rules. The EPA+DHA depot uses the Nutrition Score's scale, with linear points from zero to 10 at 250 mg.
[Calibration and context rules](architecture/nutrition/10-nutrition-to-recovery.md)

For carbohydrate targets, load minutes sum duration weighted by workout intensity within the local date.
Overlapping workouts contribute the highest weight at each instant. Workout minutes for sweat sodium still
count the wall-clock union. For a known strain above zero, recover TRIMP as
`−80 × ln(1 − min(strain, 20.9)/21)`. Divide by the workout's full wall-clock minutes for its rate. The weight
is the smaller of 1 and `rate / 0.7317`. The reference rate of 0.7317 TRIMP/min comes from 60% heart-rate reserve
on the male curve, with `i = (0.60 − 0.25)/0.75` and `0.64 × i × exp(1.92 × i)`. The 20.9 cap keeps the inverse
finite. A measured zero strain carries weight 0. Scoring records whether it measured the strain from heart rate (a
sampled curve, the average heart rate, or a Train muscular load: `workouts.strain_measured`, 0096); a row scored
before 0096 counts a zero as measured only with an average heart rate (D375). A replacement file keeps that evidence
through reconciliation even when it carries no heart rate.
With unknown strain, recorded HIIT and strength sessions with muscular load of at least 12 have weight 1.
Other workouts with unknown intensity have weight 0.5, a RYFT heuristic (about 48% heart-rate reserve).
A reconciled fragment keeps its share of the TRIMP, `21 × (1 − (1 − strain/21)^share)`, at the original rate.
Fragments of one recording at most one minute apart form one session for qualification, refuel windows and
turnaround. Overlap trimming never joins recordings of different Train sessions (D375). The session's combined strain is `21 × (1 − Π(1 − strainᵢ/21))`. The budget still integrates load
and energy from the individual fragments (D355).

| Load tier | Rule in descending priority | Carbohydrate |
| --- | --- | --- |
| `ultra` | More than 150 load minutes with at least one session that opens a refuel window, or a turnaround on a day that is otherwise `high`: a workout starting that day opens a refuel window, and another workout that also opens one, or the scheduled `next_workout_start_at`, starts less than 10 hours after its end | 10 g/kg |
| `high` | At least 75 load minutes, or an intense endurance workout of at least 45 minutes starting that day | 8 g/kg |
| `moderate` | At least 30 load minutes | 5 g/kg |
| `low` | All other days | 3.5 g/kg |

Measured strain of at least 12 qualifies as intense. A refuel window opens for an intense or recorded HIIT
workout longer than 45 minutes, or an endurance workout longer than 60 minutes. A turnaround (as in the `ultra`
row) gives four hours of refuelling after the first workout at 1.2 g/kg/h, whatever the day's tier. These
thresholds and load tiers are RYFT rules; the reference rate makes them conservative against Thomas, Erdman and
Burke 2016 (a 90-minute ride at 50% heart-rate reserve weighs 0.55, so about 50 load minutes, `moderate`). See D345.

## Hydration guide value (1.0.0)

The daily guide uses `goal_ml = base_ml + sweat_ml`. `base_ml` is `round(body_mass_kg × 33)` using today's
`GET /v1/me` → `weight_kg` for every requested date, or 2,500 ml when weight is unavailable. Round ties half away
from zero (Go `math.Round`, Swift `.rounded()`). The result is a guide value, not a medical recommendation (D391).

The sweat addition is 1.0 × N2R's estimated loss for the requested local date, rounded to the nearest ml.
It uses the profile's sweat rate (default 0.8 L/h) and N2R's workout minutes. Without N2R enrollment, pilot
access or current health-data consent, use 0 ml and `sweat_source: none` (D394).

The factor table shares version `1.0.0`. `water`, `electrolytes`, `coffee`, `tea` and unknown future types all
use a factor of 1.0 (D392). The calibration vectors are in `backend/internal/hydration/testdata/goal_vectors.json`
and the [Hydration API contract](API.md#hydration).

## Training-to-Nutrition plan

The coaching plan fits protein, carbohydrate and fat to the day's energy target. Calculations use kcal and grams.
Coaching 1.2.0 uses the workout evidence in D355 and the race-day floor in D356. Coaching resolves sex once
from the current health-processing consent. Only versions named in `model.NamesSexInCoaching`, coaching's own
list, admit profile sex; a version naming sex for Strain only does not (D375). The `unspecified` path uses the −78
Mifflin–St Jeor offset, midpoint heart-rate coefficients and the existing unspecified availability thresholds
(D357). The list is empty, so every account uses that path. Only a frozen expenditure from coaching 1.2.0 seeds a new
forecast's learned expenditure; older rows (possibly sex-shaped) fall back to the prior, while frozen plans are
still served as shown (D375).

1. Maintenance `M = Base + 0.72 × NetExercise`. Base is the estimated expenditure without the exercise contribution.
   Until a workout is measured on the day, `NetExercise` is the planned session's projected exercise, from before
   its start until the local day ends. Base starts from the most recent positive frozen expenditure of any age.
2. Start the target `T` at maintenance. Hypertrophy adds `Base × adjustment` (default 10%, configurable 5–15%).
   Fat loss subtracts `min(500, Base × adjustment)` (default 15%, configurable 10–20%) if the deficit is allowed.
3. With RED availability, set `T = max(T, optimum(sex) × FFM + NetExercise)`. The optimum is 40 kcal/kg FFM for
   male and 45 kcal/kg FFM for female or unspecified.
4. Set protein `P` to 1.8 g/kg body mass, or 2.0 g/kg for hypertrophy. Fat loss uses 2.6 g/kg fat-free mass (FFM)
   when FFM is known and positive.
5. The class carbohydrate target `Cc` is body mass times the class rate. Rates are 3.5 for REST, 4.5 for ZONE2_LOW, 6 for
   MODERATE, 8.5 for KEY_HIGH_INTENSITY, 9 for RACE, and 11 for TAPER_CARB_LOAD (9 for recreational athletes).
   Protective, RED and YELLOW days raise `Cc` to at least 4.5 g/kg.
6. The carbohydrate floor `Cf` is the largest applicable value: 130 g on every day (the adult RDA for
   carbohydrate, Institute of Medicine DRI 2005), at least 4.5 g/kg on protective, RED or YELLOW days, `Cc` on RACE
   and TAPER_CARB_LOAD, `min(Cc, 3.0 × mass)` on MODERATE and KEY_HIGH_INTENSITY, and the planned session's
   minimum fueling (the fueling card's lower rate, 30 or 60 g/h, × the session's hours). On race days the
   fueling minimum includes the pre-race meal's minimum grams (D356). `Cc` is raised to `Cf` when it is lower. The 3.0 g/kg training floor is a RYFT heuristic aligned with the availability marker for less than
   3 g/kg on high-strain days.
7. The fat floor `Ff(T) = max(0.6 × mass, 0.20 × T / 9)` is in grams. Protein and carbohydrate provide 4 kcal/g.
   Fat provides 9 kcal/g.
8. The macro floors require `F(T) = 4P + 4Cf + 9Ff(T)`. If `F(T) > T` and a fat-loss deficit applies, suspend it
   and return to maintenance with the RED floor where applicable. If the floors still exceed the target, raise
   it to `max(4P + 4Cf + 9 × 0.6 × mass, (4P + 4Cf) / 0.8)`. This is the smallest target that fits both fat
   floors. A fat-loss plan raised for this reason has its deficit suspended.
9. Set carbohydrate to `C = min(Cc, (T − 4P − 9Ff(T)) / 4)`, with `Cf` as its lower bound. Set fat to
   `(T − 4P − 4C) / 9`. The three macros add up to `T`.

A protective day has sick status or protective readiness. The first applicable reason wins. The order is availability outside GREEN, race or taper, protective day,
weight loss steeper than 1.4% over 14 days, then macro floors. The availability, deficit, class target and macro floor thresholds are RYFT plan rules.

## Check-in recovery

A morning without a wearable night (D291: no asleep stages or sleep-window HRV, or no `DailyScore.recovery`) can
have a **check-in**: bedtime, wake time, `perceived_sleep_quality` and `perceived_freshness` (1–10) and `soreness`.
`scoring.CheckinScore` (`internal/scoring/checkin.go`, a pure function; D292, D298) turns it into an estimate 0–100
with the scoring `ModelVersion` (from 2026.11.1). It is an **estimate from self-report**, shown as such
(`RecoveryStatus.source` `checkin`, `confidence` `medium`/`low`), never written into `DailyScore.recovery`, and never
part of baselines, trends or insights. A wearable night supersedes it. Not medical: no number here is a threshold
for anything but the app's own wording.

**Sources.** Self-reported wellness as a monitor of the response to training: Hooper & Mackinnon (1995, *Sports Med*
20:321, the questionnaire of sleep, fatigue, stress and soreness); Saw, Main & Gastin (2016, *Br J Sports Med* 50:281,
a systematic review: subjective measures track acute and chronic training load at least as well as common objective
ones). **Every constant below is a RYFT heuristic** (from the product spec, D292), not a published value; they are
versioned and will be calibrated against users with both a watch and check-ins.

| Part | Formula | Constants (all RYFT heuristic) |
| --- | --- | --- |
| `wellness_absolute` | `(0.65·quality + 0.35·freshness − 1) / 9 · 100` (1/1 → 0, 10/10 → 100) | 0.65 / 0.35 |
| `wellness_personal` | from ≥ 5 check-ins in the 14 days before (not the day): `z = (absolute − mean) / max(SD, 6)`, `personal = clamp(50 + 25·z, 0, 100)`; the sample SD of the unrounded prior absolutes | 5, 14 days, SD floor 6, 50, 25 |
| `wellness` | `0.7·absolute + 0.3·personal`; `= absolute` without the personal part | 0.7 / 0.3 |
| `duration` | `L` = 450 min, or `User.sleep_base_min` clamped to 360–600 while `sleep_base_source` is `learned` or `manual`. 100 from `L` to `L + 120`; below `L` linear to 40 at 300 min, 40 below; above `L + 120` −10 per hour, floor 75. `sleep_duration_min` = `wake − bed` in whole minutes (truncated): time in bed as reported | 450, 360–600, 120, 300 → 40, −10/h, 75 |
| `regularity` | today's sleep midpoint on the local clock (`tz_offset_sec`) against the circular mean of the newest ≤ 7 prior nights (a wearable night where the day has one, else its check-in), ≥ 3 of them: 100 within 30 min, 50 from 120 min, linear between; `null` with fewer or without a mean direction (D298) | 7, 3, 30, 120 → 50 |
| `n2r` | yesterday's Nutrition-to-Recovery score as is; `null` without one | |
| `recovery_score` | `0.50·wellness + 0.30·duration + 0.10·regularity + 0.10·n2r` over the parts present (a `null` part leaves out its weight; the others are scaled up), unrounded parts, rounded, clamped 0–100 | 0.50 / 0.30 / 0.10 / 0.10 |
| `acute_drop` | `z ≤ −1.5`, or quality ≤ 4 and freshness ≤ 4. Reason `checkin_below_usual` when `z ≤ −1.5` (also when both hold, D298), else `checkin_low_quality_and_freshness` | −1.5, 4 |
| `soreness` | **zero weight** (decided 2026-11-27, D292): stored, shown, kept for a later calibration; moves neither the score, `acute_drop` nor the readiness state; adds the reason `soreness_reported` only | 0 |

Why renormalise rather than count a missing part as 0: most no-watch users have no N2R and no regularity in their
first week, and a 0 would mark them down for data they cannot have yet.

**Calibration** (`checkin_test.go`; each case worked out in its comment):

| Case | Parts | Score |
| --- | --- | --- |
| 5 h, 3/3, no history | absolute 22, duration 40 | **29**, drop (low ratings) |
| 8 h, 9/9, no history | absolute 89, duration 100 | **93** |
| 7.5 h, 7/6 (the contract's example) | absolute 63, duration 100 | 77 |
| 5 h, 3/4 (the briefing example) | absolute 26, duration 40 | 31, drop (low ratings) |
| 14 × 6/6 (55.6, SD 0 → 6), then 5/5 (44.4), 8 h | `z` −1.85, personal 4 (3.7), wellness 32 | 58, drop (below usual) |
| 4 check-ins before | no personal part, wellness = absolute | |
| Duration (`L` 450) | 300 → 40, 375 → 70, 450 → 100, 570 → 100, 630 → 90, 720 → 75, 900 → 75; `sleep_base_min` 480 manual → `L` 480 | |
| Regularity | 2 prior → `null`; 03:00 ×3 vs 03:25 → 100, vs 05:00 → 50; 23:50 ×3 vs 00:10 → 100 (circular) | |
| Renormalisation (7/6, 7.5 h) | no regularity, no N2R: weights / 0.8 → 77; with N2R 50: / 0.9 → 74; all four parts, regularity 100 → 76 | |

**Readiness from a check-in** (`periodization.ReadinessWithCheckin`, D294): only where the HRV path yields `UNKNOWN`,
after the availability guardrail. No drop → `OPTIMAL`; a drop with a confounder of the evening before →
`ACUTE_LIFESTYLE_SUPPRESSION` (the confounders, then the drop reason); a drop without → `LOW_RECOVERY_UNEXPLAINED`.
Confounders (`periodization.CheckinConfounders`): the D − 1 N2R tags `alcohol_above_035gkg`, `caffeine_bed_high`,
`late_satfat_meal`, and the journal of the **day before** the wake day: `alcohol`/`alcohol_drinks` → `journal_alcohol`,
`caffeine_after_2pm` or `last_caffeine` at most 8 h before the reported bedtime (RYFT heuristic) →
`journal_late_caffeine`, `late_meal` → `journal_late_meal`, `sick`/`travel`/`work_stress` → `journal_sick`/
`journal_travel`/`journal_work_stress`. `LOW_RECOVERY_UNEXPLAINED`, and `ACUTE_LIFESTYLE_SUPPRESSION` with
`journal_sick`, get the HRV unexplained drop's protective plan (no fat-loss deficit, carbohydrate ≥ 4.5 g/kg). A
check-in never yields `AUTONOMIC_FATIGUE`; `CoachingBriefing.readiness_display` (`periodization.ReadinessDisplay`)
shows that HRV state as `LOW_RECOVERY_UNEXPLAINED`.

**Saved plans and the kill switch** (D295): the coaching tick saves a day's plan (`daily_energy_states.plan`) as
the user was shown it and, when a check-in's readiness changed it, the plan without that readiness beside it
(`recovery_off`). A reader with `recovery.checkin` off, and the stored night always, restores `recovery_off`, so
a past day's N2R equals that of an account that never had the flag. The saved N2R projection, the evaluation row
and the calibration are computed as if the flag were off.

**The athlete status's sick mode** (D332): on a date whose status is `sick` (with `today.recommendation` on and a
current grant naming the status) the plan is the protective one — no fat-loss deficit, carbohydrate ≥ 4.5 g/kg and
no train-low, whatever the readiness (`periodization.Input.StatusSick`; `TestStatusSickProtectsEvenWithGreenReadiness`,
`TestStatusSickNeverTrainsLow`). The saved plan never holds the status: the tick saves the status-independent plan
and its protective variant (`protective`, `protective_recovery_off`) for every day, and the reader picks the variant
per date at read time, so the flag, a withdrawal or deleting the status reach past days too. The evaluation row
measures adherence against the status-independent plan.

### Session RPE

A workout the user rates 1–10 (halves; `PUT /v1/workouts/{id}/rpe`) has Foster's **session load**
(Foster et al. 2001, *J Strength Cond Res* 15:109): `session_rpe_load` = round(round(minutes) × RPE) in arbitrary
units (60 min at 8 → 480; 45.4 min at 7 → 45 × 7 = 315), `energy.SessionRPELoad`, display only.

For the **coaching load** (acute 7 d, chronic 28 d, ACWR, TSB; `energy.Load`) a rated workout with neither usable
heart rate (no heart-rate reserve: no TRIMP) nor power (no TSS) counts on the TRIMP scale (`energy.RatedWorkout`,
D293): Banister's TRIMP with `r = RPE / 10` in place of the heart-rate-reserve fraction,
`minutes × r × a × e^(b·r)`, with the heart-rate path's constants for the sex (Banister 1991: 0.64/1.92 male,
0.86/1.67 female; RYFT's midpoint of 0.75/1.795 otherwise, and also without a consent to a policy version that
names sex for strain and a serving policy that names it, as described in **Heart-rate strain**). Reading RPE × 10 as the reserve percentage is a **RYFT
heuristic**. A flat AU → TRIMP factor was rejected: TRIMP per AU is `0.075·e^(0.1795·RPE)` with the default
constants (0.13 at RPE 3, 0.32 at 8), so one factor overstates easy sessions up to 2.3×.

| 60 min at | sex unspecified | male | female |
| --- | --- | --- | --- |
| RPE 8 (480 AU) | **151** | 143 | 157 |
| RPE 3 (180 AU) | 23 | | |

Heart rate or power, when present, wins and the rating only shows. When the coaching load's reconciliation
(`wearables.Reconcile`) keeps another copy of a rated session (a partner recording ranks above the app's copy), the
kept copy takes the rating if it has none, so the rating counts once whichever copy wins; that copy's own heart
rate or power still wins over it. **Day strain does not use the rating**
(decided 2026-11-27, D293): `DailyScore.strain`, its sleep-need top-up and `WorkoutDetail.trimp` stay heart-rate
and muscular-load based, so no stored daily number moves. Net energy is not moved by the rating either.

## Training load (Fitness)

D308 serves `DailyScore.training_load` on both day reads. The API computes it on read from
stored day scores, visible workout ratings and the first completed session. It writes no stored
number, so the scoring model version stays the same. The current day includes load so far.

- **Cardio** adds the unrounded `daily_scores.trimp` (the day's heart-rate samples only) and, for each
  visible workout starting on that local date whose curve is **not covered** by a stored row: with an
  `avg_hr`, the workout's stored `workouts.trimp`, which workout scoring computed from that average
  (`LoadFromAverage`; null, not scored yet, adds zero) and which the day's TRIMP does not contain; without
  an `avg_hr` and with a valid session rating (1–10), the RPE-derived TRIMP. A rating never adds on top of
  an `avg_hr` or of a covered curve. A workout with an `avg_hr` whose curve is not covered makes its date a
  heart-rate data day whatever the ratings flag says. A cardio data day has `hr_min > 0`, such a
  workout, or at least one valid rating, including ratings that add zero load. Ratings count only while
  the flag `recovery.checkin` is on for the account, their kill switch (D298, D299); with it off the
  cardio part is the stored heart-rate TRIMP plus the average-heart-rate workouts. The workout of a Train
  session (`session_id` set, or the session's own `ryft-session` workout) is left out of all of it: its
  sets are the muscular part, and it would count the same session twice.
- **Covered** is decided by what each daily rollup integrated, never by a recount of the live samples
  (D321). When scoring rolls up a date it stores, with the row's `trimp`, `daily_scores.hr_workouts`
  (migration 0075, `HRCoveredWorkouts`): the workouts, starting on that date or on the day before and
  reaching into it (hidden duplicates included), whose **own curve** the date holds: a usable interval
  (D339) of the date's own heart-rate samples, after `DedupSources` and the same-instant collapse over that
  date's samples (the slice `Strain` integrates), with both points in the window `[start, end + 1 µs)`
  (`sampledWorkout`). Workout scoring then stores that curve as the workout's load. Each date
  judges its own samples: a workout across midnight is covered by a date that holds two of its samples,
  not by one sample on each side, and the source per hour is chosen per date, as the rollup chose it. The
  API reads the rows of the lookback **through the day after the last row it serves** (that date's load
  is not summed: every window ends on its own date), so the list read ending on D, the one through D+1
  and the day view of D agree. A workout is covered when any row read lists it.
  - **Why the lists stay consistent with the trimp:** ingest rescores a sample's own date and, for a
    workout, its start date and +24 h; a deletion rescores the same dates (a heart-rate sample's own
    date, a workout's date and the next). A row's list and its trimp are
    always written together, so until a rescore both still hold the curve (no fallback: a deleted sample
    never doubles the load), and a late upload's fallback counts until the rescore swaps it for the curve
    (the number never dips).
  - **The fallback's stored load follows a change after midnight:** a sample added or deleted after
    midnight rescores that date only, so a date's rollup also stores again the `workouts.trimp` (and
    strain, zone minutes) of the day before's workouts whose window `[start, end + 1 µs)` reaches past its
    midnight (`crossingLoads`), with the resting HR of the workout's **own start date** (`strainRHROn`: that
    date's last resting HR, else the day before's, else its resting-HR baseline's mean, else 60, as its own
    rollup chose). Example: one sample at 23:50 and one at 00:10 store the two-sample curve; once the
    00:10 sample is deleted, the next date's rescore stores the average heart rate's load. Whichever of the
    two dates is scored last stores the same number, so no stored number moves for data scored after its
    last change (the golden files gained only the `hr_workouts` field; no model version bump; D321).
  - **Rows from before 0075** (`hr_workouts` null) say nothing about which curves their trimp holds. Such
    a row with a positive `trimp` covers every workout whose window touches its local date: the fallback
    is withheld, so the load can be short until the row is rescored, never counted twice. Such a row with
    no `trimp` holds no curve's load and covers nothing, so a phone-only date keeps its ratings. A date
    without a row covers nothing. **The backfill is required after the deploy:** training load is new on
    main, so every row is NULL then, and on dates with heart rate the ratings and average-heart-rate loads
    are withheld until the row is rescored. Production has no standing bulk runner (D246; a one-off job since D337, OPERATIONS.md → Rescoring → Every account on GCP), else it is per account,
    with that account's own access token, once (OPERATIONS.md → Rescoring; up to 400 calendar days, one
    request a minute):

    ```bash
    curl -fsS -X POST https://api.ryftlab.de/v1/recompute -H "Authorization: Bearer $ACCESS_TOKEN" \
      -H 'Content-Type: application/json' \
      -d "{\"from\":\"$(date -v-399d +%F 2>/dev/null || date -d '-399 days' +%F)\",\"to\":\"$(date +%F)\"}"
    ```

    Locally `RESCORE_LOCAL=1 scripts/rescore_all.sh 400`. No stored number moves with it except the new
    column.
  - **Edges:** a workout window longer than a day is seen only by the dates through the day after its
    start (the scorer's one-day lookback, the API's one extra date). The own-curve rule counts intervals,
    not usable minutes: `Strain` caps a gap at 5 minutes, so two samples an hour apart are covered with 5
    minutes of curve and no average for the other 55 (D9). One sample inside the window still integrates
    its pair with a neighbour outside it while the fallback counts as well (both as before D321; RFT-186
    tried to split that time and was reverted, D351 item 3).
- **Muscular** uses the unrounded `daily_scores.muscular_trimp`, the sum of completed session loads for
  the day. Muscular data days start on the local date of the first completed session, inclusive.
  Per-set RPE is outside this calculation.
- A null stored load contributes zero. A date without a score row contributes no stored load, but a
  rated workout on it still adds its RPE-derived TRIMP and an average-heart-rate workout its stored
  load, and either makes it a cardio data day (a phone-only day is the case the rating is for). Muscular data days count calendar dates even across gaps in scores.

`RatedWorkoutTRIMP(minutes, rpe, sex)` uses the workout's elapsed minutes, including fractions. Set
`i = max(0, rpe / 10 − 0.25) / 0.75`, then compute `minutes × i × a × exp(b × i)` using the
account's current profile sex and the same coefficients as day strain. Invalid ratings and non-positive
durations contribute zero. The coaching pilot uses the reserve fraction directly for TRIMP and also
accepts power load (TSS).

| 60 minutes at | Male TRIMP | Female TRIMP | Midpoint TRIMP |
| --- | ---: | ---: | ---: |
| RPE 3 | 2.9 | 3.8 | 3.4 |
| RPE 5 | 24.3 | 30.0 | 27.3 |
| RPE 8 | 115.1 | 128.8 | 123.1 |
| RPE 10 | 261.9 | 274.1 | 270.9 |

For each part, acute load sums the last **7** local calendar dates. Chronic load sums the last
**28** and divides by **4** for weekly units. Both windows include the selected date. Below **21**
data days in the 28-day window, `state`, `ratio` and the band edges are null. The band is
**0.8–1.3** times weekly chronic load, a RYFT display heuristic after Gabbett 2016. Use it as a
training guide only, without medical or injury-risk claims.

Round acute and weekly chronic to one decimal before deriving the band, ratio and state. Round the
two band edges to one decimal and the ratio of rounded acute to rounded chronic to two. State is
`below`, `optimal` or `above` by comparing rounded acute with the rounded edges. Equality at
either edge is `optimal`. With enough data and rounded chronic of zero, the band is 0–0, the ratio
is null, and state is `optimal` at zero acute load and `above` at positive acute load.

The arithmetic is decimal, not binary (D324). Each sum is first rounded to a whole number of
millionths of a load point, which removes floating-point noise; every later rounding is done in
integers and rounds half up. Example, pinned in `trainingload_test.go`: acute 13.2 and 27.4 on the
older 21 days give chronic 40.6 / 4 = 10.15 → **10.2**, band 8.2–13.3, ratio 1.29, `optimal`
(binary floating point gave 10.1, 13.1 and `above`).

## Strain target (M3; D331, served behind the flag)

`DailyScore.strain_target` is served for day D while `today.strain_target` is on for the account (D433, API.md → **Today: strain target, sleep regularity, status**). A pure function
of D's recovery and the `training_load` of **D − 1**, computed on read; no stored number moves and the model
version stays. It reuses the Fitness load (above) instead of a second load model: no 42-day/7-day
fitness-fatigue model (D331 says why).

**Recovery.** `DailyScore.recovery` on a wearable night (D291); otherwise, while `recovery.checkin` is on, the
`recovery_score` of D's current check-in (`checkin`, 0–100); else none. A `wearable` recovery on a day calibrating
with `calibrating_reason` `short_history` or `null` gives none (`no_hrv` and `no_rhr` do not end by waiting, so they
do not withhold it). A day with an athlete status (D332) gives none.

**Base range.** In tenths of a strain point, exact integers: `min = 40 + recovery`, `max = 80 + recovery`, so the
range is centred on `6 + 0.1 · recovery` and 4.0 wide. `recovery_high` ≥ 67, `recovery_medium` 34–66,
`recovery_low` < 34 (the thresholds of `DailyScore.recovery`'s colours).

**Form.** From `training_load` on D − 1 (computed for D − 1 whether or not it has a score row), adding in tenths
the parts whose `state` is not null (≥ 21 data days): `acute` = their `acute_7d`, `chronic` = their
`chronic_28d_weekly` (the one-decimal values served, so the sum is exact). A part without a state is left out: a
first week of lifting has a chronic load of about a quarter of its acute load and would read as overload.
`form = chronic − acute`. `null` (with `form_state`) when neither part has a state. The sum's state can differ from
each part's (the Fitness tiles show the parts, Today the whole). `form_state`: with `chronic` 0, `neutral` at
`acute` 0, else `fatigued`; otherwise the band of the Fitness load, edges `round1(0.8 · chronic)` and
`round1(1.3 · chronic)` with the same integer half-up rounding: `fatigued` above the upper edge, `fresh` below the
lower edge, `neutral` on or between them.

**Shift.** `fatigued` −15 tenths; `fresh` +10 tenths only with `recovery_high`; otherwise 0. Then both ends are
clamped to 0–210 tenths (a guard: with recovery 0–100 it never binds; recovery 0 and `fatigued` is 2.5–6.5). `reasons`: the recovery reason, then
`load_above_usual` (fatigued) or `load_below_usual` (fresh and shifted). The constants are a RYFT heuristic: the
centre maps recovery 34 / 67 to 9.4 / 12.7, so a green day's range overlaps the app's moderate band 10–14 and
reaches into high, a red day's stays light to moderate; 1.5 points down for a week of more than 1.3 × the usual
load, 1 point up for an under-loaded week on a green morning.

Test vectors, pinned in `strain_target_test.go`:

| recovery | `form_state` | range | `reasons` |
| --- | --- | --- | --- |
| 72 | `null` | 11.2–15.2 | `recovery_high` |
| 72 | `neutral` | 11.2–15.2 | `recovery_high` |
| 72 | `fatigued` | 9.7–13.7 | `recovery_high`, `load_above_usual` |
| 72 | `fresh` | 12.2–16.2 | `recovery_high`, `load_below_usual` |
| 67 | `fresh` | 11.7–15.7 | `recovery_high`, `load_below_usual` |
| 66 | `fresh` | 10.6–14.6 | `recovery_medium` |
| 50 | `neutral` | 9.0–13.0 | `recovery_medium` |
| 33 | `fatigued` | 5.8–9.8 | `recovery_low`, `load_above_usual` |
| 100 | `fresh` | 15.0–19.0 | `recovery_high`, `load_below_usual` |
| 1 | `fatigued` | 2.6–6.6 | `recovery_low`, `load_above_usual` |
| 0 (check-in) | `fatigued` | 2.5–6.5 | `recovery_low`, `load_above_usual` |

Both parts have a state unless the row says otherwise:

| combined acute | combined chronic | `form` | `form_state` |
| --- | --- | --- | --- |
| 810.0 | 600.0 | −210.0 | `fatigued` |
| 780.0 | 600.0 | −180.0 | `neutral` (upper edge) |
| 480.0 | 600.0 | 120.0 | `neutral` (lower edge) |
| 479.9 | 600.0 | 120.1 | `fresh` |
| 730.0 (612.0 + 118.0) | 690.0 (540.0 + 150.0) | −40.0 | `neutral` (band 552.0–897.0) |
| 13.3 / 13.4 / 8.1 | 10.2 | −3.1 / −3.2 / 2.1 | `neutral` / `fatigued` / `fresh` (band 8.2–13.3) |
| 0.0 | 0.0 | 0.0 | `neutral` |
| 12.5 | 0.0 | −12.5 | `fatigued` |
| cardio 760.0 + muscular 120.0 without a state (5 days since the first session) | cardio 600.0 + muscular 30.0 | −160.0 (cardio only) | `neutral` (band 480.0–780.0; with muscular, 880.0 against 630.0 and an upper edge of 819.0, it would be `fatigued`) |
| muscular 150.0, cardio without a state (20 data days) | muscular 140.0 | −10.0 (muscular only) | `neutral` (band 112.0–182.0) |
| neither part has a state | | `null` | `null` |

## Sleep regularity and social jetlag (M3; D331, served behind the flag)

`DailyScore.sleep_regularity` and `social_jetlag_min`, pure functions computed on read. Input: for each day, the
main night stored with it, `details.sleep_start` and `details.sleep_end` (local RFC 3339). A night is placed on the
**wall clock of its own day**: minutes from that day's local midnight, so 23:00 the evening before is −60 and 07:00
is 420; its length is end − start on the wall clock (a DST night is not corrected). A day without a night, or with
end ≤ start, has none. Naps and wake inside the window are not read.

**Sleep regularity** for D, over the nights of D − 7 … D: each pair of consecutive days that both have a night is a
pair (at most 7). For a pair, `mismatch = min(1440, |A| + |B| − 2·|A ∩ B|)` minutes, where A and B are the two nights'
intervals on their own clocks, and `agreement = 1 − mismatch / 1440`. `sleep_regularity = round(200 · mean(agreement)
− 100)`, rounded half away from zero, clamped to 0–100. `null` with fewer than 4 pairs. This approximates the Sleep
Regularity Index (Phillips et al. 2017: the chance of being in the same state 24 h apart, scaled −100–100) from the
main window only, at minute resolution; the clamp drops the negative half, which only alternating day and night
sleep reaches.

| Nights (D − 7 … D unless noted) | `sleep_regularity` |
| --- | --- |
| 8 × 23:00–07:00 | 100 |
| each night 60 min later than the one before (23:00–07:00, 00:00–08:00, …) | 83 (mismatch 120 per pair) |
| each night 135 min later than the one before | 63 (62.5 rounds up) |
| alternating 22:00–06:00 and 02:00–10:00 | 33 (mismatch 480) |
| alternating 23:00–07:00 and 10:00–18:00 | 0 (−33 clamped) |
| a 20-hour window next to a disjoint 8-hour one | that pair's agreement 0 (mismatch capped at 1440) |
| 5 nights, D − 4 … D, all 23:00–07:00 (4 pairs) | 100 |
| 4 nights, D − 3 … D (3 pairs) | `null` |
| 8 nights with D − 4 missing (5 pairs) | from those 5 pairs |

**Social jetlag** for D, over the nights of D − 27 … D: a night is a **weekend night** when its day (the day it
ends on) is a Saturday or a Sunday, else a weekday night. Its midpoint is `start + (end − start) / 2` on the wall
clock, taken modulo 1440 into 0 ≤ m < 1440 (a non-negative modulo: Go's `%` and `math.Mod` keep the sign of a
negative start; fractional minutes kept). Each group's midpoint is the circular mean (the angle of the mean unit
vector; no mean when its length is below 1e-6). `social_jetlag_min = round(min(d, 1440 − d))` with `d = |weekend −
weekday|` (both in 0–1440, so 0 ≤ d < 1440). `null` with fewer than 2 weekend or 5 weekday nights, or without a mean in either group. It is
Wittmann et al. (2006)'s MSF − MSW with the weekend standing in for free days and without the sleep-debt correction.

| Nights | `social_jetlag_min` |
| --- | --- |
| weekdays 23:00–07:00 (midpoint 03:00), weekends 00:30–08:30 (04:30) | 90 |
| weekday midpoints 23:50, weekend 00:20 | 30 (across midnight) |
| weekend midpoints 04:30 earlier than the weekday ones | 90 (never negative) |
| one weekend night | `null` |
| four weekday nights | `null` |
| two weekend nights with midpoints 00:00 and 12:00 | `null` (no mean) |

## Daily brief (D359, D360)

`CoachBrief` for day D (API.md → `GET /v1/coach/brief`; design in
`docs/work/2026-12-03-coach-brief-contract/plan.md`). Every rule below is a pure function of stored values, **computed
on read**: no stored number moves, no scoring `ModelVersion`, no `changelog.json` entry, no rescore. `DailyScore.strain_target`
(D331) stays as served; the brief's `train.strain_target` is its own field. The brief reads no `sex` (it uses
recovery, the Fitness load, the plan's availability as the plan computes it, sex-neutral after #314, and the
planner). Codes and numbers only; the app writes every sentence, descriptive ("above your usual load"), never a
risk, an injury or a diagnosis. Wellness, not medicine: no constant here is a clinical threshold.

**The plan-side effects follow D332's read-time-variant pattern.** The deficit decision (a deficit loosened or
paused when signals coincide, below) and the class from target change the coaching plan served for D, never the
frozen plan: `nutrition.daily_energy_states.plan` stays
rule-independent, and A3 builds the variants beside it and picks them at read time. Persisted rows keep reading the
rule-independent plan: the N2R night's budget and the evaluation's adherence (`model_evaluation_logs`), as D332 does for
the status. If A3 instead fed a variant into the N2R budget, a stored N2R score would move (N2R version, rescore): not
part of this contract. When A3 ships the variants, the **coaching** version moves, not the scoring model.

### Inputs

| Input | Definition |
| --- | --- |
| `status` | D's `athlete_status` as D332 counts it (the flag and a current grant naming it), else none. |
| `R` (recovery for the stance and target) | D331's recovery input for D: the wearable `DailyScore.recovery`, withheld while D calibrates with `short_history` or a `null` reason; else, with `recovery.checkin` on, D's current check-in `recovery_score`; else none. Bands as D331: high ≥ 67, medium 34–66, low < 34. "Not high" includes none. |
| `R_shown` (recovery for the pillar, the levers and the `recovery_*` reason) | The recovery the user sees: the wearable recovery also while `short_history`, else the check-in's, else none. |
| `R_usual` (the `recovery_*` reason's `usual`, D369, CB1; served from C2) | The median of `R_shown` over D − 28 … D − 1, rounded half up to a whole number, when at least 7 of those days have an `R_shown` and D's `R_shown` is not a wearable recovery while `short_history`; else none (`usual` `null`). Days without one are skipped, never read as zero. Computed on read: nothing stored moves, no `ModelVersion`. The reason's `source` (D369, CB3) is `wearable` or `checkin`, where `R_shown` came from. |
| `form_state` | D331's, from `training_load` of D − 1 (parts with ≥ 21 data days). "Load above usual" = `fatigued`. |
| `D331(D)` | D331's range in tenths before its shift, `(40 + R, 80 + R)`, or none (no `R`, or a status). |
| `plan` | The coaching plan for D. Read (with the food log and everything derived from it) **only while the account passes the Nutrition pilot's consent check** (`n2rConsent` on `GET /v1/coaching/daily-briefing`: the account's current grant is to the privacy version in force, whatever `CONSENT_ENFORCE` says). Without it there is no plan: `fuel` `null`, `setup.missing` holds `consent`, and nothing below that reads intake or the plan applies (Codex r1 on #316, finding 4). **The same check covers what the decision log projects into `yesterday`** (a stored row is an earlier read of the plan and the food log): without it `yesterday.strain_target` is D331's range for D − 1 as served (not the row's), `yesterday.stance` is `null`, `yesterday.energy_kcal` and `energy_target_kcal` are `null`, and `effect` holds only what yesterday's load changed (no `deficit_paused` or `deficit_loosened`, no `carbs_raised`, no `target_lowered` from the fuel term). A row kept across a policy change (no withdrawal, so D361 keeps it) is still stored and exported, never projected (Codex r2 on #316, finding 2; vector E17b). |
| `avail` (the brief's availability) | `periodization.CheckAvailability` (unchanged) over the plan's own inputs for D, except that every day whose feedback lacks `intake_complete: true` is passed as unlogged (`Intake` and `Carbs` nil). So it rests on **complete** intake only and needs 7 credible, complete days in the window; fewer give `UNKNOWN`, which is neither `YELLOW` nor `RED`. The plan's own `availability.state` reads every credible day (no `intake_complete`), so it can be `YELLOW` or `RED` where `avail` is `UNKNOWN`: it still shapes the plan the brief serves (its pause, its floors), never the brief's stance, range, guardrails or reasons (Codex r2 on #316, finding 1; vector E15d). The `availability_*` reasons' values are `avail`'s. |
| `days3` | D − 3, D − 2, D − 1. A day **counts** when its intake is credible (`energy.CredibleIntake`, against `energy.MedianLogged` of D − 14 … D − 1, the 50 % cut of `Learn`), the day's feedback has `intake_complete: true`, and the day has a frozen plan with `energy_kcal > 0`. A logged fasting day is credible (as in `CredibleIntake`) and counts. |
| `gate` (the fuel gate) | A `plan` for D and at least **2** of `days3` count; the same condition makes the fuel pillar `measured`. Every fuel signal (availability, the tag, the balance) acts on the brief only through it. |
| `ref(d)` | The energy target of the plan the reader picks for day d **without the brief's own variants**: the frozen plan, with D295's `recovery_off` and D332's protective variant where they count. Not the variant the brief served (that would make the balance depend on the previous brief, and a paused or loosened deficit would keep itself so while the user eats to the deficit plan). So `ref(D − 1)` is **not** `CoachYesterday.energy_target_kcal`, which is the plan as served, its variants included (vector E16). |
| `calibrating` | `CoachCalibration` non-null: no load part with 21 data days, or `R_shown` wearable while `short_history`. |

### Fuel term

`fuel_low(D)` is true when the `gate` is open (a plan and at least **2** of `days3` count) and any of:

1. `avail` is `YELLOW` or `RED`;
2. D − 1 counts (above) and its N2R result carries `underfueled_high_strain`;
3. `balance = mean(intake(d) − ref(d))` over the counting days is below `−margin`, with
   `margin = max(300, 0.15 · mean(ref(d)))` kcal/day over the same days. Unrounded; strict `<`.

No log, no signal: with the gate closed (no plan, or fewer than 2 counting days), fuel is not low, nothing shifts,
the stance is never `recover` (Stance, rule 2), `guardrails` is `[]` and no fuel reason is served, **whatever `avail`
says**. The plan's availability is computed from credible intake without `intake_complete`, so seven credible but
incomplete logs can make it `YELLOW` (low carbohydrate on a high-strain day) or `RED`; the brief does not act on that,
and a tagged yesterday alone does not open the gate either (Codex r1 on #316, finding 1; vectors E15a–c). **An open
gate does not let incomplete logs back in:** `avail` (Inputs) reads complete days only, so two complete days that
open the gate beside five incomplete ones give `UNKNOWN`, not the plan's `YELLOW` (Codex r2 on #316, finding 1;
vector E15d). The plan's own availability is unchanged: `fuel` still shows the plan as the plan computes it (a
deficit it paused for `availability` stays paused, with its floors); only the brief's stance, range, guardrails and
reasons ignore it.

- **Margin, 15 % with a 300 kcal floor** (RYFT heuristic, informed by cited data). Self-report under-reports energy
  by about 12–14 % with 24-hour recalls against doubly labelled water (Subar et al. 2003, the OPEN study, *Am J
  Epidemiol* 158:1), and a portion error of a few hundred kcal on one day halves over a 3-day mean. 15 % of the target
  sits above that, so a normal logging error does not fire; 300 kcal keeps a 1,800 kcal target (15 % = 270) from firing
  on one forgotten snack. Jonas (−640 against 2,650, margin 397.5) fires. Upper bound: the fixture's `eat_to_plan` of
  2 days needs a margin below 426.7 at his target (see Levers); 15 % keeps it (16 % would too, 17 % would not).
  Habitual under-reporters near 15 % will see it more often; its effect is conservative (a lower range; the deficit
  moves only with a second signal, below). To be checked against production after A3: the share of counting days on which it fires.
- **2 of 3 days:** one day is one log; requiring all 3 would let one unlogged day hide a deficit. The same count makes
  the fuel pillar `measured`.
- **The tag** is N2R's (`fuelMultiplier < 1`: a high or ultra day eaten below 75 % of its energy or carbohydrate
  target). **Availability** is the plan's own guardrail, recomputed on complete days only (`avail`).
- **Effect on the target:** `fuel = −10` tenths (−1.0). **Effect on the plan:** none on its own. `fuel_low` is one
  of the three signals of the deficit decision (below); fuel low alone never pauses or loosens a deficit (the
  owner, 2026-12-03, replacing the `fuel_low` pause of the first draft).

### Deficit decision

Amended by the owner on 2026-12-03 (D360): a rest day on its own, and a class from the target on its own, never
pause or loosen a fat-loss deficit; it moves only when signals coincide. An A3 variant of the plan served for D.

| Signal | Definition (all existing brief inputs) |
| --- | --- |
| `load_above_usual` | `form_state` `fatigued` (D − 1's training load). |
| `recovery_low` | `R` < 34 (D331's low band). The recovery score is already scored against the person's own baselines, so its low band is "below usual"; the medium band would make every middling day a signal. No `R` is not low. |
| `fuel_low` | The fuel term as above (the `gate`, complete days, the margin). |

`n` = the number of signals that hold. Only a deficit the frozen plan runs (`active`) can move; the first applicable
row wins:

| # | Condition | `fuel.deficit` | `deficit_reason` | Energy |
| --- | --- | --- | --- | --- |
| 1 | the plan's own reason (availability outside `GREEN`, race window, protective, rapid weight loss, the solver's `macro_floors` for the session-derived class) | `paused` | the plan's | the plan's |
| 2 | `avail` = `RED` (complete days only, the `gate` open), whatever `n` | `paused` | `availability` | maintenance |
| 3 | `n` = 3 | `paused` | `signals` | maintenance |
| 4 | `n` = 2 | `loosened` | `signals` | maintenance − deficit / 2 |
| 5 | `n` ≤ 1 | `active` | `null` | the plan's deficit target |

**Row 1 for plans saved before D344** (coaching 1.1.0): such a plan paused its deficit without saving a reason, so
`deficit_reason` would be `null` beside `paused`. The brief projects one from what the row kept, in
`periodization.Plan`'s order (`scoring.briefDeficitReason`, D376): `availability` when the saved availability state
is set and not `GREEN` (`UNKNOWN` counts, as in the old and the new rule), else `race_window` when the session class
is `RACE` or `TAPER_CARB_LOAD`, else the open fallback `unknown`. `protective` is never inferred by elimination (the
row keeps no readiness). A saved reason passes through unchanged. No stored number moves; `delta.reason` is unchanged.

Maintenance and the deficit are the plan's own (`M = Base + 0.72 × NetExercise`, deficit `min(500, Base ×
adjustment)`), so a loosened or paused day keeps the day's measured or planned exercise. `fuel.deficit_signals`
(always present) names the signals in the order `load_above_usual`, `recovery_low`, `fuel_low` exactly when
`deficit_reason` is `signals`, else `[]` (a deficit the plan or `RED` paused lists none, so the app never names a
signal that did not decide it). The **extra energy goes to carbohydrate first**, through `periodization.Plan`'s own
arithmetic: protein strictly constant, fat at the plan's floor `Ff(T)`, carbohydrate `min(ceiling, (T − 4P −
9Ff(T)) / 4)`; only above the class's carbohydrate ceiling (below) does the rest go to fat. The signals are read on
any day with a running deficit, a session day included; the class from target is separate (it never moves energy).

- **A plan frozen before coaching 1.3.0 has no fit** (Codex r1 and r2 on #324, D360). The brief serves it through the
  live walk (`periodization.RebuildFit`). The row fixes maintenance (`projected_kcal`), the deficit (maintenance −
  energy, valid only within `min(500, Base × [0.10, 0.20])`) and protein, but not the mass. **Reliable mass:** the walk's
  mass `m` counts only when `periodization.Plan`'s own equations at `m`, with no slack, give the row: the ceiling is
  Plan's class ceiling at `m` (class rate × `m`, raised only by Plan's floors: 4.5 g/kg outside `GREEN` or protective,
  130 g, the fueling minimum), the floors at `m`, the protein (1.8 / 2.0 × `m`, or 2.6 × FFM within the valid body-fat
  range), and the macros at the plan's energy within 1e-6. Then the variants use the mass and the class from the target
  as with a saved fit. On the fat-loss path with FFM the row pins the mass by one equation only, so a second mass can
  also match (the Codex r2 vector 2,210 / 156 / 280 / 51.78 at 80 and 86.296 kg; E18 at 80 and 64.214 kg). If the walk
  reads that second mass, it is accepted: Plan at that mass gives the capture exactly. **Without a reliable mass**
  (refused, e.g. a weight backfilled after the capture, or no mass): no ceiling or floor that depends on the mass, no
  class from the target, the plan's own class. Protein stays constant. Carbohydrate stays at the frozen grams and is
  never raised, because every mass the row allows had a ceiling at or above it and a raise could pass the true ceiling.
  Energy above the plan goes to fat, as Plan does above a class ceiling. The energy is the validated maintenance (pause)
  or maintenance − deficit / 2 (loosened). Without a validated maintenance, only `RED` pauses, at
  `E + min(500, (E − 0.72 × net exercise) / 9)`: the smallest deficit a 10 % adjustment can run, so never above
  maintenance. Protein and carbohydrate stay the plan's; the rest goes to fat. E18 under `RED`: rebuilt (80 kg) 2,300 /
  156 / 280 / 61.78 in the plan's REST, or 2,300 / 156 / 304 / 51.1 with the class from the target (ZONE2_LOW); held (75
  kg) 2,300 / 156 / 224.75 / 86.33; with no validated maintenance 2,172.22 / 156 / 224.75 / 72.14. Before Y4 the
  ceiling was `max(rate × m, plan carbohydrate)`, which hid a moved mass (75 kg passed on the Codex vector and served
  337.5 g instead of 360). The fail-safe added the largest deficit (E18 2,443.75, the vector 2,710, both above
  maintenance), and a held row's two- and three-signal days stayed active. Nothing stored moves.
- **Row 2, the safety guard** (confirmed by the owner on 2026-12-03, RED-S safety): `RED` alone pauses, as the plan's availability does today. Normally the plan's own availability is `RED`
  too (it reads the same latest window and more credible days), so row 1 applies with the RED energy floor and the
  4.5 g/kg carbohydrate floor; row 2 covers the plan frozen before yesterday's log was complete. It pauses only (at
  maintenance): the RED floors stay the plan's own.
- **Half the deficit at `n` = 2** (RYFT heuristic). One loosened day on E18's body is 172.5 kcal, all of it
  carbohydrate (+43 g), for the glycogen a heavy load or a poor night calls for: carbohydrate need scales with the
  work (Thomas, Erdman & Burke 2016; Impey et al. 2018, *Sports Med* 48:1031, "fuel for the work required"). Its
  cost to fat loss is small, about 22 g of body mass (172.5 kcal at the ~7,700 kcal/kg of the weight-loss rule of
  thumb, Wishnofsky 1958, *Am J Clin Nutr* 6:542), so one day does not cost the user's trust in the plan. The
  full pause needs all three pillars to agree. No trial pins a one-day half deficit; the amount is ours, to be
  checked against the share of loosened days per fat-loss account after A3.
- **Protein constant** (cited): in an energy deficit lean mass is kept with high protein, 2.3–3.1 g/kg fat-free mass
  for resistance-trained people (Helms et al. 2014, *IJSNEM* 24:127; the plan's 2.6 g/kg is inside it), and muscle
  protein synthesis stays raised for up to 48 h after resistance exercise (Phillips et al. 1997, *Am J Physiol*
  273:E99), so neither a rest day nor a loosened day lowers it.
- **Codes.** `fuel.deficit` gains the open value `loosened`; `deficit_reason` `signals` replaces the first draft's
  `fuel_low`; `fuel.deficit_signals` is new. `delta.reason` and `yesterday.effect` say `deficit_loosened` where a
  loosening explains the change, beside `deficit_paused` (open values; the contract adds them with this amendment).
- **The coach note** (C1/C3, its system prompt): rest-day copy speaks of lower carbohydrate and unchanged protein,
  never of "eating more because you rest"; when the deficit is loosened or paused it names the signals
  (`deficit_signals`, or `RED` availability) in the app's descriptive words, never a risk or a diagnosis.

### Stance

First match wins:

| # | Predicate | Stance |
| --- | --- | --- |
| 1 | `status` is set | `paused` |
| 2 | `avail` = `RED` and the `gate` is open | `recover` |
| 3 | `fuel_low` and (`form_state` = `fatigued` or `R` not high) | `ease` |
| 4 | `R` < 34 | `ease` |
| 5 | `R` ≥ 67, `form_state` ≠ `fatigued` (`null` allowed), not `fuel_low`, `overall` ≠ `low`, not `calibrating` | `build` |
| 6 | otherwise (a missing `R` and calibrating included) | `hold` |

`fuel_low` with `R` high and no `fatigued` load (the only way to have it outside rules 2–3) is `hold`. `overall` is
`low` only with training `missing`, which is calibrating anyway; the two conditions are kept apart because they answer
different questions.

### Target after the brief

`target(D)`, in exact tenths; none when `D331(D)` is none or the stance is `paused`:

1. `load = −15` when `fatigued`; `+10` when `fresh`, `R` ≥ 67 **and not `fuel_low`**; else 0. Fuel never raises:
   a `fresh` week on a fuel-low day keeps D331's base, so the +1.0 is dropped, not netted against the −1.0.
2. `fuel = −10` when `fuel_low`, else 0.
3. `total = max(load + fuel, −25)`; `min = 40 + R + total`, `max = 80 + R + total`; both clamped to 0–210 (D331's
   guard, never binds: the lowest is 15).
4. `recover` only: `max = min(max, 100)`, `min = max − 40`. Lowers or keeps, never raises; the range stays 4.0 wide.
5. `shift`, in this order, each only when it moved the range: `load_above_usual` (load −15), `load_below_usual`
   (load +10), `fuel_low` (fuel −10), `availability_red` (step 4 lowered `max`).

- **−1.0 confirmed** (RYFT heuristic): the size of D331's upward step, smaller than its −1.5 for a heavy week,
  because fuel is evidence about the inputs, the load about the measured response.
- **−2.5 confirmed** (RYFT guard): the two shifts' sum, so a fatigued, under-fuelled day goes down at most 2.5. With
  today's constants the floor is reached (Jonas) and never cuts; it stops any later shift from stacking.
- **The `recover` cap at 10.0** (RYFT heuristic): the top of the light band below the app's moderate 10–14, so the
  range stays light while availability is RED; kept as the API examples use it (58 → 9.8–13.8 → 8.8–12.8 → 6.0–10.0).
  The fuel shift applies before it, so a RED day is never above a YELLOW day at the same recovery (recovery 20:
  both 5.0–9.0).

### Class from target

When `periodization.SessionClass` falls through to `REST` (no planned session, no recorded minutes, no peak reserve
≥ 0.75, no race or taper day), the A3 variant sets the class from the target: `ZONE2_LOW` when the midpoint
`(min + max) / 2 < 90` tenths, else `MODERATE`; `session_class_source` `target`. No target → `REST` (`none`). Never
`KEY_HIGH_INTENSITY`, `TAPER_CARB_LOAD` or `RACE` from a target: those need a plan, a race date or a measured session.
A recorded workout later in the day replaces it (`session`).

**The class only sets the carbohydrate ceiling, within the plan's energy** (the owner, 2026-12-03, replacing the
first draft's "through the plan's own macro solver", whose `MODERATE` training floor paused E18's deficit with
`macro_floors` on most rest days). The energy is the plan's for the session-derived class (`REST`) after the deficit
decision above; the target's class never raises it, for every goal, and imposes no training floor (no 3 g/kg) and
no `macro_floors`. With `T` that energy, `P` the plan's protein, `Cf` the `REST` floor (130 g; 4.5 g/kg on a
protective, `YELLOW` or `RED` day) and `Cc` the plan's `REST` class target (3.5 g/kg, with the same raises):

- carbohydrate `C = max(Cf, min(max(Cc, rate(class) × mass), (T − 4P − 9Ff(T)) / 4))`, with `rate` 4.5 g/kg for
  `ZONE2_LOW` and 6 for `MODERATE` (the plan's class rates), `Ff(T)` the plan's fat floor;
- fat `(T − 4P − 4C) / 9`, so fat is at its floor whenever the room binds, and the three add up to `T`.

Both rates are above `REST`'s 3.5, so the class from target never lowers carbohydrate; it moves energy from fat to
carbohydrate only where the room left after protein and the fat floor exceeds 3.5 g/kg (a paused, loosened or
surplus day). On a deficit day of a body like E18's the room binds first, and both classes serve the frozen plan.

**Vectors on E18's body** (80 kg, fat-free mass 60 kg, base 2,300 kcal, `FAT_LOSS_RECOMP`, availability `GREEN`
unless stated, `gate` open, no session unless stated; maintenance 2,300, deficit 345 = 15 % of base, protein 2.6 ×
60 = 156 g; pinned against `periodization.Plan` at 2026-12-03, the loosened energy via a 7.5 % adjustment, the
paused via 0 %, the ceiling by the rule above):

| # | Brief | Deficit decision | Served plan (kcal / protein / carbohydrate / fat) |
| --- | --- | --- | --- |
| a | R 72, `neutral`, fuel within margin: `build`, 11.2–15.2, `MODERATE` (target, mid 13.2) | `n` = 0: `active`, `deficit_signals` `[]` | 1,955 / 156 / 224.75 / 48 (the fat floor 0.6 × 80; room 224.75 g < 280 g, so the class does not bind). The same plan on a recorded 60-minute moderate session (`MODERATE` from the session, net exercise 400 kcal, maintenance 2,588): 2,243 / 156 / 292.6 / 49.8. The rest day has 67.85 g less carbohydrate, the same protein, fat at its floor, and the same 345 kcal deficit |
| b | R 72, `fatigued`, fuel within margin: `hold`, 9.7–13.7 (`load_above_usual`), `MODERATE` (11.7); lever `easy_day` | `n` = 1 (`load_above_usual`): `active`, `[]` | as (a): 1,955 / 156 / 224.75 / 48 |
| c | R 30, `fatigued`, fuel within margin: `ease`, 5.5–9.5 (`shift` `load_above_usual`), `ZONE2_LOW` (7.5); `reasons` `recovery_low` 30, `load_above_usual`; levers `sleep_window`, `easy_day` | `n` = 2: `loosened`, `deficit_reason` `signals`, `deficit_signals` [`load_above_usual`, `recovery_low`] | 2,127.5 (served 2,128) / 156 / 267.875 (268) / 48: the 172.5 kcal are all carbohydrate (+43.1 g), protein and fat unchanged |
| c′ | as (c) with fuel low: 3 counting days at 1,555 against `ref` 1,955, balance −400 < −300 (margin `max(300, 293.25)`): `ease`, 4.5–8.5 (`load_above_usual`, `fuel_low`), `ZONE2_LOW` (6.5); `reasons` `recovery_low`, `load_above_usual`, `fuel_low` −400 (3 days); levers `eat_to_plan` 1, `sleep_window` | `n` = 3: `paused`, `signals`, [`load_above_usual`, `recovery_low`, `fuel_low`] | 2,300 / 156 / 304 / 51.1 (fat floor 20 % of 2,300; `REST`'s ceiling alone would give 280 / 61.8) |
| d | R 72, `neutral`, balance within margin, `avail` `RED`: `recover`, 6.0–10.0 (`fuel_low`, `availability_red`; 11.2–15.2 → 10.2–14.2 → cap), `ZONE2_LOW` (8.0); guardrail `availability_red`; lever `eat_to_plan` `null` | `n` = 1 (`fuel_low`), paused by `RED`: `paused`, `availability`, `[]` | the plan's own availability `RED` too (row 1, the usual case): 2,700 / 156 / 360 / 70.7 (the RED floor 45 × 60 kcal, the unspecified-sex optimum; carbohydrate floor 4.5 g/kg; `changed` `target_capped`, `deficit_paused`, `energy_raised`, `carb_floor`). The frozen plan still `GREEN` (row 2, the guard): 2,300 / 156 / 304 / 51.1 (`changed` `target_capped`, `deficit_paused`) |

**What this means for a fat-loss user** (the owner's rule): on an ordinary rest day the deficit runs at its target,
with less carbohydrate than a training day and the same protein; it is halved only when two of load, recovery and
fuel say so, and paused when all three do or availability is `RED`. A user with 3–4 rest days a week keeps the full
deficit on each of them unless the signals coincide.

**Why 9.0** (threshold RYFT heuristic; the rates cited): a midpoint below 9 caps the range below 11, about
−80 · ln(1 − 11/21) ≈ 59 TRIMP, roughly 80 minutes at 60 % heart-rate reserve and less above the day's background:
an easy hour, the 3–5 g/kg band for light activity in Thomas, Erdman & Burke 2016, so `ZONE2_LOW`'s 4.5 g/kg. From 9 the
range reaches into the app's moderate band, about an hour of moderate work, their 5–7 g/kg, so `MODERATE`'s 6 g/kg as a
ceiling (its 3 g/kg training floor needs a session). `REST`'s 3.5 g/kg as the ceiling would leave a day with room in
its energy short of carbohydrate for the session the brief itself suggests; within the energy, never above it.

### Confidence

| Pillar | `measured` | `estimated` | `missing` |
| --- | --- | --- | --- |
| `training` | a load part with 21 data days (`form_state` non-null) | reserved | otherwise |
| `recovery` | `R_shown` wearable outside `short_history` / a `null` reason | a check-in, or a wearable while `short_history` / `null` reason | no `R_shown` |
| `fuel` | the `gate` is open (a `plan`, under the Nutrition consent, and ≥ 2 counting days of `days3`) | reserved (A5, fat-free mass) | otherwise, or no plan |

`overall`: `high` when all three are `measured`; `low` when recovery is `missing` or any two pillars are `missing`;
`medium` otherwise.

### Levers

Candidates, in this order, at most two:

1. `eat_to_plan` when `fuel_low`. `days`: when rule 3 of the fuel term fired, the smallest k in 1–3 such that
   the window of day D + k (the newest 3 − k of `days3` that count, plus k days at balance 0) has a mean of at least
   `−margin` (today's margin); `null` when only availability or the tag fired (availability clears over 7-day
   windows; its guardrail's `clears_when` says so).
2. `sleep_window` when `R_shown` is present and < 67 and `recover` is non-null.
3. `easy_day` when `fatigued` and not `fuel_low`.
4. `check_in` when `R_shown` is none and `recovery.checkin` is on.

`paused` has no levers (the status says what the user is doing). `eat_to_plan` and `easy_day` exclude each other, as do
`sleep_window` and `check_in`, so the cap of two never binds with these four; it stays as the contract's guard.
Behaviours only: a lever never names a score to reach.

### Sleep window (`recover`)

- **Usual wake time:** the main nights stored with D − 6 … D, their `details.sleep_end` as minutes on the wall clock
  of their own day (D331's placement; the night window keeps it in −240 … 780, no wrap). With at least **3**, the
  median (an even count: the mean of the two middle values, floored to the minute), as `HH:MM` mod 1440. Fewer → no
  window, `recover` `null`.
- **Tonight:** `GET /v1/sleep/plan`'s rules for that wake time at `as_of` (need, efficiency, `bedtime_100`).
  `bedtime_from` = `bedtime_100` on the local clock floored to the quarter hour; `bedtime_to` = from + 30 min; `wake`
  the usual wake time; `need_min` the planner's.
- **Why** (RYFT heuristic): flooring never asks for less than the full need at the window's start; the late end costs
  15–30 minutes in bed, about 94–97 % of the need, always before `bedtime_85` (15 % of any time in bed over 200 minutes
  is more than 30). Median, not mean: one late morning does not move it. 7 days and 3 nights as the check-in's
  `suggested_wake_time`.

| Input | Result |
| --- | --- |
| wakes 06:40, 06:55, 07:10, 06:30, 07:45 | usual 06:55 |
| wakes 06:30, 06:40, 07:00, 07:20 | usual 06:50 |
| 2 nights | `recover` `null` |
| wake 06:30, need 480, efficiency 90 (in bed 533) | `bedtime_100` 21:37 → 21:30–22:00 (`bedtime_85` 22:57) |

### Vectors

`m`/`e`/`–` = measured / estimated / missing (training / recovery / fuel). Balances are against `ref`. Unless a row
says otherwise: no status, availability `GREEN` (the plan's and `avail`, every logged day complete), no session, not
calibrating, `recovery.checkin` on, a usual wake time, the Nutrition consent check passed.

| # | Inputs | Stance | Target | `shift` | Class (source) | Confidence | Levers |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F1 Mara 2027-01-18 | R 72 wearable; 520 / 560 `neutral`; 3 counting days, within margin; HYPERTROPHY | `build` | 11.2–15.2 | | `MODERATE` (target, mid 13.2) | high (m/m/m) | |
| F2 Jonas | R 52 check-in; 810 / 600 `fatigued`; 3 days 2,010 vs `ref` 2,650: −640 < −397.5; FAT_LOSS_RECOMP, deficit active in the frozen plan | `ease` | 6.7–10.7 (9.2 − 2.5 / 13.2 − 2.5) | `load_above_usual`, `fuel_low` | `ZONE2_LOW` (target, mid 8.7); deficit `loosened`, `signals` [`load_above_usual`, `fuel_low`] (`n` = 2; R 52 is not low) | medium (m/e/m) | `eat_to_plan` 2 (k = 1: −426.7), `sleep_window` |
| F3 calibrating | 9 of 21 load days, 4 of 7 nights; R_shown 61 wearable `short_history` (R none); no food log | `hold` | none | | `REST` (none) | low (–/e/–) | `sleep_window` |
| F4 paused | `sick`; protective plan | `paused` | none | | `REST` (none); deficit `protective` | as computed | |
| F5 guardrail | `RED` since 2027-01-16 (24 kcal/kg FFM); R 58 wearable, `neutral` | `recover` | 6.0–10.0 (9.8–13.8 → 8.8–12.8 → cap) | `fuel_low`, `availability_red` | `ZONE2_LOW` (target, mid 8.0); deficit `availability` (the plan's own; `n` = 1) | high (m/m/m) | `eat_to_plan` (`null` unless the balance fires too), `sleep_window` |
| F6 no food log | R 70 wearable, `neutral`, plan, < 2 counting days | `build` | 11.0–15.0 | | `MODERATE` (target, mid 13.0) | medium (m/m/–) | |
| F7 not set up | no goal, no N2R profile; R 55 wearable, `neutral` | `hold` | 9.5–13.5 | | (`fuel` `null`) | medium (m/m/–) | `sleep_window` |
| F8 stale 2027-01-17 | Mara's day before, R 69; an easy run planned that day | `build` | 10.9–14.9 | | `ZONE2_LOW` (session; the target would give `MODERATE`, mid 12.9) | high | |
| F9 null recovery | phone-only night, no check-in (check-ins on), `neutral`, fuel measured, fuel not low | `hold` | none | | `REST` (none) | low (m/–/m) | `check_in` |
| E1 fresh + fuel low | R 72, `fresh`; 3 days −500 vs 2,500 (margin 375) | `hold` | 10.2–14.2 (+1.0 dropped, −1.0) | `fuel_low` | `MODERATE` (12.2) | high | `eat_to_plan` 1 (−333.3) |
| E2 floor reached | R 0 check-in, `fatigued`, `YELLOW`, balance within margin | `ease` | 1.5–5.5 (4.0–8.0, total −2.5) | `load_above_usual`, `fuel_low` | `ZONE2_LOW` (3.5); deficit `availability` (the plan's own wins over the signals' `n` = 3; `deficit_signals` `[]`) | medium (m/e/m) | `eat_to_plan` `null`, `sleep_window` |
| E3 RED before fuel | R 72, `fatigued`, `RED` | `recover` | 6.0–10.0 (8.7–12.7 → cap) | `load_above_usual`, `fuel_low`, `availability_red` | `ZONE2_LOW` (8.0) | high | `eat_to_plan` `null` |
| E4 RED, low recovery | R 20, `neutral`, `RED` | `recover` | 5.0–9.0 (cap does not bind) | `fuel_low` | `ZONE2_LOW` (7.0) | high | `eat_to_plan` `null`, `sleep_window` |
| E5 status first | `sick`, `RED`, R 20, balance −640 | `paused` | none | | `REST` (none); deficit `availability` | as computed | |
| E6 no credible intake | R 50, `neutral`; D − 3 … D − 1 = 400, 2,300, 380 against a median 2,200 (cut 1,100): 1 counting day | `hold` | 9.0–13.0 | | `MODERATE` (11.0) | medium (m/m/–) | `sleep_window` |
| E7 low confidence | R 80 check-in; 20 load days (no part with a state); no food log | `hold` | 12.0–16.0 | | `MODERATE` (14.0) | low (–/e/–) | |
| E8 null recovery, fuel low | no `R`; 3 days −640 vs 2,650 | `ease` | none | | `REST` (none); deficit `active` (`n` = 1: fuel low alone; no `R` is not `recovery_low`) | low (m/–/m) | `eat_to_plan` 2, `check_in` |
| E9 heavy week | R 72, `fatigued`, fuel within margin | `hold` | 9.7–13.7 | `load_above_usual` | `MODERATE` (11.7) | high | `easy_day` |
| E10 low recovery | R 30 / 29, `neutral` | `ease` | 7.0–11.0 / 6.9–10.9 | | `MODERATE` (mid 9.0, not < 9) / `ZONE2_LOW` (8.9) | high | `sleep_window` |
| E11 the tag | R 60, `neutral`; D − 1 counts and carries `underfueled_high_strain`; balance −200 vs 2,600 | `ease` | 9.0–13.0 | `fuel_low` | `MODERATE` (11.0) | high | `eat_to_plan` `null`, `sleep_window` |
| E12 the tag, day incomplete | as E11, D − 1 `intake_complete: false` (D − 3, D − 2 count) | `hold` | 10.0–14.0 | | `MODERATE` (12.0) | high | `sleep_window` |
| E13 margin floor | `ref` 1,800 (15 % = 270 → margin 300); balance −290 / −310 | `hold` / `ease` | R 60: 10.0–14.0 / 9.0–13.0 | – / `fuel_low` | `MODERATE` | high | `sleep_window` / `eat_to_plan` 1, `sleep_window` |
| E14 two counting days | R 60, `neutral`; D − 3 unlogged; D − 2, D − 1 at −450 vs 2,400 (margin 360) | `ease` | 9.0–13.0 | `fuel_low` | `MODERATE` (11.0) | high (m/m/m) | `eat_to_plan` 1 ((−900 + 0) / 3 = −300), `sleep_window` |
| E15a availability on incomplete logs | R 60 wearable, `neutral`; the plan's `YELLOW` from 7 credible logs (`avail` `UNKNOWN`) (the 7-day mean carbohydrate below 3 g/kg with a high-strain day in the window), every day `intake_complete: false`: 0 counting days | `hold` | 10.0–14.0 | | `MODERATE` (12.0); a fat-loss deficit stays paused with the plan's own `availability`, `guardrails` `[]` | medium (m/m/–) | `sleep_window` |
| E15b | as E15a with `RED` | `hold` (not `recover`) | 10.0–14.0 | | `MODERATE` (12.0); the plan's own `availability` pause and RED energy floor stay, `guardrails` `[]`, no `COACH_GUARDRAIL` | medium (m/m/–) | `sleep_window` |
| E15c the tag alone | as E15a with `GREEN`; D − 1 counts and carries `underfueled_high_strain`, D − 3 and D − 2 do not: 1 counting day | `hold` | 10.0–14.0 | | `MODERATE` (12.0) | medium (m/m/–) | `sleep_window` |
| E15d the gate open, availability on incomplete logs | R 60 wearable, `neutral`; 80 kg, fat-free mass 60 kg, `ref` 2,300 (margin 345). D − 2, D − 1 complete at 2,300 kcal and 300 g carbohydrate (on target, untagged): 2 counting days, the gate open, balance 0. D − 7 … D − 3 credible but incomplete at 2,000 kcal and 150 g, D − 5 high strain. The plan's availability `YELLOW` (`low_carbohydrate_availability`: 2.41 g/kg over 7 days, EA 34.8); `avail` `UNKNOWN` (2 complete days of 7). Both pinned against `periodization.CheckAvailability` at 2026-12-03 | `hold` | 10.0–14.0 | | `MODERATE` (12.0); a fat-loss deficit stays paused with the plan's own `availability`, `guardrails` `[]`, no `COACH_GUARDRAIL` | high (m/m/m) | `sleep_window` |
| E16 the balance reads `ref`, not the served plan | R 60, `neutral`; D − 3 unlogged; D − 2, D − 1 at 1,880 against frozen 2,200 each; D − 1 was served 2,600 (its deficit paused by the signals, `deficit_reason` `signals`), so `yesterday.energy_target_kcal` is 2,600: balance −320 > −330 (margin 15 % of 2,200). Against the served plan it would be −520 < −360 and fire | `hold` | 10.0–14.0 | | `MODERATE` (12.0) | high (m/m/m) | `sleep_window` |
| E17 Nutrition consent withdrawn | R 60, `neutral`; profile and food log retained (3 days −640 vs 2,650), no current grant to the version in force | `hold` | 10.0–14.0 | | (`fuel` `null`; `setup.missing` `consent`) | medium (m/m/–) | `sleep_window` |
| E17b policy rollover, yesterday's RED row kept | D − 1 was F5 under policy A (its row: `recover`, 6.0–10.0 at R 58, `neutral`, deficit paused, intake logged). Policy B is in force today and not yet accepted: the Nutrition check fails, nothing was withdrawn, so the row stays. Today R 60, `neutral` | `hold` | 10.0–14.0 | | (`fuel` `null`; `setup.missing` `consent`); `yesterday`: `strain_target` 9.8–13.8 (D331's range for D − 1, not the row's 6.0–10.0), `stance` `null`, `energy_kcal` and `energy_target_kcal` `null`, `effect` `[]` | medium (m/m/–) | `sleep_window` |

**F2 and the plan's reason.** `deficit_reason` `signals` needs Jonas's frozen plan to have an active deficit, i.e.
availability `GREEN` (D344: no deficit without it); with availability `UNKNOWN` (EA between the severe level and the
optimum, common at a sustained deficit) the plan's own `availability` comes first and the brief serves that.

**F2's fuel block** (the fixture gives no body, so one is assumed: 90 kg, fat-free mass 70 kg, base 3,150 kcal, a
20 % adjustment, so the deficit is the 500 kcal cap and the frozen `REST` plan is 2,650 kcal, equal to `ref`; pinned
against `periodization.Plan` at 2026-12-03 with the ceiling rule above). Loosened: 3,150 − 250 = **2,900 kcal**,
protein 2.6 × 70 = **182 g**, carbohydrate **398 g** (the room `(2,900 − 728 − 580) / 4`; `ZONE2_LOW`'s ceiling 405 g
does not bind), fat **64 g** (its floor, 20 % of 2,900); `deficit` `loosened`, `deficit_reason` `signals`,
`deficit_signals` [`load_above_usual`, `fuel_low`]. Yesterday as served, assumed the frozen 2,650 kcal at its
deficit with its `MODERATE` target class (10.6–14.6): 2,650 / 182 / 348 / 59, so `delta` +250 kcal, protein 0,
carbohydrate +50 g, fat +5 g (from the served integers), reason `deficit_loosened`; `yesterday.effect`
`target_lowered`, `deficit_loosened`. On `REST`'s ceiling alone the same 2,900 kcal would be 315 g and 101 g of fat:
the target's class turns the extra energy into carbohydrate.

### What A3 implements (plan side)

1. The signal count `n` (`load_above_usual`, `recovery_low`, `fuel_low`) and the deficit decision's table, in its
   order: the plan's own reasons, then `avail` `RED` (`availability`), then `signals`.
2. The loosened (maintenance − deficit / 2) and paused (maintenance) variants beside the frozen plan, D332's
   pattern: `nutrition.daily_energy_states.plan` stays rule-independent, the variant is chosen at read time, and
   `GET /v1/coaching/daily-briefing` serves the same variant as the brief.
3. The class from target as a carbohydrate ceiling within the variant's energy (the formula above): no training
   floor, no energy raise, no `macro_floors`, for every goal.
4. The new values: `fuel.deficit` `loosened`, `deficit_reason` `signals`, `fuel.deficit_signals`,
   `deficit_loosened` in `delta.reason` and `yesterday.effect`; the first draft's `deficit_reason` `fuel_low` and
   `delta.reason` `fuel_low` are not produced.
5. The **coaching** version moves; the scoring `ModelVersion` does not, and no stored score moves.
6. The N2R budget and the evaluation's adherence keep reading the rule-independent plan (no N2R version, no
   rescore). Tests: vectors (a)–(d) and F2's block above, protein equal across every variant of a day.

## Model version

`internal/scoring/version.go` names the model, `ModelVersion = "2026.12.5"`
(year.month.n). Scoring writes it on every `daily_scores` row and every workout it puts
a load on (`model_version`, migration 0018); rows scored before 2026-10-20 have `null`
until they are rescored. `GET /v1/model` serves it with the changelog
(`internal/scoring/changelog.json`, embedded; newest first, English and German, the
trend metrics it moves), so the app can say why a number changed (D80).

**The bump rule:** any change that moves a stored number (a formula, a constant, a
source or de-duplication rule, a new input) bumps the version in the same commit,
with a changelog entry whose `affects` lists the metrics it moves, and the commit
message says why. A refactor that keeps every number does not. After the deploy:

Rescore 455 days for every account (OPERATIONS.md → Rescoring → Every account on GCP): `ryftage.RescoreDays`, the
52 retained RYFT Age weeks and their 91-day windows (D339); the job runs the engine in chunks of at most 400.
See [RYFT Age → Model version and rescore](RYFT_AGE.md#12-model-version-and-rescore) for the D339 rollout order.

`TestChangelog` fails when the newest entry is not `ModelVersion`; `Changelog()`
refuses entries out of order, an unknown metric, an unsorted or a missing `affects` (`[]` is a version that moves
stored numbers but no trend metric).

**Golden files** (`internal/scoring/testdata/golden`, `golden_test.go`, generator in `golden_gen_test.go`, diff and
guard in `golden_diff_test.go`, D149): six synthetic users × 30 days (2026-10-05 .. 2026-11-03, across both autumn
DST changes; Apple Watch + iPhone with a depleted day, Garmin without HRV and a cross-source pair at 23:58/00:01,
Watch + Garmin overlapping with a 17-hour hike, naps, split nights and a run across midnight, strength sessions with
an import, a strap duplicate, a watch workout that arrives late and one re-sent late, a tracker without resting HR), fixed seed, no
wall clock, scored through the real Engine in two phases (the late records after the first scoring), with checks
that a second `ComputeRange` moves nothing, that the last ten days scored newest first give the same, and that no
user's scoring wrote another's rows.
Everything scoring writes is pinned as canonical JSON (sorted keys, numbers rounded to 1e-6, ids as readable
labels): every `daily_scores` column but `user_id` and `computed_at`, the `workouts` (load, zones, `duplicate_of`,
the attached session, the ones created for sessions), the `sessions` (load, `workout_id`) and what each sync's
`ApplySync` returned (the fold's days and removed copies). Records go in through the store calls ingest makes after
its checks (upserts, then `ApplySync` with the request's same-source fold) and sessions through
`train.CheckSession`/`SaveSession`/`CompleteSession` and `ImportSession` (in `train.ImportOrder`, as the api does;
the order only moves `personal_records`, which are not pinned, so the files do not prove it); the ingest handler's
`validate`, `screen` and touched days live in `cmd/ingest` (`screen`'s 400-day window reads the wall clock), so the
golden run starts after them. `go test ./internal/scoring/... -run Golden` (with `RYFT_TEST_POSTGRES_URL`;
in CI it never skips) prints the changed fields grouped by field; a refactor must pass it unchanged. A model change
bumps the version first, then `make golden-update` regenerates and the reviewed diff goes into the PR. Without a
bump the update only takes users whose generator inputs changed (their digest in the manifest), and
`GOLDEN_MODE=additive` only new fields and rows; every update starts from the committed manifest, and the first set
needs `GOLDEN_MODE=init`. `TestGoldenManifest` (no database) fails when `ModelVersion` moved without a
regeneration or a digest in the manifest is not what the generator and the files give now, and
`scripts/golden_guard.sh <base>` fails a PR whose golden user file changed while `ModelVersion`, that user's input
digest and the field digest did not (CI runs it: the `golden-guard` job).

| Version | Date | What moved | Decisions |
| --- | --- | --- | --- |
| 2026.12.3 | 2026-12-02 | Time in bed alone gives estimated Sleep. Recovery and Readiness use the available measured signals. Today uses the wearable-night rule for its strain target. Baselines and Sleep history follow calendar dates. Each overnight signal uses one source, from its readings above 0. RYFT Age admits day inputs from this model on (`ryftage.FirstZoneModel`: the resting-HR fallback behind the zone minutes moved), so a stored week waits until its whole window is rescored. The rescore resets a learned sleep base the measured nights cannot confirm before it scores the range. Strain and Fitness workout loads use the profile sex only under a policy version that names sex for strain (`model.NamesSexInStrain`, empty today), else the midpoint, so every account moves to the midpoint for now (S1: men 14.4 → 14.9, women 14.4 → 14.9); once sex counts, a sex change moves stored days only after a recompute or rescore. Rescore 455 days after the deploy. | D340, D341, D342, D343 |
| 2026.12.2 | 2026-12-02 | Latest positive resting HR, one highest-BPM reading per timestamp after source selection, no measured minutes from zero-only heart rate, and union-based ranking of in-bed-only sources. Rescore chunks walk civil dates and scoring resolves each date's local bounds. Sleep and nap cutoffs are the civil date's local clock times (a skipped time is the transition, a repeated one its first occurrence), so consecutive days' windows tile across DST (RFT-186 F2); this moves `sleep`, nap credit and sleep need (and the Sleep and Recovery that follow) only on days with a local clock change. Workout `trimp` is unchanged (RFT-186 F3's split was reverted, D351 item 3). The input-admission floor stays at 2026.12.1. Rescore 455 days after the deploy (RYFT Age stays on meanwhile: 2026.12.1 days are admitted). | D351 |
| 2026.12.1 | 2026-12-02 | Heart-zone keys are absent without heart rate (a 0 reading or a 0 average is missing, not measured; two samples at one instant do not hide a workout's average), and overlapping average-only workouts and sampled time count once. RYFT Age's heart-zone average leaves out days without heart rate; steps and sleep still use them. RYFT Age uses each day’s own resting heart rate and, for in-bed-only nights, the union of the time-in-bed records (`details.sleep_in_bed_union_min`: overlapping records count once; the sleep columns keep the sum). Details record both kinds of provenance. The two day keys and RYFT Age’s resting HR and device sleep inputs require this model or later. Rescore 455 days before enabling RYFT Age; a stored RYFT Age week is kept as stored until its window is rescored. `affects`: `[]`. | D339 |
| 2026.11.3 | 2026-11-30 | Heart-zone minutes per day: `details.heart_zone_minutes` and `details.hr_minutes_awake` (see Heart-zone minutes per day), written only under a consent that names RYFT Age (`model.NamesRyftAge`, empty until 2026-12-01, D337) and for `year(day) − birth_year ≥ 19`. No stored score or trend metric moves; the golden files change only in `model_version` (no golden consent names RYFT Age). Rescore: the routine one after the deploy (moves `model_version`, fills no key); the one that fills the keys runs once 2026-12-01 is in force (every consenting account, 400 days; OPERATIONS → Rescoring). `affects`: `[]`. | D334, D336 |
| 2026.11.2 | 2026-11-27 | Active time. Scoring persists the union of visible workout time and time in heart-rate zones as `daily_scores.active_min`. The sample-based tiles are computed on read. `affects`: `[]`. | D311 |
| 2026.11.1 | 2026-11-27 | Recovery without a watch: the check-in estimate (`scoring.CheckinScore`, stored on `recovery_checkins` with its version) and the session-RPE coaching load (`energy.RatedWorkout`); see Check-in recovery. No `daily_scores`, workout or session value moves: the golden files change only in `model_version`. `affects`: `[]`. | D292, D293, D294, D298 |
| 2026.10.3 | 2026-10-31 | Workouts: one activity, one workout. Same-source copies (same activity, both ends within 120 s, overlap ≥ 50 % of the shorter) are folded to the last upload by ingest; cross-source recordings (same activity or either `other`, overlap ≥ 80 % of the shorter) are shown once, primary by specific activity, own heart rate, length, id. Moves `details.workouts`, which workout carries a session's muscular load (that workout's `strain`, `session_id`, `muscular_load`; `sessions.workout_id`) and the new `workouts.duplicate_of`. `affects`: `[]`, no trend metric (day strain counts the muscular load once whichever workout carries it). | D146, D147 |
| 2026.10.2 | 2026-10-26 | Strength: the e1RM reference is the best of the 90 days before a session's end, its own sets always included; the history ends at the session's last set when that is after `ended_at`; assisted bodyweight sets count with the support taken off and hold no record; `pct_1rm` targets use the same 90-day e1RM. `affects`: `strain` and `volume_kg` directly; `sleep`, `sleep_quality`, `recovery` and `readiness` through the next night's need (3 min per strain point) and the readiness penalty. | D134, D135, D138 |
| 2026.10.1 | 2026-10-20 | The model at the start of the beta. | D80 |

**2026.11.1, before and after.** The new functions have no caller in the scoring engine: `CheckinScore` runs on the
api's check-in write, and `energy`/`periodization` feed only the coaching briefing (store), which is computed on read.
`energy.Workout` keeps its numbers (the sex constants moved into one helper, unchanged; an unrated workout has the
same load), and the HRV readiness path and its plans are unchanged (`plan_test.go`, `checkin_test.go`). So before =
after for every stored daily number, workout and session; what moves is the `model_version` label on rows scored
again, and the coaching load of accounts with a rated workout without heart rate (none before the feature: the
rating is new). **Rescore:** not needed for any number; the 15-minute pass relabels today and yesterday, and a full
rescore (`OPERATIONS.md` → Rescoring) only relabels older rows. Stored check-ins carry the version they were scored
with; a later model rescores them on the next recompute (the outline's Rescoring row).

**2026.10.3, before and after.** Only users with several recordings of one activity are affected: a source that
re-wrote workouts without the app sending deletions (the reporter: 6 copies on 2026-10-20), or two sources recording
one workout. For them a day's `details.workouts` drops by the copies and hidden duplicates, and a session's load moves
to the kept or visible workout; no score, baseline or trend metric moves (the engine test asserts day strain and the
primary's strain unchanged). `scripts/synth.py` writes at most one workout a day from one source (90 days: 45
workouts; `--demo`: 39, all one source), so both rules find nothing there: 0 folds, 0 hidden, before = after.
Production was not read. `changelog.json` carries an empty `affects` for the first time; `Changelog()` now accepts
`[]` (never a missing key: the app decodes `[String]`). The data-quality bump for night coverage and the floors
follows as its own version; **rescore** once after the last of the two deploys (`OPERATIONS.md` → Rescoring; 400 days,
every user with consent). Until then a day shows the new count and attachment once it is scored again (a sync, a
deletion or a fold queues it; the 15-minute pass re-scores today and yesterday).

**2026.10.2, before and after.** The new rules differ from 2026.10.1 only for: a set with
`assist_kg` above 0 (the column is new with the import, migration 0028: no stored set had
one); a session with a set of the same exercise more than 90 days before its end and a
higher e1RM there than in the window; and a session with a completed set stamped after its
`ended_at`. `scripts/synth.py` generates no strength sessions, and the changed functions
read nothing but sessions and their sets, so a synthetic run cannot differ (not re-run for
this change). The calibration tables
above are the before/after of each rule; the three anchors (11.0, 8.0, 5.1) and every
2026.10.1 test pass unchanged. Production was not read for this change. **Rescore** after the
deploy (`OPERATIONS.md` → Rescoring; 400 days, every user with consent), so every stored row
carries 2026.10.2 and the app does not show two models side by side; until then only rows
scored again (today and yesterday by the 15-minute pass, imported and dependent days) carry
it.

**Numbers of past days can change without a new version.** A day's baselines (the
last 30 calendar days), sleep debt and need, consistency and yesterday's strain come from
the stored days before it. When late data changes one of those on a stored day,
scoring re-scores stored days within the next 30 calendar days with the same model, oldest first, never past
today (a retried event, or a dead letter replayed with `scripts/dlq.sh`, does so even
when its own day is already up to date); the
15-minute pass re-scores days whose `baseline_days` (or one of its two counts) is
behind their history or whose baseline is missing although the history has the nights. `model_version` stays; a
re-score never sends a push (D70). A late sample moves later recoveries by 0–2 points;
a day first scored without its history moves by a median of 9 (p90 21) and leaves
`calibrating`.

## Consent

Scoring computes nothing for a user without a current consent to health-data
processing (D78): a day or a range returns `ErrNoConsent` (counted as
`ryft_days_scored_total{result="no_consent"}`, the event acknowledged, not retried);
the 15-minute pass and `scoring rescore` / `learn-baselines` skip the user. Their
stored scores stay readable until they delete the account.

## Overnight signal sources and rescoring

Resting heart rate uses the latest positive reading of the day or its carry from the previous day (D351).
SDNN, respiratory rate and SpO₂ each pick one source as described under Several sources. A second device
leaves the mean alone when the selected sleep source supplies that signal.

Changing these rules changes stored scores, so it bumps the model version (above).
After a deploy, rescore history (`OPERATIONS.md` → Rescoring): `scoring rescore` for every user
with consent, as a one-off Cloud Run job (D337), or `POST /v1/recompute` per account.
