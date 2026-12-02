# RYFT Age

The project doc for RYFT Age: what the number is, where every constant comes from, how RYFT computes it from the
user's days, and the vectors the code is pinned to. Decisions: D333 (the model and the window), D334 (heart-zone
minutes per day), D335 (confidence, interval, trend, what-if), D336 (storage, the gates, consent, erasure) and
D339 (daily input provenance and heart-zone integration, model 2026.12.1); their full texts with every pin are in `docs/DECISIONS.md` (the scientist's drafts are in
`docs/work/2026-11-30-ryft-age-platform/science-decisions.md`; where they differ, `DECISIONS.md` wins). The reference
this doc was written from is `docs/work/2026-11-18-ryft-age/science-and-data.md`.

> **Open: the check against the paper's PDF.** This doc was written from the reference file, which was checked
> against the PDF on 2026-11-30 by the head-architect. The scoring-scientist could not open the PDF
> (`docs/research/2611.08568v1.pdf` in the RYFT root, outside this repository) and has not compared Methods
> 4.1.1–4.1.5 and Supplementary Table 1 with the constants below. Where they differ, the paper wins.

## 1. What the number is, and what it is not

RYFT Age is the user's calendar age plus or minus the years that their habits and fitness are worth by a published
formula. Each year traces to one input the user can see and change: resting heart rate, steps, sleep, heart-zone
minutes, and, when available, cardio fitness and sleep regularity. It compares the user's habits with what is
typical, on a scale of years.

It is not a medical finding, not a measurement of the body, and not a forecast of anything. It makes no statement
about how long anyone lives. Its parameters are published, not RYFT's own, and were not fitted or tested on RYFT's
users: the honest name is **model v1, published parameters**. In every string, type, route and commit the feature is
called "RYFT Age". It exists only for adults: from the year the user turns 19 (section 5).

## 2. The source

Lee, Esmaeilpour et al., Google Research and UCLA, arXiv:2611.08568v1, 5 November 2026; a preprint, not yet peer
reviewed. The paper turns each input's published ratio into years with the effective-age method (Spiegelhalter,
2016): the ratio's logarithm divided by the yearly rise with age, 10 % (`G = 0.1`). The weights that keep four related
habits from being counted twice were estimated on 2,780 adults (WEAR-ME); the paper reports that the number follows
established clinical scores in a second cohort of 22,748 adults (All of Us). All of it is observational: the paper
itself says its associations are not effects of single habits. The paper's data come from Fitbit devices.

| Input | Study the paper takes the numbers from | What the formula uses |
|---|---|---|
| Resting heart rate | Zhang, Shen, Qi, *CMAJ* 2016 (meta-analysis) | against ≤ 60 bpm: 1.08 at 70 bpm, 1.33 at 90 bpm |
| Steps a day | Master et al., *Nature Medicine* 2022 (All of Us) | 0.88 per 1,000 steps around 8,000; nothing further above 9,000 |
| Sleep duration | Daghlas et al., *J Am Coll Cardiol* 2019 | 6–9 h reference; 1.20 per hour below 6, 1.34 per hour above 9 |
| Heart-zone minutes a week | Kany et al., *Circulation* 2024; Wei et al., *Eur Heart J* 2026 | against < 115: 0.76 at 245, 0.71 at 418, 0.68 from 500 |
| Cardio fitness (optional) | Mandsager et al., *JAMA Netw Open* 2018; expected value from the FRIEND registry equation | 0.88 per 3.5 ml/kg/min above the value expected for age, sex and weight |
| Sleep regularity (optional) | Huang, Mariani, Redline, *J Am Coll Cardiol* 2020 (MESA) | SD of the sleep midpoint against ≤ 30 min: 1.16 at 60, 1.52 at 90, 2.11 at 120 |

"Heart-zone minutes" is RYFT's name for the paper's weekly minutes at moderate or vigorous effort, counted by
Fitbit's rule: a minute at 40–59 % of heart-rate reserve counts 1, a minute at 60 % or more counts 2.

## 3. The formula (fixed: the user's decision of 2026-11-18)

```
delta_years = (1 / 0.1) · Σ w_i · ln(R_i)
age         = max(18, calendar_age + delta_years)
```

`R_i` is input i's published ratio at the user's value; `10 · w_i · ln R_i` is that input's years.

