# RFT-141 · T2: the science decisions (D333, D334, D335)

2026-11-30 · scoring-scientist · reference: `docs/work/2026-11-18-ryft-age/science-and-data.md` (below "the science
file", sections §1–§8) · decisions of 18 November: `docs/work/2026-11-18-ryft-age/plan.md`.

These are the texts for `docs/DECISIONS.md` (the lead copies them; this run does not edit it). Every constant
here is either the paper's (via the science file) or a RYFT data rule with its basis written next to it. The
formula and its constants are not touched (the user's decision of 18 November).

**The paper.** One read of `docs/research/2611.08568v1.pdf` was tried in this run and **refused** (no permission
for a path outside the worktree). Every number below therefore comes from the science file, not from the PDF.
**The check against Methods 4.1.1–4.1.5 and Supplementary Table 1 is still open.**

**Recomputation.** Running a script needed an approval this headless run cannot get, so every vector of §7 was
recomputed by hand from the natural logarithms to six places (`ln 1.08 = 0.076961`, `ln 1.33 = 0.285179`,
`ln 0.88 = −0.127833`, `ln 1.20 = 0.182322`, `ln 1.34 = 0.292670`, `ln 0.76 = −0.274437`, `ln 0.71 = −0.342490`,
`ln 0.68 = −0.385662`, `ln 1.16 = 0.148420`, `ln 1.52 = 0.418710`, `ln 2.11 = 0.746688`). **All §7 vectors agree
within ±0.005.** Three sit within 0.0006 of a rounding edge (best case −3.29050, female VO₂max −0.82150, male 45
VO₂max −1.04050): the table test must compare with the tolerance, never with a rounded string.

---

## D333 — RYFT Age, model v1: the published formula as pure functions, the window and what is left out (2026-11-30)

- **Context:** RFT-141. The user fixed the formula on 18 November: the paper's four core inputs, VO₂max and sleep
  regularity when available, the paper's weights, no input of RYFT's own. What remained open was how RYFT's stored
  days become the formula's inputs.
- **Decision: the mapping.** One pure function per input in `internal/scoring` (a sibling file `ryft_age.go`), each
  returning `ln R` (the published ratio's logarithm) so the years are `10 · w · ln R` and the table tests read like
  §3; the delta is their sum and the age `max(18, calendar_age + delta)`:

  | Function | Input | `ln R` | `w` |
  |---|---|---|---|
  | `AgeRHR(bpm)` | mean resting HR | 0 to 60; 60–70: `(r−60)/10 · ln 1.08`; above 70: `ln 1.08 + (r−70)/20 · (ln 1.33 − ln 1.08)`, no cap | 0.7066 |
  | `AgeSteps(steps)` | mean steps a day | `(min(s, 9000) − 8000)/1000 · ln 0.88`, no floor | 0.4773 |
  | `AgeSleep(hours)` | mean main-night sleep | below 6: `(6 − h) · ln 1.20`; above 9: `(h − 9) · ln 1.34`; else 0 | 0.8790 |
  | `AgeZone(minPerWeek)` | heart-zone minutes a week | linear between (115, 0), (245, ln 0.76), (418, ln 0.71), (500, ln 0.68); 0 below 115, flat from 500 | 0.6950 |
  | `AgeVO2(measured, age, female, kg)` | latest VO₂max | `(m − e)/3.5 · ln 0.88`, `e = 79.9 − 0.39·age − 13.7·female − 0.127·kg·2.2046226`, no cap | 1.0 |
  | `AgeRegularity(sdMin)` | SD of the sleep midpoint | linear between (30, 0), (60, ln 1.16), (90, ln 1.52), (120, ln 2.11); 0 to 30, capped at 120 | 1.0 |

  `delta` is the sum of the counted components, unrounded. A missing input contributes **0 years** with the
  published weights unchanged (no renormalisation; §5 names the bias) and is reported `missing`.
- **Left out, and why.**
  - **Insulin resistance** (the paper's third optional input): it needs the paper's prediction model from blood
    markers, which RYFT neither has nor collects.
  - **Strength:** no strength term in the paper's model; adding one would be RYFT's own weight (the user's decision:
    none).
  - **HRV:** not an input of the paper's model; and an HRV level is device- and person-relative (RYFT scores it only
    against the user's own baseline, log-space z), so it has no published per-unit ratio to plug in.
- **Decision: the window.** `E` (the window's end) is a finished local day: never today, whose steps and heart rate
  are still arriving. The window is **13 weeks = 91 days, E − 90 … E**, cut into **seven-day blocks counted back from
  E**: block k is `E − 7k − 6 … E − 7k`, k = 0 … 12. The weekly rows (D336) use E = the last day of an ISO week
  (Sunday in the account's timezone), so for stored rows the blocks are the calendar weeks Monday–Sunday. RYFT
  differs by one day from the science file's "90 days" on purpose: 13 whole blocks, so every week has the same
  seven days to become valid (a 90-day window would leave a 6-day block). The window length is a RYFT data rule,
  not a paper constant.
  - **Complete day:** `daily_scores.steps` is not null and above 0 (a step source arrived and counted something;
    a 0-step day is a phone left on a desk, not a day of data), **and** the day has a main night: a measured one
    (`details.sleep_start`/`sleep_end` and `sleep_actual_min > 0`) or, when it has none, the morning check-in stored
    for that wake day (`recovery_checkins.wake_date`, superseded or not). Heart rate is not required (18 November).
    A measured night wins over a check-in for the same day even when the night has no recovery: D291's "wearable
    night" (which needs a recovery) decides the recovery tier; here only the night's length and timing matter, and
    asleep time is the better measure of both.
  - **Valid week:** a block with **≥ 2 complete days** (the paper's rule via §4).
  - **Status:** **full** with ≥ 5 valid weeks (the paper's five weeks), **preliminary** with 2–4 (RYFT, 18 November),
    **locked** with 0–1, carrying the progress: `valid_weeks` and the weeks still needed (2 for preliminary, 5 for
    full). Also locked: no `birth_year`. **Unavailable** (nothing computed, nothing stored, §8): calendar age < 18.
  - **Counted days:** the complete days that lie in valid weeks. Every mean runs over the counted days only, so all
    components describe the same days and the bootstrap (D335) resamples one unit. A complete day alone in its block
    is not counted (the paper's weekly rule; one day is not a week).
  - **Calendar age** = year(E) − `birth_year`. At most one year high (§5); E's year, so the first week of January
    moves it.
- **Decision: each input from the counted days.**
  - **Resting HR:** mean of `daily_scores.rhr` over the counted days that have one; **missing** with fewer than 4
    (the fewest counted days a shown age can have: 2 valid weeks × 2 days).
  - **Steps:** mean of `daily_scores.steps` (every counted day has steps).
  - **Sleep:** mean hours of the counted days' nights: a measured night's `sleep_actual_min` (asleep), a check-in's
    `sleep_duration_min` (time in bed as reported).
  - **Heart-zone minutes a week:** 7 × the mean of `details.heart_zone_minutes` (D334) over the counted days that
    hold the key in a row of model ≥ 2026.11.3; **missing** with fewer than 4 such days. A day of an older model is
    not a day with 0 minutes.
  - **VO₂max:** the latest plausible reading (10–100 ml/kg/min, the fitness tile's bounds) whose start lies in the
    window; ties at one start time take the larger value (as the tile). Needs `sex` `female` (1) or `male` (0) and
    `weight_kg`, both read only under the consent that names them (D306, D315). `unspecified`, `null`, no weight or
    no reading: **missing**. No value is guessed for `unspecified`: that would be an input of RYFT's own.
  - **Sleep regularity:** each counted night's midpoint, `SleepMidpointMin(start, end, offset)` (measured night: the
    zone's offset at the midpoint; check-in: `tz_offset_sec`), moved onto a noon-to-noon axis, `a = (m + 720) mod
    1440`, so 23:50 and 00:10 are 20 minutes apart (`SleepMidpointMin` itself counts from midnight; the science file's
    "noon-to-noon" needs this shift). The sample SD (n − 1) of `a` over the counted nights, then capped at 120 by the
    formula. **Missing** with fewer than **7 nights**: the source (MESA) measured regularity over one week of
    actigraphy, so fewer nights than one week is below its own basis. Edge: a sleeper whose midpoints straddle noon
    (night shifts) reads irregular; documented, not corrected.
- **Decision: quality and state per input.** `quality` ∈ `measured`, `estimated`, `missing`; `state` ∈ `ok`,
  `limited`, `missing` (only heart-zone minutes can be `limited`, D334).

  | Input | `measured` | `estimated` | `missing` |
  |---|---|---|---|
  | Resting HR | ≥ 4 counted days with a value | — | otherwise |
  | Steps | always (complete days need steps) | — | — |
  | Sleep | check-in nights < 25 % of the counted nights | check-in nights ≥ 25 % | — (complete days need a night) |
  | Heart-zone minutes | ≥ 4 counted days with the key, and some heart rate or a counted workout (D334) | — | otherwise |
  | VO₂max | a reading, sex `female`/`male`, a weight | — | otherwise |
  | Regularity | ≥ 7 nights, check-in nights < 25 % | ≥ 7 nights, check-in nights ≥ 25 % | < 7 nights |

  **Basis of 25 %:** a check-in is time in bed, about 1 h more than time asleep at a typical 85–90 % sleep efficiency
  over 8 h. A quarter of the nights moves the mean by at most ~15 min; that costs nothing inside 6–9 h and at most
  0.4 years below 6 h (`0.25 h · ln 1.20 · 8.79`) or 0.64 above 9 h. From a quarter on, the label says so.
- **Pins** (`ryft_age_test.go`): every §7 vector, ±0.005; and the window:

  | Case (E = Sunday 2026-11-29, window 2026-08-31 … 2026-11-29) | Expect |
  |---|---|
  | 13 blocks × 2 complete days | full, 13 valid weeks, 26 counted days |
  | 5 valid weeks, the other 8 blocks with 1 complete day each | full; the 8 single days are not counted |
  | 4 valid weeks | preliminary |
  | 2 valid weeks (4 complete days) | preliminary, 4 counted days |
  | 1 valid week | locked, `valid_weeks` 1, needs 1 more for preliminary, 4 for full |
  | a day with 9,000 steps and heart rate but no night and no check-in | not complete |
  | a day with steps and a check-in only | complete; its sleep is the check-in's time in bed |
  | a day with a measured night and a check-in | complete; the measured night's asleep time |
  | a day with 0 steps and a night | not complete |
  | resting HR on 3 of 26 counted days | resting HR `missing`, 0 years |
  | `birth_year` 1990 | calendar age 36 |
  | `birth_year` 2009 / 2008 | `unavailable` / calendar age 18 |
  | `birth_year` 2009, E = 2027-01-03 | calendar age 18 (the year of E) |
  | 59 measured nights + 1 check-in / 46 + 14 / 45 + 15 | sleep `measured` / `measured` / `estimated` |
  | midpoints 23:50 and 00:10 on alternate nights, 14 nights | SD 10.4 min (n − 1: `sqrt(14·100/13)`), regularity 0 years |
  | 6 counted nights | regularity `missing` |
  | sex `unspecified`, a reading and a weight | VO₂max `missing`, 0 years |
- **Rejected:** calendar weeks for the live value too (a mid-week E then has a partial first block); means over all
  days that hold an input (components from different days, and a day without a night is often a day the watch was
  off); a guessed VO₂max term for `unspecified`; renormalising the weights over the inputs present (the weights were
  estimated for the four together; a renormalised set is a weight of RYFT's own).

## D334 — Heart-zone minutes per day: the integration, the coverage key, `limited`, model 2026.11.3 (2026-11-30)

- **Context:** the formula needs minutes a week at a moderate or vigorous effort by Fitbit's rule (§5: a minute at
  40–59 % of heart-rate reserve counts 1, at ≥ 60 % counts 2). RYFT stores `zone_minutes` (five zones from 50 %), so
  the 40–49 % band is not in any stored number: the value must be computed when a day is scored, and the history
  needs a rescore.
- **Decision: the daily value.** In the day's strain step, from **the same points Strain integrates** (the local
  day's heart rate after `DedupSources`, sorted) with **the same `rhr` and `maxHR`** (`strainRHR`: the day's resting
  HR, else the baseline mean, else 60):
  1. Each interval is `strainInterval`'s: from a point to the next, **capped at 5 minutes** (`maxSampleGap`), at the
     point's reserve `clamp((bpm − rhr)/(maxHR − rhr), 0, 1)`. Weight **1** for `0.40 ≤ hrr < 0.60`, **2** for
     `hrr ≥ 0.60`, else 0. The day's last point credits nothing (no next point in the day), exactly as for
     `zone_minutes`. `maxHR ≤ rhr`: the curve credits 0.
  2. **Average-only workouts** (`LoadFromAverage`'s case) count: a **visible** workout (not a hidden duplicate,
     `d.dups`) with `avg_hr`, **not covered** by the day's curve (fewer than two of the day's de-duplicated samples
     in `[Start, WorkoutWindowEnd)`, the `HRCoveredWorkouts` test), overlapping the local day: this date's and the
     earlier dates' visible workouts that run past midnight (the active-time lookback, 48 h, D311). It contributes
     its duration **clipped to the day** at the weight of its average's reserve (same `rhr`/`maxHR`). Where two such
     workouts overlap, the time counts once at the higher weight. A curve interval whose point lies inside a counted
     average-only workout's window is not added (the average replaces it; there is at most one such point, since two
     would make the workout covered). Basis: the 18 November hint "recorded workouts count in full"; a logged run
     with an average heart rate is real effort, and the formula's input can only earn years.
  3. A workout with neither samples nor `avg_hr` (a logged strength session, a rating): 0. RPE never counts
     (D293 stands).
  4. **Rounding:** the sum in fractional minutes, rounded once to a whole number, half away from zero
     (`math.Round`, as `active_min`).
  - **Across midnight:** each date integrates its own samples, so a sampled run loses the one interval that spans
    midnight (≤ 5 min), as `zone_minutes` does today; an average-only run is clipped and counts on both dates (as
    `active_min`).
- **Decision: the keys.** Two integers in `daily_scores.details`, always present from model 2026.11.3 on (0 is a
  value; an absent key means "older model"): **`heart_zone_minutes`** (next to `zone_minutes`, which keeps its five
  zones unchanged; lead, 2026-11-30: a neutral key, because the brand rule keeps another maker's feature name out of
  code and the API as well as copy) and
  **`hr_minutes_awake`**: the heart-rate minutes (the same intervals, unweighted, every reserve) whose point lies
  **outside the day's main night** `[sleep_start, sleep_end)`; without a measured night, all of them. `hr_minutes`
  cannot do this job: it includes the night, so a watch worn only in bed reads 420+ minutes. The evening part of the
  next night counts as awake (that night belongs to the next date), at most the time between bedtime and midnight.
  User-facing name: **"heart-zone minutes"** ("Herzzonen-Minuten"), RYFT's own words; the brand rule forbids the
  source's feature name in copy.
- **Decision: `limited`.** A counted day is **heart-rate covered** when `hr_minutes_awake ≥ 300`. Heart-zone minutes
  are **`limited`** when **fewer than half** of the counted days with the key are covered (`2 · covered <
  counted`), and **`missing`** when the window has fewer than 4 counted days with the key, or when every one of them
  has `hr_minutes = 0` and `heart_zone_minutes = 0` (no heart rate and no counted workout: nothing could be
  measured). Otherwise `ok`. A `limited` component still counts its measured minutes (it can only earn years, so it
  never hides the age; 18 November).
  - **Basis of 300 min (5 h):** a RYFT heuristic between the two cases it must separate. A watch worn only in bed
    leaves at most the evening before bedtime awake (≈ 60 min in the pin below, rarely above 120); a watch worn all
    day credits `16 h × 60 × 5/c` minutes at a background cadence of c minutes (the 5-minute cap), i.e. 960 at c ≤ 5
    and 480 even at a sparse c = 10. 300 sits 2.5 × above the first and 1.6 × below the second, and leaves room for a
    two-hour charging break (420 at c = 10). Production was not read (headless); the threshold is checked on the
    user's own two weeks before testers (plan step 5), and moving it moves only a label, never a stored number.
  - **Basis of "half":** below half of the days covered, more than half of the window's daytime effort can be
    unseen, so the weekly number may be under half of the true one; at or above half the label would mostly be
    noise.
- **Decision: the version.** **`ModelVersion = "2026.11.3"`**, `affects: []` (no stored score or trend metric moves;
  two new `details` keys). A reader of the keys accepts rows of model ≥ 2026.11.3 only (`ModelAtLeast`, as
  `ActiveMinModel`); `details` is replaced whole on every upsert, so an older image's rescore drops the keys. Golden
  files change in `details` and `model_version` only: bump, then `make golden-update`, reviewed diff in PR A. The
  storage gate (stored like `zone_minutes`, or under a consent like `active_min`, D311) is T1/D336's; the science
  needs only that a day without the grant has **no key**, never a 0.
  - **changelog.json** (date = PR A's merge day, ≥ 2026-11-27):
    - `summary_en`: "Heart-zone minutes. Each day now records your heart-zone minutes: a minute with your heart rate
      at 40 to 59 % of your heart-rate reserve counts once, a minute at 60 % or more counts twice, with the same
      resting and maximum heart rate as strain. A workout recorded with only an average heart rate counts at that
      average for its whole length. The day also records how many minutes of heart rate it has outside your main
      sleep, so a watch worn little during the day can be told apart from a quiet day. No existing score changes."
    - `summary_de`: "Herzzonen-Minuten. Jeder Tag hält jetzt deine Herzzonen-Minuten fest: Eine Minute mit
      Herzfrequenz bei 40 bis 59 % deiner Herzfrequenzreserve zählt einfach, eine Minute bei 60 % oder mehr doppelt,
      mit derselben Ruhe- und Maximalherzfrequenz wie bei der Belastung. Ein Training, für das nur eine
      durchschnittliche Herzfrequenz vorliegt, zählt mit diesem Durchschnitt über seine ganze Dauer. Außerdem hält
      der Tag fest, wie viele Minuten Herzfrequenz außerhalb deines Hauptschlafs vorliegen, damit eine tagsüber
      wenig getragene Uhr von einem ruhigen Tag unterschieden werden kann. Kein bestehender Score ändert sich."
    - `affects`: `[]`.
  - **Rescore after PR A's deploy** (SCORING.md → Model version; OPERATIONS.md → Rescoring), every account with
    consent, 400 days, per account with its own token:

    ```bash
    curl -fsS -X POST https://api.ryftlab.de/v1/recompute -H "Authorization: Bearer $ACCESS_TOKEN" \
      -H 'Content-Type: application/json' \
      -d "{\"from\":\"$(date -v-399d +%F 2>/dev/null || date -d '-399 days' +%F)\",\"to\":\"$(date +%F)\"}"
    ```

    Locally: `RESCORE_LOCAL=1 scripts/rescore_all.sh 400`. The age needs 91 days for its current value; 400 also
    fills the weekly history. Until an account is rescored, its older days have no key and the component reads
    `missing` (never 0 minutes).
- **Pins** (`rhr` 60, `maxHR` 190, reserve 130; one sample a minute unless stated):

  | Case | `heart_zone_minutes` | `hr_minutes_awake` |
  |---|---|---|
  | 61 samples, 60 min at 118.5 bpm (45 %) | 60 | 60 |
  | the same at 131.5 bpm (55 %) | 60 | 60 |
  | the same at 144.5 bpm (65 %) | 120 | 60 |
  | 30 min at 118.5 then 30 min at 144.5 (61 samples) | 90 | 60 |
  | boundaries: 112 bpm (exactly 40 %) / 138 bpm (exactly 60 %) / 111 bpm (39.2 %), one minute each | 1 / 2 / 0 | |
  | two samples 30 s apart, the first at 45 % / 20 s apart | 1 (0.5 rounds up) / 0 | |
  | samples at 12:00 (65 %) and 12:12: the gap capped at 5 min | 10 | 5 |
  | `maxHR` ≤ `rhr` | 0 | (minutes still counted) |
  | **sparse day:** night 23:00–07:00 without samples; a sample every 15 min 07:00–22:00 (61) at 86 bpm (20 %), those at 12:00 and 12:15 at 118.5 | 10 | 300 (covered: the boundary) |
  | the same from 07:15 (60 samples) | 10 | 295 (not covered) |
  | **night-only watch:** night 23:00–07:00, a sample every 5 min 00:00–07:00 and 23:00–23:55 at 60 bpm | 0 | 60 (`hr_minutes` 480; not covered) |
  | **run across midnight, sampled:** a sample a minute 23:20:00–00:40:00 at 151 bpm (70 %), nothing else | D: 78, D+1: 80 (the 23:59→00:00 interval is lost, as in `zone_minutes`) | D: 39, D+1: 40 |
  | **run across midnight, average only:** 23:20–00:40, `avg_hr` 144.5, no samples | D: 80, D+1: 80 | 0 |
  | average-only 10:00–10:30 at 125 bpm (50 %), one sample at 10:10 (151) and one at 11:00 | 30 (the 10:10 interval replaced) | 5 |
  | the same workout with only a sample each minute 10:00–10:30 at 151 (31 samples: covered) | 60 (the curve; the average ignored) | 30 |
  | an average-only workout hidden as a duplicate | 0 from it | |
  | window: 40 counted days, 20 covered / 19 covered | `ok` / `limited` | |
  | window: 60 counted days, `hr_minutes` 0 and 0 minutes on all | `missing`, 0 years | |
  | window: 60 counted days, the key on 3 (before the rescore) | `missing` | |
- **Rejected:** deriving the value from `zone_minutes` (no 40–49 % band); a fixed daytime clock window such as
  08:00–20:00 (misses early and late training, and a different wake time is not less wear); D291's "8 distinct
  hours" day-watch rule (a watch worn only in bed covers hours 23–06, eight hours); hiding or locking the age on thin
  coverage (decided 18 November).

## D335 — RYFT Age: confidence, the interval, the trend and the what-if (2026-11-30)

- **Confidence** (words, never a percentage; §6's proposal, made exact). One **point** for each core input (resting
  HR, steps, sleep, heart-zone minutes) whose quality is `estimated` or `missing` or whose state is `limited`, and one
  for a `preliminary` status. **0 points → `high`, 1 → `medium`, ≥ 2 → `low`**; `locked` and `unavailable` have
  none (`null`). VO₂max and regularity never add a point. The proposal left "preliminary and one input limited"
  open; counting both makes it `low` (two independent reasons for doubt).

  | Status | Resting HR | Sleep | Heart-zone minutes | Optional inputs | Confidence |
  |---|---|---|---|---|---|
  | full | measured | measured | ok | both present | high |
  | full | measured | measured | ok | both missing | high |
  | full | measured | measured | limited | — | medium |
  | full | measured | estimated | ok | — | medium |
  | full | missing | measured | ok | — | medium |
  | full | measured | measured | missing | — | medium |
  | preliminary | measured | measured | ok | — | medium |
  | full | missing | measured | limited | — | low |
  | full | measured | estimated | limited | — | low |
  | preliminary | measured | measured | limited | — | low |
  | full | missing | estimated | missing | — | low |
  | locked / unavailable | — | — | — | — | `null` |

- **The interval:** a **90 % percentile bootstrap over the counted days**, `B = 1000` (`behavior.Resamples`).
  - Order fixed so a test can pin it: the counted days sorted by date ascending; generator xorshift64* as
    `behavior.Effect`, seeded with **FNV-64a over the account id's 16 bytes, the bytes `ryft-age` and E as
    `YYYY-MM-DD`**, `| 1`: the same account and week give the same range; the next week has its own seed.
  - Each resample draws n = (counted days) indexes with replacement (`below(n)`, n draws in sequence) and recomputes
    **every day-mean** (steps, sleep, resting HR over the drawn days that have one, heart-zone minutes over the drawn
    days with the key) and the **regularity SD** over the drawn nights (repeats included, n − 1), then the delta.
  - What an input is and its state are decided once on the full data: a resample never adds or drops an input. A
    counted input that a resample happens to draw no day for (resting HR on few days) takes its point value in that
    resample. VO₂max is one reading, not a mean: constant across resamples.
  - The range is `sorted[50]` and `sorted[949]` (`B·5/100`, `B·95/100 − 1`, as `behavior.Effect`), widened to contain
    the point (a plateau can leave the point at the edge of the resampled spread), then `max(18, calendar_age + ·)`.
    A preliminary age gets its wider range from its fewer days; no extra widening.
- **Rounding and the sum.** Internally unrounded. The age, the delta, both bounds and the trend are rounded to 0.1
  year (half away from zero). The components are shown in tenths that **sum exactly to the rounded delta**: each
  floored to a tenth, then the missing tenths go to the largest remainders (ties in the order resting HR, steps,
  sleep, heart-zone minutes, VO₂max, regularity). Worked example: steps −0.610, zone −2.388 → delta −3.0, shown
  steps −0.6, zone −2.4. §7 row 4: resting HR 0.435, steps 2.136, sleep 0.801 → delta 3.4, shown 0.4, 2.2, 0.8 (the
  one tenth goes to steps, remainder .36 against .35 and .01). With the floor of 18 the components still sum to the
  delta, and the response says the floor applied.
- **The trend:** `trend = delta(4 newest blocks) − delta(13 blocks)`, both unrounded, then rounded to 0.1;
  negative means the last four weeks are worth more years younger than the 13-week number. **None** while the age is
  preliminary, and none unless **≥ 3 of the 4 newest blocks are valid** (the 28-day window's own minimum: most of its
  weeks, so it is not a two-week mean). **Like with like:** an input counts in both deltas only when both windows
  have it (VO₂max: a reading inside the 28 days; regularity: ≥ 7 nights in them); otherwise it is left out of both.
  The short window uses the same counted-day rule on its 4 blocks. Pins: 13-block delta −1.20, 4-block −1.62 →
  −0.4; a VO₂max reading only 60 days back → left out of both; 2 of the 4 newest blocks valid → `null`.
- **The what-if:** a pure function of the counted days, over **steps, sleep and heart-zone minutes only**; never
  resting HR, VO₂max or regularity (not behaviours one sets a target for).
  - **The unit** per behaviour is the user's own **week-to-week spread**: the sample SD (n − 1) of the valid weeks'
    means (steps a day; hours of sleep; heart-zone minutes a week = 7 × the week's daily mean), with a **floor**:
    500 steps a day (half the formula's 1,000-step step; about five minutes of walking), 15 minutes of sleep (the
    resolution people set bedtimes to), 30 heart-zone minutes a week (one brisk 30-minute walk, or 15 vigorous
    minutes). `unit = max(SD, floor)`; an SD of zero gives the floor.
  - **The target:** `current + n · unit` (sleep below 6 h up, above 9 h down; inside 6–9 h no option), with **n the
    smallest whole number ≥ 1 whose target gains ≥ 0.1 years** (the screen's precision; this carries heart-zone
    minutes below 115 across the flat start), **capped at the plateau** (9,000 steps; 6.0 or 9.0 h; 500 min). The
    target is rounded before its gain is computed (steps to 100, sleep to 5 min, heart-zone minutes to 5 a week), so
    the shown target and the shown years match. Capped with a gain below 0.1 years, or already on the plateau: no
    option.
  - **Rank** by **gain per effort**, effort = `(target − current)/unit` (n, or less when capped); ties by gain, then
    steps, heart-zone minutes, sleep. At most three (one per behaviour). Each option: the behaviour, the current
    value, the target, the years it gains and the age it gives. The copy says the what-if is static (§5): more
    activity also lowers resting HR later, which it does not show.
  - Pins:

    | Case | Option |
    |---|---|
    | steps 6,000, weekly SD 800 | 6,800, n 1, gains 0.488 (0.8 · 0.127833 · 4.773) |
    | sleep 5.5 h, weekly SD 0.25 h | 5.75 h (345 min), n 1, gains 0.401 (0.25 · 0.182322 · 8.790) |
    | sleep 5.6 h, weekly SD 0.3 h | 5.9 h = 354 min rounds to 355 (5.917 h): gains 0.507, not 0.481 (the rounding rule) |
    | heart-zone 150/week, weekly SD 40 | 190, n 1, gains 0.587 (−0.5135 → −1.1004) |
    | steps 6,000/800, sleep 5.5/0.25, zone 150/40 together | ranked zone 0.587, steps 0.488, sleep 0.401 |
    | heart-zone 50, SD 10 (floor 30) | 80 and 110 gain 0, 140 gains 0.367 → n 3, per effort 0.122 |
    | steps 8,800, SD 900 | capped at 9,000, gains 0.122, effort 0.222, per effort 0.549 |
    | steps 8,900 | capped, gains 0.061 < 0.1: no option |
    | sleep 9.5 h, SD 0 (floor 15 min) | 9.25 h, gains 0.643 |
    | sleep 7.5 h | no option |
    | steps SD 0 | unit 500 |
- **Rejected:** a confidence percentage (false precision); renormalising the bootstrap per resample (an input that
  appears and vanishes inside one interval); a trend while preliminary (two windows that overlap almost entirely);
  population-based effort units (the user's own spread is the honest measure of what a week can move); a resting-HR
  option (not a behaviour; it follows activity with a lag the static model cannot show).
