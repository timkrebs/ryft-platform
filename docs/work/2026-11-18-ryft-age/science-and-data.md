# RYFT Age: the science and the data

30 November 2026 · the reference for the build briefs `docs/briefs/2026-11-30-ryft-age-plattform.md` and
`docs/briefs/2026-11-30-ryft-age-app.md` · owner: Tim Krebs
Every number below was read again today from the paper's PDF (`docs/research/2611.08568v1.pdf`, Methods 4.1.1
to 4.1.5 and Supplementary Table 1) and recomputed. Where this file and the paper differ, the paper wins.

(Copied verbatim into `plattform/` from the head-architect's brief of 2026-11-30; the paths above are in the RYFT root.)

## 1. What the number is

RYFT Age is the user's calendar age plus or minus the years that their habits and fitness are worth, by a
published formula. Each year traces to one input the user can see and change. It is a comparison with what is
typical, on a scale of years. It is not a diagnosis, not a prediction of how long someone lives, and not a
measurement of the body's age.

## 2. The evidence

**The model.** "Personalized health coaching via coachable health age and counterfactual wearable
trajectories", Lee, Esmaeilpour et al., Google Research and UCLA, arXiv:2611.08568v1, 5 November 2026. A
preprint: not yet peer reviewed.

- The method is the "effective age" idea (Spiegelhalter, 2016): a hazard ratio is turned into years by
  dividing its logarithm by the yearly rise in risk with age, here 10 % (`G = 0.1`).
- The weights that stop four related habits from being counted twice were estimated on 2,780 adults
  (WEAR-ME cohort).
- It was tested on 22,748 adults (All of Us): the number follows known cardiometabolic risk scores and
  improves the prediction of later cardiovascular and metabolic disease beyond age, sex and body mass index.
- All of this is observational. The paper says so itself: its associations are not effects of single habits.

**Where each input's numbers come from** (the paper's own sources):

| Input | Study | What the formula takes from it |
|---|---|---|
| Resting heart rate | Zhang, Shen, Qi, *CMAJ* 2016 (meta-analysis) | Against 60 bpm or less: 1.08 at 70 bpm, 1.33 at 90 bpm |
| Steps a day | Master et al., *Nature Medicine* 2022 (All of Us) | 0.88 per 1,000 steps around 8,000, no further gain above 9,000 |
| Sleep duration | Daghlas et al., *J Am Coll Cardiol* 2019 | 6 to 9 hours is the reference; 1.20 per hour below 6, 1.34 per hour above 9 |
| Active-zone minutes a week | Kany et al., *Circulation* 2024; Wei et al., *Eur Heart J* 2026 | Against under 115: 0.76 at 245, 0.71 at 418, 0.68 from 500 |
| Cardio fitness (optional) | Mandsager et al., *JAMA Netw Open* 2018; expected value from the FRIEND registry equation | 0.88 per 3.5 ml/kg/min above what is expected for age, sex and weight |
| Sleep regularity (optional) | Huang, Mariani, Redline, *J Am Coll Cardiol* 2020 (MESA) | SD of the sleep midpoint against 30 min or less: 1.16 at 60, 1.52 at 90, 2.11 at 120 |

## 3. The formula (unchanged, decided 18 November)

```
delta_years = (1 / 0.1) · Σ w_i · ln(HR_i)
age         = max(18, calendar_age + delta_years)
```

| Input | 0 years at | `ln(HR)` | `w` |
|---|---|---|---|
| Resting HR `r` (bpm) | ≤ 60 | 60–70: `(r−60)/10 · ln 1.08`; above 70: `ln 1.08 + (r−70)/20 · (ln 1.33 − ln 1.08)` | 0.7066 |
| Steps a day `s` | 8,000 | `(min(s, 9000) − 8000)/1000 · ln 0.88` | 0.4773 |
| Sleep `h` (hours, main night) | 6.0–9.0 | below 6: `(6−h) · ln 1.20`; above 9: `(h−9) · ln 1.34` | 0.8790 |
| Active-zone minutes a week | < 115 | linear between the knots 115 → 0, 245 → `ln 0.76`, 418 → `ln 0.71`, 500 → `ln 0.68`; flat from 500 | 0.6950 |
| VO₂max (optional) | expected `79.9 − 0.39·age − 13.7·female − 0.127·weight_lb` | `(measured − expected)/3.5 · ln 0.88`, no cap | 1.0 |
| Sleep regularity (optional), SD of the midpoint in minutes, capped at 120 | ≤ 30 | linear between the knots 30 → 0, 60 → `ln 1.16`, 90 → `ln 1.52`, 120 → `ln 2.11` | 1.0 |

