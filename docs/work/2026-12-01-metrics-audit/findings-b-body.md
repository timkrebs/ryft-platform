# Metrics audit, part B: body, fitness and RYFT Age — findings

1 December 2026 · RFT-173 · platform-lead · read against `origin/main` at `a629381` · method: the head-architect's plan
`docs/work/2026-12-01-metrics-audit/plan.md` (RYFT root), sections 2, 3 and 7. Verdicts: scoring-scientist (section 4).

Nothing in this pull request changes a number, a constant or a formula. It adds this file and two tests that pass
today (`backend/internal/ryftage/audit_test.go`).

## 0. What could not be checked, and how the method was changed

| Item | What happened | Consequence |
|---|---|---|
| The paper, arXiv:2611.08568v1 (`../docs/research/2611.08568v1.pdf`) | The RYFT root is outside this session's allowed folder (`ls` refused); WebFetch of `arxiv.org/abs/2611.08568v1` refused by the tool's permissions. Not routed around. | Every RYFT Age constant is checked against `docs/work/2026-11-18-ryft-age/science-and-data.md` §3 and §7 (which the head-architect read against the PDF on 2026-11-30), **not against the paper**. Source column: "not verified (paper)". The open box in `RYFT_AGE.md` stays open. |
| Henry 2005, *Public Health Nutr* 8(7A):1133–52 | WebFetch of the Cambridge PDF and article page refused; two web searches return the paper but not its table. | The six equations are "not verified". The code matches `SCORING.md` exactly (register R-7). |
| FRIEND (expected VO₂max), Fitbit Active Zone Minutes, Epley, Zhang/Master/Daghlas/Kany/Mandsager/Huang | Not fetchable (same refusal). | "not verified"; RYFT Age's three printed paper totals (−3.0, −3.292, −5.135) are reproduced by the code to ±0.005 (`TestPublishedVectors`), which is indirect evidence that the weights and the steps and zone knots match the paper as quoted. |
| Scratch directory `/tmp/ryft-audit/b-body/` | `mkdir` outside the allowed folder needs approval (refused headless). | Specs and vectors went to `plattform/.ci/ryft-audit/b-body/` (git-ignored); a copy of each `spec.md` and `vectors.json` is in `b-body-vectors/` next to this file. Codex's workspace is the repository root, so the prompts named that directory by absolute path and told Codex to read nothing outside it: blind by instruction, not by sandbox. |

## 1. Register