| Input | 0 years at | `ln R` | `w` |
|---|---|---|---|
| Resting HR `r` (bpm) | ≤ 60 | 60–70: `(r−60)/10 · ln 1.08`; above 70: `ln 1.08 + (r−70)/20 · (ln 1.33 − ln 1.08)`, no cap | 0.7066 |
| Steps a day `s` | 8,000 | `(min(s, 9000) − 8000)/1000 · ln 0.88`, no floor | 0.4773 |
| Sleep `h` (hours, main night) | 6.0–9.0 | below 6: `(6−h) · ln 1.20`; above 9: `(h−9) · ln 1.34` | 0.8790 |
| Heart-zone minutes a week | < 115 | linear between 115 → 0, 245 → `ln 0.76`, 418 → `ln 0.71`, 500 → `ln 0.68`; flat from 500 | 0.6950 |
| VO₂max (optional) | the expected value `79.9 − 0.39·age − 13.7·female − 0.127·weight_lb` | `(measured − expected)/3.5 · ln 0.88`, no cap | 1.0 |
| Sleep regularity (optional): SD of the midpoint in minutes, capped at 120 | ≤ 30 | linear between 30 → 0, 60 → `ln 1.16`, 90 → `ln 1.52`, 120 → `ln 2.11` | 1.0 |

`weight_lb = weight_kg × 2.2046226`; `female` is 1 for `female`, 0 for `male`.

What follows: the four core inputs can make someone at most 3.29 years younger (steps 0.61, heart-zone minutes
2.68); resting HR and sleep can only add years. Each 3.5 ml/kg/min above the expected VO₂max is worth 1.28 years.
Irregular sleep can add up to 7.47 years.

**Left out** (D333): the paper's third optional input, insulin resistance, needs the paper's prediction model from
blood markers, which RYFT does not have. No strength term and no HRV term: neither is in the paper's model, and any
weight for them would be RYFT's own.

## 4. The inputs, from the user's days

| Input | What RYFT uses (over the counted days, section 5) | Quality |
|---|---|---|
| Resting HR | mean of each day’s own `daily_scores.rhr` from model ≥ 2026.12.1. Carried values are excluded | `measured` with ≥ 4 own readings, else `missing` |
| Steps | mean of `daily_scores.steps` (de-duplicated across iPhone and watch) | `measured` |
| Sleep | mean of the main night. Use asleep minutes of a measured device night and time in bed of an in-bed-only night or morning check-in. Device nights require model ≥ 2026.12.1 | `estimated` when in-bed-only nights and check-ins together are ≥ 25 %, otherwise `measured` |
| Heart-zone minutes | 7 × the mean of `details.heart_zone_minutes` from model ≥ 2026.12.1, over days that hold a value. Days without heart rate are excluded | `measured` with ≥ 4 days (state `ok` or `limited`), else `missing` |
| VO₂max | the latest plausible reading (10–100) in the window, with `sex` (`female`/`male`), `weight_kg` and the calendar age | `measured`, or `missing` without any of them (`unspecified` included) |
| Sleep regularity | sample SD of each counted night's midpoint on a noon-to-noon axis (`SleepMidpointMin` shifted by 12 h) | `measured` with ≥ 7 nights; `estimated` when in-bed-only nights and check-ins together are ≥ 25 %; else `missing` |
| Calendar age | year of the window's end − `birth_year`; at least 19 (section 5) | — |

A missing input counts **0 years** with the published weights unchanged and is listed as not counted. That favours
the user for resting HR and sleep (they can only add years) and not for heart-zone minutes (they can only take years
away); the weights were estimated for the four together. Hence the lower confidence (section 6).

**Heart-zone minutes per day** (D334, D339, model 2026.12.1). Scoring uses the heart-rate samples and the resting
and maximum heart rate that day strain uses. Each sample interval is capped at 5 minutes and weighs 1 at 40–59 %
of heart-rate reserve or 2 at ≥ 60 %. A visible workout with an average heart rate and fewer than two samples in
its window counts at its average's weight, clipped to the day. Inside those workout spans each minute counts once
at the highest overlapping workout weight. Sample intervals count only for the time outside those spans.
The total is rounded once.

A day with neither a positive sample interval nor a counted average-only workout has no value and is excluded from
the mean. With data, 0 means no minutes reached a qualifying zone. Scoring also stores `hr_minutes_awake`, the
sampled heart-rate minutes outside the day's main night. A day is **heart-rate covered** at ≥ 300 awake minutes.
The component is **`limited`** when fewer than half of days with a value are covered. A limited component still
counts the measured minutes. Both day values require a consent that names RYFT Age and
`year(day) − birth_year ≥ 19` (D336). They are available independently of the RYFT Age flag and are removed
at withdrawal.

**Sleep regularity** places the midpoint (minutes after local midnight) on a noon-to-noon axis,
`(m + 720) mod 1440`, so nights either side of midnight are close; the SD is the sample SD (n − 1). A sleeper whose
midpoint moves across noon (night shifts) reads irregular: documented, not corrected.

## 5. The window

- **E**, the window's end, is a finished local day, never today: yesterday for the headline, a Sunday (the last day
  of an ISO week in the account's timezone) for the weekly rows.