What follows from it: the four core inputs can make someone at most 3.29 years younger (steps 0.61, zone
minutes 2.68; resting heart rate and sleep can only cost years). Each 3.5 ml/kg/min of fitness above the
expected value is worth 1.28 years. Irregular sleep can cost up to 7.47 years. The paper's third optional
input, insulin resistance, needs a prediction model RYFT does not have and is left out.

## 4. The data RYFT computes it from

One window of 90 days. All of it is already synced from Apple Health or entered by the user, except one
derived value.

| Input | What RYFT uses | Where it comes from | Marked as |
|---|---|---|---|
| Resting heart rate | Mean of the day's resting heart rate in `daily_scores` | HealthKit's daily resting heart rate (Apple Watch, or a Garmin through Apple Health) | measured; missing without a watch |
| Steps | Mean of `daily_scores.steps` | HealthKit step count, de-duplicated across iPhone and watch | measured |
| Sleep duration | Mean asleep time of the main night | HealthKit sleep stages of the night | measured; **estimated** when the night comes from the morning check-in (reported bed and wake time) |
| Active-zone minutes | **New daily value**: a minute at 40–59 % of heart-rate reserve counts 1, at 60 % or more counts 2; seven times the daily mean | Heart-rate samples, the same reserve as strain | measured; **limited** when daytime heart rate is sparse |
| Cardio fitness | The latest VO₂max sample of the last 90 days | HealthKit VO₂max (the watch's own estimate), with `sex`, the current weight and the birth year | measured; missing without sex, weight or a reading |
| Sleep regularity | SD of the main night's midpoint on a noon-to-noon axis | `sleep_start`, `sleep_end` per night (`SleepMidpointMin` exists) | measured; estimated for check-in nights |
| Calendar age | Year of the window's end minus `birth_year` | Onboarding | — |

Already on `main` and not to be rebuilt: `sex`, `weight_kg` and its source on `GET /v1/me` (D306), the
`body_mass` sample type, the consent gate for both (D315), the morning check-in, the sleep midpoint function.

**Window rules.** A complete day has steps and a night. A valid week has at least two complete days. Five or
more valid weeks: the age is full. Two to four: preliminary. Fewer: locked, with progress. The valid week
and the five-week window are the paper's rules; the preliminary state is RYFT's addition (18 November), and
section 5 names one more change.

## 5. Where RYFT differs from the paper, and what that means

| Difference | Consequence | How RYFT says it |
|---|---|---|
| The paper's data are from Fitbit devices. RYFT reads Apple Watch, Garmin and others through Apple Health | Resting heart rate and VO₂max are each maker's own estimate; the same person can read a few beats or points differently | The source is shown per input |
| Active-zone minutes are a Fitbit measure; RYFT computes them from heart-rate samples by Fitbit's rule (1 for a minute in the moderate zone, 2 in the vigorous or peak zone; the zones start at 40 % and 60 % of heart-rate reserve) | A watch that writes little daytime heart rate under-counts | The input is labelled limited. It can only earn years, so it never hides the age (decided 18 November) |
| A complete day needs no heart rate (decided 18 November); the paper asks for activity, sleep and heart rate | More people get an age, some with fewer inputs | Missing inputs are named |
| A missing core input counts as zero years with the published weights | Favourable for resting heart rate and sleep, which can only cost years; unfavourable for zone minutes, which can only earn them. The weights were estimated for four inputs together | Lower confidence, and the input is listed as not counted |
| A check-in night is time in bed, not time asleep | Sleep reads longer than it was; it matters only near 6 and 9 hours | Estimated |
| Age from the birth year only | Up to one year off, which moves the expected VO₂max by up to 0.39 ml/kg/min (0.14 years) | Documented |
| The what-if is static: it moves one input and recomputes | It understates what more activity does to resting heart rate later | The options say so |
| The paper's text names heart failure for resting heart rate, its reference is a mortality meta-analysis | None for the numbers; RYFT uses the printed values | Documented |

The parameters are published, not RYFT's own, and they were not fitted or tested on RYFT's users. The honest
name is "model v1, published parameters".

## 6. Confidence (added 30 November)

`GET /v1/age` says how sure it is, in words and never as a percentage.

- Each input carries `quality`: `measured`, `estimated` or `missing`, next to its `state` (`ok`, `limited`,
  `missing`).
- `confidence` is `high`, `medium` or `low`. Proposal for the scoring-scientist to settle and pin:
  **high** when the age is full and all four core inputs are measured and none is limited; **medium** when
  the age is preliminary, or exactly one core input is estimated, limited or missing; **low** when two or
  more are. The optional inputs never lower it.
- The range (a 90 % bootstrap over the window's days) stays. It shows the spread of the data; the confidence
  shows what the data cannot say. Both are shown.

## 7. Test vectors (recomputed 30 November; tolerance ±0.005 years)

| Case | Expect (years) |
|---|---|
| RHR 60, 9,000 steps, 7.0 h, 420 zone minutes (the paper's worked example, "−3.0") | steps −0.610, zone minutes −2.388, RHR 0, sleep 0, total −2.998 |
| Best case on the four core inputs (paper: −3.292) | −3.291 |
| The same with every weight 1.0 (paper: −5.135) | −5.135 |
| RHR 68, 4,500 steps, 5.5 h, 60 minutes | RHR +0.435, steps +2.136, sleep +0.801, zone minutes 0, total +3.372 |
| RHR 58, 8,500 steps, 7.2 h, 200 minutes | steps −0.305, zone minutes −1.247, total −1.552 |
| RHR 65 / 70 / 80 / 90 | +0.272 / +0.544 / +1.279 / +2.015 |
| Steps 6,000 | +1.220 |
| Sleep 5 h / 10 h | +1.603 / +2.573 |
| Zone minutes 245 / 300 / 418 / 500 | −1.907 / −2.058 / −2.380 / −2.680 |
| Regularity SD 30 / 45 / 60 / 90 / 120 / 150 | 0 / +0.742 / +1.484 / +4.187 / +7.467 / +7.467 |
| VO₂max: male, 29, 75 kg, measured 55 | expected 47.59, −2.706 |
| VO₂max: female, 35, 60 kg, measured 38 | expected 35.75, −0.822 |
| VO₂max: male, 45, 90 kg, measured 40 | expected 37.15, −1.041 |
| Age 19, delta −3 | 18 (the floor) |

Weight in pounds is kilograms × 2.2046226. The components of a result always sum to its delta.

## 8. Wording

Years and behaviours. Never a disease, "risk", "diagnosis", "biological age" or a promise of a longer life.
The feature is called "RYFT Age" in every string, type, route and commit; no competitor's feature name. Under
18 the feature does not exist: no card, no entry, nothing computed. RYFT Age is a score, so all of it is
free: the age, the years per input, the range, the confidence and the what-if. Nothing in it depends on RYFT
Plus.

## Sources

- The paper: https://arxiv.org/pdf/2611.08568 (local copy `docs/research/2611.08568v1.pdf`).
- Research note with the first reading: `docs/research/2026-11-18-analytics-research.md`, sections 3, 8, 9
  (project doc `docs/RESEARCH_ANALYTICS.md`).
- Plan and decisions: `docs/work/2026-11-18-ryft-age/plan.md`.
- Fitbit's rule for Active Zone Minutes: https://support.google.com/fitbit/answer/14236509; the zone
  thresholds as explained by Fitbit: https://www.wareable.com/fitbit/active-zone-minutes-explained-7968