One row per served number of part B. Class as in the plan (P published, A adapted, H RYFT's heuristic). "Verified by":
**hand** (worked by hand from the doc), **blind** (Codex from a spec copied from the docs, compared with the production
function on the same vectors), **src** (constant read in its primary source; nowhere possible in this run, see 0).

| # | Number (where served) | Computed in | Class | Source of the constants | Pinned by | Doc | Verified by |
|---|---|---|---|---|---|---|---|
| R-1 | RYFT Age `age`, `delta`, `chronological_age` (`GET /v1/age`, `history`) | `ryftage/compute.go:17` `Evaluate`, `formula.go` | P with documented deviations | Lee, Esmaeilpour et al. 2026 via `science-and-data.md` — not verified (paper) | `TestPublishedVectors`, `TestAuditBlindVectors` (new), `TestAdultRule`, `TestComponentsAlwaysSumToDelta` (new) | `RYFT_AGE.md` §3, §5; `SCORING.md` → RYFT Age | hand, blind (36 vectors, all agree to 4 decimals) |
| R-2 | RYFT Age `components[].years`, `value`, `expected` | `formula.go`, `window.go:193` `components`, `compute.go:124` `roundComponents` | P | as R-1; FRIEND for `expected` — not verified | as R-1, `TestRoundingAndFloor`, `TestInputQualityPins` | `RYFT_AGE.md` §3, §4, §7 | hand, blind (5 rounding vectors) |
| R-3 | RYFT Age `confidence` | `window.go:296` | H | RYFT (D335) | `TestConfidencePins` | `RYFT_AGE.md` §6 | hand, blind (5 vectors) |
| R-4 | RYFT Age `interval` | `compute.go:74` | A (percentile bootstrap) | RYFT (D335) | `TestBootstrapPercentilesAreDeterministic` | `RYFT_AGE.md` §7 | hand (indices, seed, floor) |
| R-5 | RYFT Age `trend`, `options` | `compute.go:59`, `options.go` | H | RYFT (D335) | `TestTrendUsesOnlyCommonInputs`, `TestWhatIfPins` | `RYFT_AGE.md` §8, §9 | hand |
| R-6 | `DailyScore.heart_zone_minutes`, `hr_minutes_awake` | `scoring/heart_zone.go:28` | A (Fitbit's rule) | Fitbit AZM — not verified | `TestHeartZoneMinutes`, `TestEngineHeartZoneWiring` | `SCORING.md` → Heart-zone minutes | hand. **Not in the plan's list** (served since 2026.11.3): first finding of the part, B-0. |
| R-7 | `DailyScore.energy.resting_kcal` (estimate) | `scoring/energy.go:18` | P | Henry 2005 — not verified | `TestRestingEstimateKcal` (all six equations, 17, clamps) | `SCORING.md` → Net energy | hand, blind (15 vectors, all agree) |
| R-8 | `DailyScore.energy.net_kcal`, `intake_kcal`, `confidence`, `missing` | `scoring/energy.go:75` | arithmetic + H (confidence) | RYFT (D310) | `TestDayEnergyConfidence`, `TestDayEnergyMissing` | `SCORING.md` → Net energy | hand, blind (7 vectors, all agree) |
| R-9 | `vo2max`, `vo2max_delta_7d`, `hrr_bpm` | `scoring/fitness_tiles.go:37`, `:84` | arithmetic | Apple's estimates; bounds RYFT's | `TestVO2MaxOn`, `TestVO2MaxDeltaAgainstPublishedValue`, `TestHRRMean` | `SCORING.md` → Fitness tiles | hand, blind (6 vectors, all agree) |
| R-10 | `active_min` | `scoring/fitness_tiles.go:114` | A | RYFT (zone 1 = 50 % HRR) | `TestEngineActiveMinutesClipAWorkoutAcrossMidnight` et al. | `SCORING.md` → Fitness tiles | hand |
| R-11 | Session `muscular_trimp`, `strain`, `volume_kg`; day `strength_min`, `strength_week` | `scoring/strength.go:140`, `:227`; `strength_day.go` | P (Epley) + H (scale, masses, load factors) | Epley — not verified, uncited; the rest RYFT's (D59) | `strength_test.go` anchors 11.0 / 8.0 / 5.1, `TestE1RMWindow` | `SCORING.md` → Strength | hand, blind (6 sessions; 1 difference, B-7) |
| R-12 | Records `e1rm`, `max_weight`, `max_reps`, `max_volume` | `scoring/strength.go:423` | arithmetic | — | `strength_test.go`, `strength_import_test.go` | `SCORING.md` → Strength → Records | hand, blind (2 vectors, agree) |
| R-13 | Plan `target_kg` | `scoring/strength.go:476` | H | RYFT | `strength_test.go` | `SCORING.md` → Strength → Progression | hand. Not in the plan's list (B-0). |
| R-14 | `DayDetail.muscles[]` freshness, `state`, `sets_7d`, `last_trained_at` | `scoring/freshness.go:31` | H (labelled "the heuristic") | RYFT (D309) | `freshness_test.go` (13 rows) | `SCORING.md` → Muscle freshness | hand, blind (10 vectors, all agree) |
| R-15 | Imported history: the same numbers as R-11/R-12 for `origin = import` sessions; `days_touched` | `train/import.go`, `scoring/strength.go:324` `ScopeOf` | arithmetic | — | `import_test.go`, `strength_import_test.go` | `SCORING.md` → Imported history | hand (no formula of its own; units arrive in kg from the app, checked in part D) |
| R-16 | Behaviour impact `delta`, `ci_lo`, `ci_hi`, `significant`, `n_yes`, `n_no`; insight `behavior-impact` | `behavior/behavior.go:190`, `cmd/api/journal.go:227` | statistics | RYFT (D74–D77) | `TestEffect`, `TestImpactsPairTheMorningAfter` | `SCORING.md` → Journal | hand, blind (4 vectors, deltas agree); simulation (B-1) |

## 2. Findings

Severity as in the plan: S1 a user sees a wrong number · S2 the code deviates from its documented formula or cited
source · S3 a text claims more than the computation carries · S4 a constant without a source or a label, or a metric
without a pinned test · S5 a note. "Moves stored numbers": whether the proposed fix changes a stored or served number.

**19 findings: one S1, three S2, four S3, two S4, nine S5.** The S1 (B-13, found by Codex) is in plan progression: a
`kg` target off the 2.5 kg grid is shown rounded but replayed unrounded, so lifting what the plan shows counts as a miss
and ends in a deload. The three S2 (B-3, B-4, B-14) are in what RYFT Age reads, not in its formula. Every formula reproduced
blind from its documentation agrees with the production function on every vector; the one blind difference (B-7) is
the documentation's wording. Within the limits of section 0, RYFT Age's components always sum to its delta (raw to
1e-9, shown to the tenth: new property test over 300 random windows), a missing input is reported with `quality`
`missing`, no value and 0 years, and no age is computed for an account with `year(E) − birth_year < 19`
(`TestAdultRule`; handler check 5 before any read). The S2 and S3 findings are where an input is labelled `measured`
although a value stands in for part of it.

### B-0 · S5 · Two served numbers of this part are missing from the plan's list

- **Metric:** `DailyScore.heart_zone_minutes` and `hr_minutes_awake` (served since model 2026.11.3, D334), and a plan
  exercise's `target_kg` (`NextTargetKG`, `GET /v1/plans/today`).
- **Evidence:** plan section 4 lists neither; both are on `main`.
- **Done here:** both are in the register (R-6, R-13) and were read against their docs. No mismatch.
- **Fix:** add them to the report's register. **Moves stored numbers:** no.

### B-1 · S3 · "Significant" behaviour impact fires about twice as often as its 90 % suggests at the unlock minimum

- **Metric:** Journal behaviour impact, `BehaviorEffect.significant` and the insight `behavior-impact`.
- **Doc:** `SCORING.md` → Journal: "a 90 % percentile bootstrap … `significant` = the interval excludes 0"; unlocked at
  5 + 5 days. `API.md` card text: "Alcohol yesterday — your recovery is typically 14 points lower".
- **Code:** `behavior/behavior.go:190-220` does exactly that (doc and code agree; blind deltas agree).
- **Evidence:** a simulation with no true effect (both groups drawn from one normal distribution, mean 60, SD 15,
  4,000 trials each, the production `Effect`): the interval excludes 0 in **17.8 %** of trials at 5 + 5, **19.0 %** at
  5 + 30, 14.3 % at 10 + 10, 11.8 % at 12 + 31, 11.4 % at 30 + 30, against a nominal 10 %. The percentile bootstrap is
  too narrow for small groups (it ignores the n − 1 in the variance). That is before three further effects, none of
  which the interval accounts for: (a) many tests: up to 25 built-in behaviours × 3 metrics, so a user who logs ten
  behaviours near the unlock minimum sees about two "significant" recovery effects by chance, five over the three
  metrics (known item 4 said one; it is worse); (b) consecutive days
  are not independent (training blocks, weekends), so the effective sample is smaller still; (c) the difference is
  unadjusted: a behaviour that travels with another (alcohol with late nights) takes its effect.
- **What the interval does justify:** that on this user's own logged days the mean morning-after differs between yes
  and no days by about `delta`, and that this difference is not carried by one or two days. **What it does not
  justify:** that the behaviour causes the difference; a ranking or comparison across behaviours; "significant" at a
  10 % false-alarm rate; anything about other people.
- **Fix (owner's decision):** (1) wording, can go at once: the card and the explain text say "on days after X your
  recovery was on average N points lower" (association, past tense), never "significant" in copy; (2) statistics:
  a small-sample-correct interval (BCa, or a Welch *t* interval) and a higher bar for the card (e.g. ≥ 10 + 10 and a
  Holm or Benjamini–Hochberg step over the behaviours shown). **Moves stored numbers:** no (computed on read), but (2)
  changes served intervals and which effects are `significant`, so it needs a changelog text.

### B-2 · S3 · Heart-zone minutes are labelled `measured` when they rest on an assumed resting heart rate of 60

- **Metric:** `heart_zone_minutes` per day (R-6), hence RYFT Age's heart-zone component; also `active_min` (R-10).
- **Doc:** `RYFT_AGE.md` §4: heart-zone minutes are `measured` with ≥ 4 days; §2/§4 "the resting and maximum heart rate
  that day strain uses". The brief: a missing input is reported, never guessed.
- **Code:** `scoring/compute_steps.go:211-219` `strainRHR`: the night's resting HR, else the baseline mean, else
  **60.0**; `compute_steps.go:295` passes it to `heartZoneMinutes`. `ryftage/window.go:227-238` labels the component
  `measured` whatever the resting HR was.
- **Evidence (by hand, Fitbit's rule):** max HR 185. True resting HR 75: the 40 % threshold is 75 + 0.4 × 110 = 119 bpm;
  with the assumed 60 it is 60 + 0.4 × 125 = 110 bpm, so a minute at 115 bpm counts 1 instead of 0, and a minute at
  135 bpm counts 2 (≥ 60 % = 135) instead of 1 (true 60 % = 141). More minutes, more years younger, `quality`
  `measured`. True resting HR 50 under-counts the same way (104 vs 110). It happens only for an account with no
  resting HR on the day and none in its baseline, which is also the account whose `resting_hr` component is `missing`.
- **Fix:** when `strainRHR` fell back to the constant, store the day's heart-zone minutes as absent (or a flag), so
  the component counts the day as missing; or mark the component `estimated`. **Moves stored numbers:** yes (day keys
  of model ≥ 2026.11.3 on such days; RYFT Age on read; a model version and a changelog text).

### B-3 · S2 · RYFT Age's resting heart rate counts yesterday's reading again on a day without one

- **Metric:** RYFT Age `resting_hr` (value, years, `measured` with ≥ 4 days).
- **Doc:** `RYFT_AGE.md` §4: "mean of `daily_scores.rhr` (HealthKit's daily value)"; `measured` with ≥ 4 days.
- **Code:** `scoring/compute_steps.go:97-106`: `daily_scores.rhr` is the day's last resting-HR sample, **else
  yesterday's last** (for a morning score, before the watch writes the day's value). `store/ryft_age.go:193-209` reads
  `rhr` as is.
- **Evidence:** a source that writes a resting HR every other day: D1 70 bpm, D2 none (stores 70), D3 62, D4 none
  (stores 62) → 4 days with `rhr` → `measured` from **2** readings, each counted twice in the mean. With uneven gaps
  the mean is weighted towards the readings that precede gaps.
- **Fix:** RYFT Age reads the day's own reading (the sample of that local day) or the row says when its `rhr` was
  carried; the doc then says which. **Moves stored numbers:** RYFT Age on read and its weekly rows (model version);
  `daily_scores.rhr` unchanged.

### B-4 · S2 · An in-bed-only night enters RYFT Age as `measured` sleep at 90 % of the time in bed

- **Metric:** RYFT Age `sleep_duration` (and the sleep midpoint).
- **Doc:** `RYFT_AGE.md` §4: "asleep minutes of a measured night"; check-in nights (time in bed) make sleep `estimated`.
- **Code:** `scoring/algorithms.go:379-381`: with no asleep stage and an in-bed total, asleep = `int(0.9 × in bed)`;
  stored as `sleep_actual_min`, read by `store/ryft_age.go:218-220` as a measured night.
- **Evidence:** 6.5 h in bed from a source that records only "in bed": 5.85 h → sleep years 8.79 × 0.15 × ln 1.20 =
  **+0.24**, `measured`. The same 6.5 h from a morning check-in: 6.5 h → **0** years, `estimated`. The 0.9 is plan item 8
  (part A); here it also carries a `measured` label.
- **Fix:** treat a night without asleep stages as a check-in night in RYFT Age (time in bed, `estimated`; needs the
  row to say so) and name the rule in §4. **Moves stored numbers:** yes: the years (+0.24 → 0 in the example), the
  quality and the confidence, all stored in `ryft_age_weeks` (scoring-scientist; the lead had "labels only").

### B-5 · S3 · "A preliminary age has a wider range" is not a rule the code applies

- **Doc:** `RYFT_AGE.md` §5 "preliminary with 2–4 (wider range, `medium` confidence at best)"; `API.md` `interval`: "a
  preliminary age a wider one"; `status` table: "shown with a wider range".
- **Code:** `ryftage/compute.go:74-110`: one bootstrap for both statuses; nothing widens a preliminary range. It is
  usually wider because it rests on fewer days, not always (seven identical days a week give a range of width 0 in
  both states).
- **Fix:** wording: "usually wider, because it rests on fewer days". **Moves stored numbers:** no.

### B-6 · S4 · Constants of part B without a cited source or a heuristic label

| Constant | Where | What is missing |
|---|---|---|
| Epley `w × (1 + r/30)` | `strength.go:81`, `SCORING.md` → Strength | No citation (Epley 1985 is the usual one); class P without a source |
| Epley's cap at 12 reps | `strength.go:34` | RYFT's; the code comment gives the reason, the doc does not call it RYFT's |
| Muscle masses relative to the quads, load factors 1.0 … 0.3, 1.15, 0.6, `strengthScale` 0.6, 0.5/min, 0.4/100 m | `strength.go:32-77`, `SCORING.md` | Calibrated to RYFT's anchors (D59), but the doc never says "RYFT's heuristic" |
| Henry's mean for an unspecified sex | `energy.go:34` | RYFT's (cf. plan item 3); the doc says "take the mean" without saying it is not Henry's |
| `hr_minutes_awake ≥ 300` covered, "half the counted days" | `ryftage/window.go:158`, `:234` | Labelled "a RYFT heuristic, D334" in `SCORING.md`; fine. Listed for completeness |

**Fix:** a sentence per row in `SCORING.md`. **Moves stored numbers:** no.

### B-7 · S5 · The 90-day e1RM window's prose admits a set exactly 90 days old; code and table do not

- **Doc:** `SCORING.md` → Strength: "best over the completed working sets … in the **90 days** before the session's
  history ends"; the calibration table further down: "A set exactly 90 days before the session's end … out".
- **Code:** `strength.go:206-215`: `(asOf − 90 d, asOf]`.
- **Evidence (blind):** Codex, from the prose, included a 130 × 5 set exactly 90 days old: e1RM 151.7, TRIMP 7.6,
  strain 1.9. Production: e1RM 116.7 (the session's own sets), TRIMP 12.8, strain 3.1. Code and table agree; the prose
  is ambiguous.
- **Fix:** "in the 90 days before … (a set exactly 90 days old is out)". **Moves stored numbers:** no.

### B-8 · S3 · Days from before the 19th calendar year are inputs to the first ages of that year

- **Doc:** `RYFT_AGE.md` §5: unavailable while `year(E) − birth_year < 19`; "the same rule holds for each weekly row (by
  its Sunday) and each per-day value (by its day)".
- **Code:** `store/ryft_age.go:212-217` drops only the D334 keys on such days; steps, sleep and resting HR of a day
  with `year(day) − birth_year = 18` still count.
- **Evidence:** born 2008, E = Sunday 2027-01-03 (calendar age 19, served): 88 of the window's 91 days are in 2026, when
  the user was 17 or 18. No age is computed for anyone who may be under 18; data from days when they may have been 17
  are inputs to it.
- **Fix:** either the wording of §5 (the per-day rule is about the D334 keys) or the code (count only days with
  `year(day) − birth_year ≥ 19`). The scientist rates it S3 because §5's sentence promises the stricter rule. A question
  for the security-privacy-reviewer and the owner. **Moves stored numbers:** only if the code changes (RYFT Age's weekly
  rows of accounts in the year they turn 19).

### B-9 · S5 · Notes on the resting estimate

- Age is `year(day) − birth_year`: up to one year high. In the year someone turns 18 they may be 17 and still get the
  adult equation (born 2008-12-31, day 2026-06-01: age 17, estimate computed); `SCORING.md` says "requires age 18 or
  older". At the band edges (30, 60) the older equation can start up to a year early (e.g. male 75 kg: 1,744 kcal at
  29, 1,654 at 30). Documented as "year minus birth year"; the 18 sentence should say the same.
- Past days use the **current** manual weight (`cmd/api/energy.go:85-99`): a weight change moves every past day's
  estimate on the next read. Not stored, so nothing drifts, but the doc does not say it.
- `239.006` kcal/MJ is 10⁶ / 4184 (the thermochemical calorie), correct.

### B-10 · S5 · Ties in the components' largest-remainder rounding are not specified

- **Doc:** `RYFT_AGE.md` §7: "floor each to a tenth, give the missing tenths to the largest remainders".
- **Code:** `ryftage/compute.go:150-159`: a stable sort, so ties go to the earlier component in the fixed order, and
  floating-point noise decides "ties" such as 0.15 vs −0.15 (vector `r-ties`: 0.15, 0.15, 0.15, −0.15 → shown 0.2,
  0.1, 0.1, −0.1; Codex: "any two of four").
- **Fix:** one sentence in §7. The sum always holds (property test). **Moves stored numbers:** no.

### B-11 · S4 · Heart-zone minutes use Tanaka's maximum heart rate, not Fitbit's (scoring-scientist, PLAUSIBLE)

- **Doc:** `RYFT_AGE.md` §2, §10 and `SCORING.md`: heart-zone minutes "by Fitbit's rule"; §10 lists RYFT's departures
  from the paper and does not name the maximum heart rate.
- **Code:** `heart_zone.go` takes `user.MaxHR`, which is Tanaka's estimate unless measured (`maxhr.go:19`, part A).
  Fitbit's default maximum is, as far as the scientist recalls, 220 − age: **not verified** (no source could be read).
  At 60 the two differ by about 6 bpm, which moves the 40 % and 60 % thresholds by about 2.4 and 3.6 bpm.
- **Fix:** a row in §10 (recommended), not a change: switching would move strain, active time and heart-zone
  minutes for every account. **Moves stored numbers:** no (doc only).

### B-12 · S5 · RYFT Age's range treats days as independent

`ryftage/compute.go:80-91` resamples days with replacement. Consecutive days are correlated, and a resample with
repeated nights lowers the regularity SD a little, so the 90 % range is somewhat optimistic, for the same reason as
B-1 (b). `RYFT_AGE.md` §7 says the range "shows the spread of the data", which is fair; it should not be described as
a 90 % probability. **Moves stored numbers:** no.

### B-13 · S1 · A plan target off the 2.5 kg grid is published rounded but replayed unrounded: lifting it scores a miss

*Codex found it (adversarial round); the lead missed it.*

- **Metric:** a plan exercise's `target_kg` (`NextTargetKG`, `GET /v1/plans/today`), target kind `kg` with a linear
  progression.
- **Doc:** `SCORING.md` → Strength → Progression: "rounded to 2.5 kg … after an attempt with at least the prescribed
  number of completed working sets at the top of the rep range and at least the target, + `increment_kg`".
- **Code:** `scoring/strength.go:488-511`: the replay keeps `target` unrounded and publishes `round25(target)`;
  `attemptMet` (`:518-529`) compares each set with the **unrounded** target (`≥ target − 0.01`). `train.go:261`
  accepts any `increment_kg` in (0, 20]; `target_value` is not tied to the grid either.
- **Evidence (reproduced, scratch test deleted):** 3 × 5, `target_value` 100, `increment_kg` 1. The user lifts exactly
  what the plan shows each time: published 100 → lifted 3 × 5 × 100 (met, target 101) → published **100** → lifted 100
  (miss: 100 < 100.99) → 100 (miss) → 100 (miss) → deload `round25(101 × 0.9)` → published **90**. Four sessions done as
  prescribed end in a 10 % deload. Any target that rounds down does the same: `target_value` 101 with any increment
  publishes 100 and never counts 100 as met.
- **Fix:** compare each attempt with the target the user was shown (`round25(target)`), and say so in the doc.
  Rounding the target after every step instead would leave an increment below 1.25 kg stuck for ever (scientist). Whether the app's pickers can produce such values is part D's
  question; the API accepts them. **Moves stored numbers:** no stored row (computed on read); the served `target_kg`
  of the affected plans moves (upwards, to what the documented rule gives). No model version; a changelog line.

### B-14 · S2 · A day without any heart rate counts 0 heart-zone minutes in RYFT Age

*Codex found it; the lead missed it.*

- **Doc:** `RYFT_AGE.md` §4: "7 × the mean of `details.heart_zone_minutes`", `measured` with ≥ 4 days; "a limited
  component still counts what was measured".
- **Code:** `scoring/compute_steps.go:478-481` stores `heart_zone_minutes` (0) and `hr_minutes_awake` (0) for every
  scored day of a consenting adult, also a day with no heart-rate sample at all (an iPhone-only day with steps and a
  morning check-in). `ryftage/window.go:154-160` counts such a day in `zoneDays` with 0 minutes.
- **Evidence:** 6 days with a watch at 60 heart-zone minutes and 6 iPhone-only days: shown 7 × 30 = 210 a week
  (**−1.39** years) instead of 7 × 60 = 420 (**−2.39** years), state `ok` and `measured` (6 covered of 12 is not
  fewer than half). A day nothing measured counts as a measured zero; `limited` appears only below half.
- **Fix:** store the keys as absent on a day without heart-rate samples (`hr_minutes_awake` = 0 and no workout), or
  count only covered days in the mean; say which in §4. The scientist rates it S2, not S3: `API.md` (heart-zone
  minutes) says "Never `0` for 'unknown'", and the doc says "counts what was measured"; not S1 only because
  `/v1/age` is still behind `age.enabled`. **Fix before the flag goes on.** **Moves stored numbers:** yes (day keys
  of model ≥ 2026.11.3 for such days; a model version, a changelog entry, a rescore of those days for consenting
  adults, the RYFT Age weekly rows rebuilt). Ship with B-15 in one model version and one rescore.

### B-15 · S5 · Heart-zone minutes can exceed the day: an average-only workout and a sample interval overlap

*Codex found it; reproduced.* `scoring/heart_zone.go`: a visible workout with only an average heart rate counts its
whole duration when fewer than two samples fall inside it, and the sample intervals at its edges count as well. A
vigorous average-only workout 00:01–23:59 with samples at 00:00 and 00:10 gives **2,886** weighted minutes, more than
the day's 2 × 1,440 = 2,880. In ordinary use the double count is at most two 5-minute intervals per such workout.
**Fix:** subtract the workout's span from the sampled intervals (or clip). **Moves stored numbers:** yes, by minutes, on
days with such a workout.

### B-16 · S5 · HRR mean: 10.05 is shown as 10.0

*Codex found it; reproduced.* `HRRMean` (`scoring/fitness_tiles.go:84`) averages incrementally; one reading of 11 and
nineteen of 10 give 10.04999… → **10.0**, where the exact mean 10.05 rounds to 10.1 (Codex also names a SQL mean on another path that gives 10.1; not checked).
**Fix:** sum, then divide, then round. **Moves stored numbers:** the tile by 0.1 in such cases (computed on read).

### B-17 · S5 · On a day that starts at 01:00 (DST at midnight), the resting estimate's day share is one hour ahead

*Codex found it; reproduced.* `cmd/api/energy.go:43-45` takes `time.Date(…, 0, 0, …)`, which Go resolves for a
skipped midnight to 23:00 of the day before. America/Santiago on 2026-09-06 at 12:00: elapsed share **12/23 = 0.522**
instead of 11/23 = 0.478, so today's partial resting estimate is about 4 % of a day high (≈ 80 kcal for 1,800 kcal a
day) on one day a year in a few zones. **Fix:** start the day at the first instant of the local date. **Moves stored
numbers:** no (computed on read).

### B-18 · S5 · Notes from the adversarial round, checked in the code

- RYFT Age's check-in flag on a night is read only while recovery is on (`store/ryft_age.go`, `recoveryOn`); neither
  `RYFT_AGE.md` §4 nor `SCORING.md` says so.
- `API.md` (`PATCH /v1/me`, RYFT Age paragraph) reads as if `birth_year: null` clears the year and erases the weekly
  rows; the handler decodes it into an `*int` (`cmd/api/main.go:493`), so null reads as absent, and `store.go:397`
  keeps the year (`COALESCE`). Either the sentence
  ("or to `null`" belongs to `sex` and `weight_kg`) or the code.
- A journal entry without `value_bool` decodes as `false` ("no") (`model/journal.go:59`); `API.md` says it is always
  sent, so the app is not affected today.
- `active_energy` and `vo2max` units are not checked at ingest (`cmd/ingest/fitness_types.go:35`), unlike `basal_energy`
  and `body_mass`; units arrive from the app, so this belongs to part D.

## 3. Codex

**Round 1, blind recomputation** (six metrics; spec and vectors copied in `b-body-vectors/`): every value agrees with
production to the stated precision except the 90-day boundary of the e1RM window (B-7, the prose). RYFT Age: 36
vectors (single components, totals, VO₂, eligibility, confidence, rounding), all to 4 decimals; 25 of them are now
pinned (`TestAuditBlindVectors`).

**Round 2, adversarial, read-only on the worktree.** About 35 hits. Counted only after reproduction or a code read:

| Hit | Outcome |
|---|---|
| In-bed sleep as measured; RHR carried forward; RHR 60 assumed for zone minutes; preliminary range; Henry at 17; resample independence | Same as B-4, B-3, B-2, B-5, B-9, B-12 (found by both) |
| Progression off the grid | **B-13, S1** (reproduced) |
| No-HR days count 0 zone minutes | **B-14, S2** (code read) |
| Zone minutes > 2,880; HRR mean rounding; Santiago midnight | **B-15, B-16, B-17** (reproduced) |
| Check-in flag; `birth_year: null`; `value_bool` omitted; unit checks | **B-18** (code read) |
| Assisted 12-rep e1RM above an unassisted set ("outweighs it anyway", `SCORING.md:469`) | Not counted: the sentence is about weight, and Epley ranks reps against weight by design; a wording nit |
| Unbounded resting HR at ingest (huge years, overflow) | Not counted here: ingest bounds are part D; RYFT Age is not served yet. Passed on |
| Policy 2026-12-01 names RYFT Age while `RYFT_AGE.md` §12 and `API.md` still say "not served yet" | Not a metric; passed to the head-architect (rollout text) |
| Future day: resting 0 with `partial_day`; workout matched within ±12 h; `strength_min` rounded per session; unilateral doubles time; record ties on rounded values; stale `achieved_at`; duplicate plan entries; import edges at 400 days; freshness API wording ("at most 90 days", "100: no recent load"); journal Santiago window; significant with a shown [0.0, 0.0]; causal headings of the behaviour card and the what-if RHR sentence; source label for direct sources; VO₂ delta wording; warm-up-only session without strain; historical bodyweight fallback; assumed duration at the 90-day boundary | **Not reproduced in this run: PLAUSIBLE, not counted.** Listed for the fix brief; the causal wording is covered by B-1 |

## 4. Verdicts (scoring-scientist)

The scoring-scientist read each finding against the code and the docs; the lead does not approve its own findings.

| Finding | Verdict | Severity | Moves numbers / rescore |
|---|---|---|---|
| B-0 | CONFIRMED | S5 | No |
| B-1 | CONFIRMED | S3 | No rescore; the statistic and the wording change (changelog, en + de) |
| B-2 | CONFIRMED | S3 | Yes: a model version, a rescore of 400 days for consenting accounts |
| B-3 | CONFIRMED | S2 | RYFT Age on read: its model version, weekly rows recomputed; `daily_scores.rhr` unchanged |
| B-4 | CONFIRMED | S2 | Yes: a model version (a marker in `details`), a rescore of 91 days, weekly rows recomputed |
| B-5 | CONFIRMED | S3 | No |
| B-6 | CONFIRMED | S4 | No |
| B-7 | CONFIRMED | S5 | No |
| B-8 | CONFIRMED | S3 | Only if the code changes: weekly rows of accounts in their 19th calendar year |
| B-9 | CONFIRMED | S5 | No |
| B-10 | CONFIRMED | S5 | No |
| B-11 | PLAUSIBLE (Fitbit's maximum heart rate not verified) | S4 | No (doc only) |
| B-12 | CONFIRMED | S5 | No (a block bootstrap later would need a RYFT Age model version) |
| B-13 | CONFIRMED (traced 100 → 101 → shown 100 → three misses → 90) | **S1** | The served `target_kg` only; nothing stored, no model version; a changelog line |
| B-14 | CONFIRMED | **S2** (raised from S3) | Yes: a model version, a rescore of days from 2026.11.3 for consenting adults, weekly rows rebuilt; with B-15 |
| B-15 | CONFIRMED | S5 | Yes, by minutes; in B-14's model version and rescore |
| B-16 | CONFIRMED (served from `cmd/api/days.go:367`) | S5 | The served tile by 0.1; a changelog line |
| B-17 | CONFIRMED (`RestingEstimateKcal` caps the share at 1) | S5 | Served only |
| B-18 | CONFIRMED (four notes) | S5 | No |

**Counts:** S1 1 · S2 3 · S3 4 · S4 2 · S5 9.

**Fixes that move stored numbers:** B-2; B-3 and B-4 (RYFT Age weekly rows, B-4 also daily rows); B-14 with B-15 (one
model version, one rescore, before `age.enabled` goes on); B-8 if the code changes. Served-only: B-13, B-16, B-17.