- **13 weeks, 91 days**, E − 90 … E, in seven-day blocks counted back from E. (The reference file says 90 days; 91 is
  13 whole weeks, so every week has the same seven days to become valid.)
- **A complete day** has steps (above 0) and a main night. A device night from model 2026.12.1 or later takes
  precedence, including an in-bed-only night. A morning check-in can fill a day without an admitted device night.
  Heart rate is optional.
- **A valid week** has at least 2 complete days.
- **Full** with ≥ 5 valid weeks; **preliminary** with 2–4 (wider range, `medium` confidence at best); **locked** with
  fewer, showing the valid weeks and how many more are needed; locked too without a birth year. **Unavailable**
  while year(E) − `birth_year` < 19: no card, nothing computed or stored. RYFT knows the birth year, not the
  birthday, so in the year someone turns 18 it cannot tell 17 from 18; from the year they turn 19 they are certainly
  18 on every day. The same rule holds for each weekly row (by its Sunday) and each per-day value (by its day).
- **Counted days** are the complete days in valid weeks; every mean and the interval run over them.

## 6. Confidence

Said in words, never as a percentage. One point for each core input (resting HR, steps, sleep, heart-zone minutes)
that is `estimated`, `missing` or `limited`, and one for a preliminary age: **0 → high, 1 → medium, 2 or more → low**.
VO₂max and regularity never lower it.

| Status | Resting HR | Sleep | Heart-zone minutes | Confidence |
|---|---|---|---|---|
| full | measured | measured | ok | high |
| full | measured | measured | limited | medium |
| full | measured | estimated | ok | medium |
| full | missing | measured | ok | medium |
| preliminary | measured | measured | ok | medium |
| full | missing | measured | limited | low |
| preliminary | measured | measured | limited | low |
| full | missing | estimated | missing | low |

## 7. The range

A 90 % percentile bootstrap over the counted days: 1,000 resamples of the days with replacement, every mean and the
regularity SD recomputed in each, VO₂max held at its one reading; `sorted[50]` and `sorted[949]` of the sorted
deltas (0-based, as Behavior Impact), widened to contain the point, each bound floored at 18. The generator is
seeded per account and window end (FNV-64a over the account id's 16 bytes, the bytes `ryft-age` and E as
`YYYY-MM-DD`), as Behavior Impact seeds its intervals: the same data give the same range. Which inputs count is
decided once on all the data; a resample never adds or drops one. The range shows the spread of the data; the
confidence shows what the data cannot say. Both are shown.

**Rounding:** age, delta, range and trend to 0.1 year. The components are shown in tenths that add up exactly to the
shown delta (floor each to a tenth, give the missing tenths to the largest remainders).

## 8. The trend

The delta of the 4 newest weeks minus the delta of all 13, rounded to 0.1 year: negative means the last four weeks
are worth more years younger than the 13-week number. Shown only for a full age with at least 3 of the 4 newest weeks
valid, and only over inputs both windows have.

## 9. What if

A static recomputation over the three behaviours: steps, sleep and heart-zone minutes. Never resting HR, VO₂max or
regularity. Each option moves one behaviour by whole units of the user's own week-to-week spread (the SD of their
weekly means; at least 500 steps a day, 15 minutes of sleep, 30 heart-zone minutes a week) until it gains at least
0.1 year, capped where the formula stops paying (9,000 steps; 6–9 h of sleep; 500 minutes). Options are ranked by
years gained per unit of effort, at most three. Each option's age is the shown age minus the years it gains, not
below 18. The options say that they are static: more activity also lowers resting heart rate over time, which a
one-input recomputation does not show.

## 10. Where RYFT differs from the paper

| Difference | Consequence | How RYFT says it |
|---|---|---|
| The paper's data are from Fitbit devices; RYFT reads Apple Watch, Garmin and others through Apple Health | Resting HR and VO₂max are each maker's own estimate; the same person can read a few beats or points apart | The source is shown per input |
| Heart-zone minutes are computed from heart-rate samples by Fitbit's rule, not read from a device | A watch that writes little daytime heart rate under-counts | `limited`; it can only take years away, so it never hides the age |
| A complete day needs no heart rate (the paper asks for activity, sleep and heart rate) | More people get an age, some with fewer inputs | Missing inputs are named, confidence drops |
| A missing core input counts 0 years with the published weights | Favourable for resting HR and sleep, unfavourable for heart-zone minutes | Lower confidence; the input is listed as not counted |
| A check-in night is time in bed, not time asleep | Sleep reads longer; it matters only near 6 and 9 h | `estimated` from a quarter of the nights |
| An in-bed-only device night uses time in bed with the device’s original start and end | Sleep duration uses time in bed and the midpoint is preserved; in-bed nights from a fixed sleep schedule can make regularity look better than it is | `apple_health` for device nights, `estimated` from a quarter of nights in bed only or from check-ins combined |
| A preliminary age from 2 valid weeks | An age sooner, on fewer days | `preliminary`, a wider range, at most `medium` |
| A 91-day window in 13 whole weeks | — | Documented |
| Age from the birth year only | Up to one year off; moves the expected VO₂max by up to 0.39 ml/kg/min (0.14 years); RYFT Age starts only in the year the user turns 19 | Documented |
| The what-if is static | It understates what more activity does to resting heart rate later | The options say so |
| The paper's text and its resting-HR source describe different outcomes | None for the numbers: RYFT uses the printed values | Documented |

## 11. Test vectors (tolerance ±0.005 years)

| Case | Expect (years) |
|---|---|
| RHR 60, 9,000 steps, 7.0 h, 420 heart-zone minutes (the paper's worked example, "−3.0") | steps −0.610, zone −2.388, RHR 0, sleep 0, total −2.998; shown −0.6 + −2.4 = −3.0 |
| Best case on the four core inputs (paper: −3.292) | −3.291 |
| The same with every weight 1.0 (paper: −5.135) | −5.135 |
| RHR 68, 4,500 steps, 5.5 h, 60 minutes | RHR +0.435, steps +2.136, sleep +0.801, zone 0, total +3.372; shown 0.4 + 2.2 + 0.8 = 3.4 |
| RHR 58, 8,500 steps, 7.2 h, 200 minutes | steps −0.305, zone −1.247, total −1.552 |
| RHR 65 / 70 / 80 / 90 | +0.272 / +0.544 / +1.279 / +2.015 |
| Steps 6,000 | +1.220 |
| Sleep 5 h / 10 h | +1.603 / +2.573 |
| Heart-zone minutes 245 / 300 / 418 / 500 | −1.907 / −2.058 / −2.380 / −2.680 |
| Regularity SD 30 / 45 / 60 / 90 / 120 / 150 | 0 / +0.742 / +1.484 / +4.187 / +7.467 / +7.467 |
| VO₂max: male, 29, 75 kg, measured 55 | expected 47.59, −2.706 |
| VO₂max: female, 35, 60 kg, measured 38 | expected 35.75, −0.822 |
| VO₂max: male, 45, 90 kg, measured 40 | expected 37.15, −1.041 |
| Age 19, delta −3 | 18 (the floor) |

All recomputed by hand on 2026-11-30 from six-place logarithms; all agree. Three lie within 0.0006 of a rounding edge
(−3.29050, −0.82150, −1.04050): compare with the tolerance, not as strings. The components of a result always sum
to its delta. The window, heart-zone, confidence, trend and what-if pins are in D333–D335.

## 12. Model version and rescore

**Model 2026.12.1 (D339)** sets the floor for the two heart-zone fields, each day’s own resting heart rate and device
sleep in RYFT Age. An older score row can still supply steps, and a morning check-in can fill its night.
The model’s `affects` list is empty because the tracked trend metrics keep their existing inputs.

After this PR deploys and before switching on `age.enabled`, the owner rescores 455 days for every account using
[OPERATIONS.md → Rescoring → Every account on GCP](OPERATIONS.md#rescoring), the one-off
Cloud Run job with `--args=rescore,-days,455`. The two day heart-zone values fill for consenting adults on days
with heart-rate data. The next eligible age read rebuilds weekly rows under the new model using the rescored days.
After a later naming grant the app asks for its last 180 days. The paper’s constants are unchanged.
Until a day is rescored it gives RYFT Age steps (and a check-in night) only, so the flag stays off until the rescore
has finished. The same holds after a rollback and a new deploy forward: rescore the 455 days again first (D339).

**Why 455.** The history keeps 52 weeks and each week reads a 91-day window. Counting back from today, the oldest
kept week’s window starts at most 454 days earlier (6 days from yesterday to its closed week, 357 days to the oldest
week, 90 days to the window’s start): 455 dates, `ryftage.RescoreDays`. The engine takes at most 400 days per call,
so the job rescores the range in chunks, oldest first.

**A stored week waits for its window.** A day scored before 2026.12.1 gives no resting heart rate, zone minutes or
device night, so a week computed from it would read as missing and lock. The age read therefore leaves a stored week
as stored (neither rewritten nor deleted) while any day of its 91-day window is still such a row. A week that was
never stored is computed as usual. After a partial rescore the weeks whose windows are complete are rewritten under
the new model on the next read and the others keep waiting; the owner finishes with the same command.

**In-bed nights.** A night that has only in-bed intervals counts the union of those intervals
(`details.sleep_in_bed_union_min`, stored with `sleep_in_bed_only`), never the sum of the segments (`in_bed_min`),
because overlapping segments of one source would sum to far more than the night. A day without the union has no
device night; a check-in can still fill it.
