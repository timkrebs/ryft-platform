# Metrics audit, part C: nutrition and coaching (RFT-173)

1 December 2026 · platform-lead · read-only audit of `origin/main` at `a629381` · method: the head-architect's plan
`docs/work/2026-12-01-metrics-audit/plan.md` (root repository), sections 2, 3 and 7.

Nothing that changes a number was changed. The pull request adds this file and four pinning tests, in two files, that pass today
(`internal/nutrition/score/doc_vectors_test.go`, `internal/energy/mifflin_test.go`). No production data was read:
synthetic vectors only. **The severities below are the lead's proposals; the verdict on each finding is the
scoring-scientist's** (its review is in the last section).

## How it was checked, and what could not be

- **Doc against code**: `docs/architecture/nutrition/09-…` and `10-…`, `SCORING.md` → Nutrition-to-Recovery, `API.md` →
  Nutrition, Nutrition-to-Recovery, Training-to-Nutrition coaching, against `internal/{nutrition,periodization,energy,evaluation}`
  and their callers in `internal/store` (`n2r*.go`, `coaching*.go`, `nutrition_meals.go`).
- **Independent vectors**: 54 vectors, worked by hand, run through the production functions (a throwaway harness,
  not committed) and recomputed **blind by Codex** from a `spec.md` copied from the docs or the source, never from the
  code (`task --fresh --effort high`, one round per spec). Result: **every vector that the documentation decides
  agrees** (quality 10/10, glucose 7/7, N2R budget, depot, baseline and tuning 21/21 where decided, Mifflin 2/2,
  load 4/4 for `acute_7d`, `chronic_28d_weekly` and `acwr`). Where Codex answered "undetermined by spec", the
  documentation leaves the rule out; those are findings (C-02, C-04, C-11, C-05).
- **Codex adversarial read**: one round, read-only, on the same docs and files; every hit was reproduced before it
  counts (section "Codex adversarial read").
- **Sources**: `WebFetch` was refused in this session for every agent (and reading `../docs/research` was refused
  outside `plattform/`), so no primary page, PDF or full text was opened. Sources were checked with `WebSearch`
  only: abstract-level quotes and secondary summaries. **Every source verdict below is "search-level"; a constant
  is "verified" only where an abstract quote was shown, and "not verified" otherwise.** A follow-up with fetch
  rights should read Chiuve 2012 Table 1, Thomas 2016 Tables 1–3, Loucks 2011, De Souza 2008, Plews 2012/2013,
  Pietilä 2018 and the two trials doc 10 cites.
- **Deviation from the method**: the blind specs could not be written to `/tmp` (write refused); they lived in an
  untracked `.audit-scratch/` in the worktree, and Codex starts in the repository root, so its blindness rests on the
  instruction "read nothing outside that directory" (its logs show it read only the two files).
- **Catalog**: the three curated BLS staples equal the BLS 4.0 extract (`scripts/etl/data/bls_4_0.csv`) in every
  nutrient they carry; 30 BLS rows sampled across the file agree with their energy by the EU factors
  (4/4/9, fibre 2, alcohol 7) in 29 of 30 (sauerkraut is off, likely organic acids, which the extract has no column
  for). USDA (21 staples, nutrients from FoodData Central at import) and Open Food Facts have no local copy and could
  not be fetched: **not verified against source**. The brief's 30-food comparison with the source records is
  therefore done for BLS only (against RYFT's committed extract, not the MRI workbook).

## Register

One row per served number. Class: P published formula, A adapted, H RYFT heuristic. "Search" = checked at
search level only. Verified by: H hand vector, CB Codex blind, CA Codex adversarial, S source.

| # | Number (where served) | Computed in | Class | Source | Pinned by | Doc | Verified by |
|---|---|---|---|---|---|---|---|
| 1 | Daily nutrient totals `nutrients[code].known_subtotal`, `complete` | `store/nutrition_meals.go:405–439` | arithmetic | — | store tests | API → Nutrition | H, CA |
| 2 | Item snapshot amounts (per nutrient, 6 dp) | `nutrition/calculate.go:177–240` | arithmetic | — | `TestCalculateSnapshots` | API → Saving a meal | H, CA |
| 3 | Portion grams / ml, density conversion | `nutrition/calculate.go:85–136` | arithmetic | USDA/BLS portion weights | `TestCalculateSnapshots` | API → Food selection | H |
| 4 | `FoodPortionSelection` kcal, protein, carbs, fat | `nutrition/selection.go:54–74` | arithmetic | — | `TestCatalogSelections…` | API → Food selection | H (C-13, C-14) |
| 5 | Catalog nutrients per 100 g / 100 ml / serving | `nutrition/importer/*.go`, `scripts/etl` | data | FDC, OFF, BLS 4.0 | `TestUSDAMapping`, `TestOFFMapping…`, ETL tests | `03-data-ingestion.md`, ETL README | BLS: extract (33 foods); USDA, OFF: not verified |
| 6 | Ten quality components, `quality_score` | `nutrition/score/quality.go:144–194` | A (AHEI-2010) | Chiuve 2012 (search) | `TestQuality*`, **`TestDocVectorsQuality`** (new) | 09 → Food quality | H, CB 10/10, S search |
| 7 | Meal glucose: baseline, peak, iAUC, end delta, sub-scores, score | `nutrition/score/glucose.go` | H | — | `TestGlucose*`, **`TestDocVectorsGlucose`** (new) | 09 → Glucose impact | H, CB 7/7 |
| 8 | Day `glucose_score`, `nutrition_score`, `chrononutrition_penalty` | `nutrition/score/quality.go:215–270` | H | — | `TestWeightedGlucose…`, new | 09 | H, CB |
| 9 | N2R `budget.energy_target_kcal`, `workout_minutes`, `workout_energy_kcal` | `score/strain_budget.go:67–150` | arithmetic | — | `TestN2RStrainAndExemptions` | 10 → Inputs | H, CB |
| 10 | N2R `budget.strain`, `carb_target_g` | `score/strain_budget.go:130–140` | A/H | Thomas 2016 (search) | `TestN2RStrainAndExemptions` | 10 (boundaries missing) | H, CB undetermined → C-02 |
| 11 | Refuel windows, `covered_carb`, `covered_sugar`, `net_sugar` | `strain_budget.go:100–122`, `ahei_dynamic.go:77–127` | H | not verified | `TestN2RQuickTurnaround…` | 10 (partly) | H → C-10 |
| 12 | `sweat_sodium_mg`, `sodium_exemption_mg` | `strain_budget.go:144–147` | H | not verified | `TestN2RStrainAndExemptions` | 10 | H, CB → C-17 |
| 13 | `fuel_multiplier`, tag `underfueled_high_strain` | `ahei_dynamic.go:129–139` | H | — | `TestN2R*` | none → C-10 | H |
| 14 | `omega_depot_mg`, N2R EPA+DHA points | `ahei_dynamic.go:29–53` | H | — | `TestN2RUnlockDepotAndFloor` | 10 (EWMA only) | H, CB → C-04 |
| 15 | `alcohol_g_kg`, `alcohol_penalty`, tag `alcohol_above_035gkg` | `autonomic_penalties.go:40–47, 100–111` | H | Pietilä 2018 not verified | `TestN2RAlcoholAndCaffeine` | 10 (cap only) | H → C-10 |
| 16 | `caffeine_bed_mg`, `caffeine_penalty`, tag `caffeine_bed_high` | `autonomic_penalties.go:49–51, 112–118` | H (first-order decay) | half-life ≈ 5 h (search) | `TestN2RAlcoholAndCaffeine` | 10 | H → C-10 |
| 17 | `late_meal_penalty`, tag `late_satfat_meal` | `autonomic_penalties.go:53–75` | H | — | `TestN2RLateCompositionAndCGM` | 10 (partly) | H → C-10, C-18 |
| 18 | `auto_penalty`, contextual `glucose`, `quality`, `n2r_score` | `n2r_engine.go:37–97`, `cgm_contextual.go` | H | — | `TestN2R*` | 10 | H |
| 19 | Effective `caffeine_half_life_h` | `n2r_engine.go:46–49`, `calibration.go:123–152`, `evaluation/calibrate.go:124–176` | H, statistics | — | `TestN2RMorningCalibrationAndGuidance`, **`TestDocVectorsCaffeineTuning`** (new) | 10 (N2R path only) | H, CB 6/6 → C-03, C-11 |
| 20 | `morning_biometrics` (mean, SD, CV, SWC, deltas, `change`) | `calibration.go:43–95` | A | Plews/Buchheit not verified | `TestN2RMorningCalibrationAndGuidance` | 10, API example | H, CB → C-12 |
| 21 | Guidance cards and their `targets` | `score/guidance.go` | H/A | not verified | `TestN2RMorningCalibrationAndGuidance` | 10 → guidance | H → C-15 |
| 22 | Plan `energy_target_kcal`, `protein/carb/fat_target_g`, `session_class`, `deficit_suspended`, `train_low` | `periodization/plan.go:80–144` | A/H | Thomas 2016, Helms 2014, Morton 2018, Careau 2021 (search) | `plan_test.go` | **none** (D271) | H → C-01, C-09 |
| 23 | Plan `fuel` (g/h, ratio, pre-race, rehydrate, sweat sodium) | `plan.go:146–180` | A | Thomas 2016, Rowlands 2015 (search) | `TestRecoveryConfoundersAndRaceFuel` | none | H → C-09 |
| 24 | `availability` (state, kcal/kg FFM, carbs g/kg, markers) | `periodization/availability.go:80–164` | A/H | Loucks 2003, IOC REDs 2023, Strock 2020 (search) | `TestFemaleSustainedLEASuspendsDeficit` | none (D271) | H → C-07, C-08 |
| 25 | Coaching `readiness`, `readiness_reasons` (HRV path) | `availability.go:55–70` | H | — | `checkin_test.go` | API | H → C-12 |
| 26 | `training_load` `acute_7d`, `chronic_28d_weekly`, `acwr`, `tsb` | `energy/adaptive.go:158–174` | A (ACWR) / H (`tsb`) | Gabbett 2016 not verified | `energy_test.go` | API (names, example), SCORING | H, CB 4/4 → C-05, C-06 |
| 27 | Resting energy (internal; feeds plan, net exercise, RMR ratio) | `energy/exercise.go:187–199` | P | Mifflin 1990 (abstract quote) | **`TestMifflinStJeorMatchesTheSource`** (new) | none | H, CB, S → C-20 |
| 28 | `net_exercise_kcal` (MET table, cycling work/GME) | `energy/exercise.go:119–184` | A/H | not verified | `TestCaloricTruth` | none | H → C-00 |
| 29 | Learned expenditure (`TDEE`, base, weight trend, confidence) | `energy/adaptive.go:47–155` | A | Wishnofsky/Hall (search) | `TestAdaptiveFilteringAndDampening` | none | H → C-09, C-21 |
| 30 | Evaluation: bias, APE, predicted/actual kg, `red_probability`, cohort Brier (operator) | `evaluation/calibrate.go:20–35`, `store/coaching_eval.go`, migration 0047 | statistics | — | `TestResidualAndPhysiologicalBounds` | API ("shadow score") | H → C-16 |
| 31 | Parameter updates: GME, tissue density, caffeine, alcohol, sweat rate and sodium | `evaluation/calibrate.go:51–176` | statistics/H | — | `TestResidualAndPhysiologicalBounds` | none | H → C-03 |

## Findings

Format per the plan, section 7. "Moves stored numbers": whether the proposed fix changes a value that is saved
(`nutrition.daily_energy_states.plan`, `nutrition.daily_biometric_baselines`, `nutrition.n2r_profiles`,
`nutrition.user_goal_profiles`, `nutrition.model_evaluation_logs`) or only one computed on read.

### S1 — a user sees a wrong number

**C-01 · The fat-loss plan's energy target lies above the estimated expenditure on training days, with
`deficit_suspended: false`.**
- *Doc / source*: D271 "Calorie reductions require sufficient availability evidence"; the plan's goal
  `FAT_LOSS_RECOMP` subtracts `min(500, 15 % × base)`; `deficit_suspended` says whether that deficit applies.
- *Code*: `periodization/plan.go:93–118`. After the deficit the target is raised to
  `max(kcal, (carb + protein) × 4 / 0.8, (carb + protein) × 4 + 0.6 g/kg × 9)`: the carbohydrate target of the session
  class (6 g/kg moderate, 8.5 key), the protein target (2.6 g/kg FFM) and the fat floor override the energy balance.
- *Evidence* (female, 70 kg, FFM 52 kg, base 1,994 kcal, availability GREEN, readiness OPTIMAL):

  | Day | Expenditure (base + net) | Maintenance used (base + 0.72 × net) | Target served | `deficit_suspended` |
  |---|---|---|---|---|
  | REST | 1,994 | 1,994 | **1,901** (deficit 93, not 299) | false |
  | MODERATE, 75 min, net 600 | 2,594 | 2,426 | **2,776** (+350 over maintenance) | false |
  | KEY, 100 min, net 900 | 2,894 | 2,642 | **3,651** (+1,009) | false |
  | Marathon goal, MODERATE | 2,594 | 2,426 | 2,730 (+304; no goal surplus) | — |

  The same floor gives every non-fat-loss goal a surplus on carbohydrate-heavy days. No test pins a green fat-loss
  training day (`plan_test.go` covers suspension and sick mode only).
- *Severity*: S1 proposed (a fat-loss user is shown a target above their expenditure while the plan says the deficit
  is on); at minimum S2 against D271's intent.
- *Fix*: fit the macros inside the energy target (protein first, fat to its floor, carbohydrate to what remains, with
  a floor that suspends the deficit explicitly and says so), or report the override (`deficit_suspended: true` with a
  reason). Document the plan formula.
- *Moves stored numbers*: **yes** — saved daily plans, the N2R budgets that read them (`n2r.go:279–283`), adherence in
  the evaluation rows.

### S2 — the code deviates from its documented formula or its cited source

**C-02 · N2R carbohydrate tiers follow training duration, not strain, and their boundaries are undocumented.**
- *Doc*: 10 → Inputs: "Carb targets are 3.5, 5, 8 and 10 g/kg by strain tier"; "Recorded workout strain … use 12 as
  the high threshold." The literature the numbers resemble (Thomas, Erdman, Burke 2016, search-level: 3–5 light,
  5–7 moderate ≈ 1 h/d, 6–10 high 1–3 h/d of moderate-to-high intensity, 8–12 very high) ties tiers to intensity and
  duration.
- *Code*: `score/strain_budget.go:130–139`: the tier is the union of workout minutes on the date (≥ 30 moderate,
  ≥ 75 high, > 150 or a gap < 10 h ultra), plus `highEndurance`; strain only gates the refuel windows and
  `highEndurance`. The JSON field is `budget.strain`.
- *Evidence* (70 kg, production function): B2 (two overlapping rides, strain 10, 90 min union) → `high`, 560 g; B7 (a
  75-minute walk at strain 5) → `high`, 8 g/kg = 560 g; B8 (a 151-minute hike at strain 8) → `ultra`, 10 g/kg = 700 g;
  B6 (60 min yoga, no energy) → `moderate`, 350 g. Codex, from the doc alone, reads the tier
  as strain-based and answers "undetermined by spec" for B2, B5, B6. The 10-hour turnaround differs from the 8 hours
  the source uses for rapid refuelling (search-level).
- *Severity*: S2 (deviates from the doc's wording and from the source the constants come from; boundaries
  undocumented).
- *Fix*: document the tier rule; weight duration by intensity (strain or HR reserve) before assigning high/ultra; say
  in the API that `budget.strain` is a load tier.
- *Moves stored numbers*: **yes** — carb target, fuel multiplier and with it `n2r_score` (stored nightly in
  `daily_biometric_baselines.n2r_score`).

**C-03 · Coaching accounts get their caffeine and alcohol settings from a second, undocumented calibration that
overrides doc 10's.**
- *Doc*: 10 → "The tuning pass … requires 14 paired observations, three repeat signals above 25 mg, and a Pearson
  correlation of at least 0.4 … Use a fixed five-hour reference for historical caffeine exposure. Each new eligible
  wake date can raise the effective input by 0.5 hours to 7.5 hours."
- *Code*: for a day with a coaching plan, `store/n2r.go:279–283` sets `CoachingHalfH` and `AlcoholSensitivity` from
  `user_goal_profiles`, and `score/n2r_engine.go:47–49` lets `CoachingHalfH` replace the effective value whenever the
  profile has none; `store/n2r_calibration.go:160–162` skips doc 10's tuning for these days. The coaching value comes
  from `evaluation.Recovery` (`evaluation/calibrate.go:124–176`, run daily by `store/coaching_eval.go:262–295`): a ridge
  fit over the last 30 evaluation rows, steps of ±0.125 h per pass, bounds **2.5–9 h** (and alcohol ±0.025 within
  0.8–1.5), decided by the sign of coefficients beyond ±0.03 with no correlation or significance gate. Its caffeine
  regressor is the saved `caffeine_exposure` (`coaching_eval.go:197, 264`), computed with the current setting, not the
  fixed five-hour reference: the input depends on the parameter it updates.
- *Evidence*: 21 nights in which caffeine lowers HRV move the setting 5 → 5.125 in one pass (`REC1`); after enough
  passes it can reach 9 h, above doc 10's 7.5 h ceiling, or fall below the 5 h default — which doc 10's rule never
  does.
- *Severity*: S2.
- *Fix*: one documented calibration: either document `evaluation.Recovery` (gates, bounds, exposure reference) or
  drop it for N2R and keep doc 10's rule for every account; feed it the fixed-reference exposure.
- *Moves stored numbers*: **yes** — `user_goal_profiles.caffeine_half_h`/`alcohol_sensitivity`, N2R penalties and the
  stored nightly `n2r_score`.

**C-04 · N2R scores EPA+DHA on a different scale from the Nutrition score, and doc 10 does not say so.**
- *Doc*: 09 → EPA plus DHA: 10 points at 250 mg (AHEI-2010, search-level: 250 mg/d = 10). 10 → the depot replaces the
  day's amount ("weights up to 14 calendar days with alpha = 2/15"); no other change is stated.
- *Code*: `score/ahei_dynamic.go:45–53`: 7 points at 250 mg, linear to 10 at 1,000 mg.
- *Evidence*: O1 (500 mg today only): Nutrition score component 10, N2R component **8**; 250 mg: 10 vs 7. Codex, from
  doc 10, cannot derive the N2R points at all.
- *Severity*: S2.
- *Fix*: document the 250/1,000 mg mapping with its source, or use doc 09's scale.
- *Moves stored numbers*: if the scale changes, **yes** (N2R quality and `n2r_score`).

### S3 — a text claims more than the computation carries

**C-05 · `tsb` is not Training Stress Balance, and `acwr` is served from a single session.**
- *Doc/source*: API names `acwr`, `tsb`; SCORING "coaching load (acute 7 d, chronic 28 d, ACWR, TSB)". Training Stress
  Balance as published (Coggan/Banister) is CTL − ATL with 42- and 7-day exponentially weighted daily loads.
- *Code*: `energy/adaptive.go:158–174`: `tsb = chronic_28d_weekly − acute_7d` (rolling sums, weekly units); `acwr`
  needs only 28 days of history, not 28 days of data.
- *Evidence* (Codex blind and production agree on the arithmetic): one 151.3 session after 27 empty days →
  `acwr 4.0`, `tsb −113.5`; under the published definition TSB would be −18.0. With 19 days of history `acwr` is null
  but `tsb −220` is still served. `acwr` matches the rolling-average ratio (Gabbett, not verified).
- *Severity*: S3 (known item 7 confirmed).
- *Fix*: rename in docs and copy ("weekly load balance"), or compute CTL − ATL; serve neither before 21–28 days with
  data, as `DailyScore.training_load` does.
- *Moves stored numbers*: no (computed on read).

**C-15 · Supplement advice with doses, and codes that read like a REDs diagnosis.**
- *Code*: `score/guidance.go:62–68`: after a "red" morning and a sleep latency ≥ 30 min the card adds "If you are
  considering a pre-sleep supplement, discuss alpha-lactalbumin or glycine as optional choices." with targets
  `optional_alpha_lactalbumin_g: 21`, `optional_glycine_g: 3`, 1–3 h before bed (sources not verified). Codes served
  to the app: `RED_RECOVERY_PROTOCOL`, availability `RED`, `LEA_GUARDRAIL_ACTIVE`, markers `low_measured_rmr`,
  `sustained_very_low_energy_availability`, `persistent_lnrmssd_suppression`, `falling_rhr_with_fatigue`
  (`availability.go`, `guidance.go:16`).
- *Why*: dosing a supplement is beyond a wellness score; "LEA", "RED" and the markers mirror the clinical REDs
  vocabulary, and API.md promises that "athlete-facing medical diagnosis … [is] outside this contract".
- *Severity*: S3.
- *Fix*: drop the supplement line and its doses (or move them behind a sourced, reviewed text); keep the codes but
  check that the app's copy for them is neutral (part D), and add a line to API.md that the markers are internal
  guardrail reasons, not findings.
- *Moves stored numbers*: no.

**C-16 · `red_probability` is not a probability.**
- *Code*: `store/coaching_eval.go:198–201` stores `1 − n2r_score/100` as `red_probability`; migration 0047:259 computes
  a Brier score from it for the operator cohorts. API.md: "The probability used in the evaluation is a shadow score."
- *Severity*: S3 (operator-facing).
- *Fix*: call it a score, or calibrate it before computing a Brier score.
- *Moves stored numbers*: column name only.

### S4 — a constant without a source or a label, or a metric without a pinned test

**C-00 · Net exercise energy is served and is not in the audit list.** `plan.net_exercise_kcal` and, for coaching
accounts, N2R's workout energy (`store/n2r.go:206–213`) come from `energy.Workout` (`exercise.go:119–184`): a MET
table per sport (strength 3.5/5, cycling 4 + 8 × HRR, running `1 + km/h / 1.05` capped 3–23, …), 1 MET ≈ 1 kcal/kg/h,
minus the resting share, or cycling work / GME 0.239. No doc, no source (the running line equals the ACSM running
equation as far as can be checked without a source: not verified). Fix: a SCORING section with sources.
Moves: no (documentation).

**C-06 · The coaching load adds power TSS and heart-rate TRIMP on one scale.** `energy/exercise.go:37–45`,
`store/coaching.go:484`. One hour at FTP is 100 TSS; one hour at 90 % HR reserve is ≈ 195 TRIMP (male constants).
A rider whose sessions alternate between power and heart rate gets an `acwr` that jumps with the source. Fix: one
scale (map TSS to TRIMP or keep two loads). Moves: no (on read).

**C-07 · Energy-availability thresholds without sources.** `availability.go:17–24`: optimal 40 (male) / 45 (female and
unspecified), severe 25 / 30 kcal/kg FFM, 7-day window, 8 and 14 consecutive windows, carbohydrate < 3 g/kg on
high-strain days. D271 calls them "app decision rules", which is the right label but sits in no user-facing doc.
Search-level: 30 is Loucks & Thuma 2003 (women, LH pulsatility); 45 appears in secondary sources only; male 40 is the
"balanced" arm of Koehler 2016, not a threshold; male 25 has no source found; the IOC REDs consensus 2023 says male
thresholds are "even less understood" and argues against fixed cut-offs; no source found for 3 g/kg. Known item 6:
sources now named as far as they exist. Fix: a coaching section in SCORING with each value, its source or "RYFT
heuristic". Moves: no.

**C-08 · The RMR-ratio marker applies a 0.90 cut-off to Mifflin-St Jeor.** `availability.go:150`,
`store/coaching.go:516–518`. Search-level: Strock et al. 2020 (women, n = 217) found 0.90 best for Harris-Benedict and
Cunningham 1980, 0.92–0.94 for others, "not universal across RMR estimation methods"; Mifflin was not evaluated. Fix:
use the equation the cut-off was validated for, or label 0.90 as a heuristic. Moves: a RED state can change
(saved plans) — **yes** if the equation changes.

**C-09 · The coaching plan's constants have no doc.** Protein 1.8 / 2.0 g/kg, 2.6 g/kg FFM in a deficit; carbohydrate
per session class 3.5 / 4.5 / 6 / 8.5 / 9 / 11 (9 recreational); fat ≥ 20 % and ≥ 0.6 g/kg; deficit 15 % capped at 500;
surplus 10 %; compensation 0.72; deficit block at −1.4 % of mass over 14 days; fuelling 30–60 g/h (60–150 min),
60–90 g/h beyond, 120 g/h gut-trained, 60 g/h under 60 kg, 1:0.8; pre-race 1–4 g/kg; rehydrate 150 %; prior
expenditure RMR × 1.35; tissue 7,700 kcal/kg; weight EWMA 0.10; ±100 kcal/day; ±40 % of the prior. Search-level: 0.72
matches Careau 2021 (28 % compensated); 2.6 is inside Helms 2014 (2.3–3.1 g/kg lean mass); 1.8 and 2.0 sit above
Morton 2018's ≈ 1.6 plateau; daily carbohydrate and fuelling ranges inside Thomas 2016; 1:0.8 matches Rowlands 2015;
−1.4 %/14 d equals Garthe 2011's 0.7 %/week; 120 g/h exceeds the 90 g/h of Jeukendrup's guidance; 7,700 kcal/kg is
Wishnofsky's static rule that Hall 2008 and later consensus reject for long horizons. Fix: document each with its
source or "RYFT heuristic". Moves: no.

**C-10 · N2R penalty and budget constants that doc 10 does not list.** Alcohol: 8 points per 0.35 g/kg plus 10 per
0.5 g/kg above, × 1.15 female, timing `max(0.55, 1 − 0.06 × h)`, cap 25; caffeine: penalty from 25 mg residual,
15 points at 125 mg; late meal: `24 × ((4 − h)/4)^1.3 × kcal/target × (1 + 0.5 × sat-fat share + 0.4 × sugar
share)`, cap 12, strength-day exemption `0.7 × min(40, protein) × 4`; fuel multiplier 0.85–1 between 50 % and 75 %
adequacy; refuel budgets 0.5 / 1.0 / 1.5 g/kg and 1.2 g/kg/h × 4 h; guidance targets (0.8–1.2 g/kg carbohydrate,
0.2–0.4 protein, 1.5 L per kg lost, caffeine 9 h / 13 h cut-offs, 30–40 g protein). Doc 10 says only that "the
calibration values are a versioned product model". Fix: list them with "RYFT heuristic" or a source. Moves: no.

**C-11 · The caffeine tuning accepts a chance association (known item 5 confirmed).** `calibration.go:123–152`.
r = 0.4 at n = 14 gives t = 1.51 (df 12), one-sided p ≈ 0.08; the test reruns on every new wake date over a sliding
30-day window and two outcomes (lnRMSSD or RHR), and the setting only ever rises and persists
(`n2r_profiles.calibrated_half_life_h`). No confounder (alcohol, late meals) enters, although doc 09 → Integration
asks for it. Vectors C1–C6 match doc 10 exactly (Codex 6/6), so the rule is implemented as documented; the rule is
the finding. Fix: require a stronger gate (e.g. a pre-registered test with a corrected threshold), allow it to come
down, adjust for alcohol. Moves: **yes** (stored effective half-life, penalties).

**C-12 · The SWC multiplier and the change categories are not documented, and the readiness trigger is very
sensitive.** `calibration.go:10–15, 70–94`: SWC = 0.2 × the within-person SD of the seven prior ln(RMSSD), categories
at 1 / 3 / 6 SWC; doc 10 gives neither (Codex infers 0.2 only from the API example). Plews/Buchheit's practice
(0.5 × SD or CV, 7-day rolling averages) could not be verified. Vector M1 (SD 0.062): SWC 0.012, so a single morning
1.3 % lower in ln units (≈ 5 % in RMSSD) is "minor", and `periodization.Readiness` (`availability.go:63`) calls
`AUTONOMIC_FATIGUE` on one morning ≤ −1 SWC with a rising CV. Fix: document; consider the rolling average and a
larger multiplier. Moves: yes for stored `change` and readiness-driven plans.

**C-13 · Two carbohydrate definitions are served as one.** USDA's `carbohydrates_total` (by difference, fibre
included) and BLS/OFF's `carbohydrates` (available) are kept apart at import (`03-data-ingestion.md`, ETL README) but
merged on the way out: `selection.go:62–66` (`carbs_g`), `score/ahei_dynamic.go:70–75` (N2R adequacy),
`store/coaching.go:219` (coaching intake). Apple per 100 g: USDA 13.81 g, BLS 11.7 g. A diary mixing sources sums
both against g/kg targets. Fix: serve available carbohydrate (USDA: total − fibre) or say which one `carbs_g` is.
Moves: yes for N2R adequacy and adherence.

**C-14 · kJ-only items are handled three ways.** The scores convert `kJ / 4.184` (`quality.go:73–79`, documented);
the coaching intake reads `energy_kcal` only (`store/coaching.go:218, 223`), so one kJ-only item makes the day's
intake null and drops it from energy availability and the learned expenditure; the selection preview has no `kcal`
(`selection.go:61`). Fix: one energy accessor. Moves: yes (coaching days regain intake).

**C-20 · Resting energy outside the source.** `exercise.go:187–199`: the −78 offset for an unspecified sex is RYFT's
midpoint (known item 3; Codex: "undetermined by source"); the equation is applied from age 18, while the source sample
was 19–78; age is `year − birth year`, up to a year high. Fix: label the midpoint as a RYFT heuristic in SCORING.
Moves: no.

### S5 — notes

- **C-17** The default sweat model (0.8 L/h × 900 mg/L) applies to every activity: 60 minutes of yoga raises the
  sodium optimum by 720 mg (vector B6).
- **C-18** Timing edges: a meal at 00:30 is on the next local date and never "after 21:00"; a meal after the measured
  sleep onset is not late for the Nutrition score (`quality.go:264–267`) but gets the maximum timing weight in N2R
  (`hoursToBed` clamps to 0, `autonomic_penalties.go:38`), while caffeine after the expected bedtime is left out of
  the residual; alcohol uses the last drink's time for the whole day's grams.
- **C-19** Glucose edges: a meal eaten while glucose falls from an earlier meal takes that tail as its baseline and can
  score 100 (G2's second meal: baseline 132.5, peak −7.5); a window cut at 60 minutes scores recovery 0;
  `ValidGlucose` accepts up to 10,000 mg/dL.
- **C-21** The weight trend starts at the first weigh-in of the 45-day history, so in the first weeks of an account the
  14-day trend change lags (15 days at −0.1 kg/day: trend −0.71 kg against −1.4 kg) and the learned expenditure is
  low; it settles once the history is longer than the EWMA's warm-up.
- **C-22** BLS energy in kJ is computed with the EU kJ factors, so its kJ/kcal ratio is 4.11–4.25 (1,691 of 7,140 rows
  differ from 4.184 by more than rounding); the kJ-only fallback `kJ / 4.184` can differ from the label's kcal by up
  to ≈ 1.6 %.

## Codex adversarial read

One read-only round (Codex, effort high, `a629381`): about 45 hits. A hit counts only once it is reproduced:
"run" = a throwaway harness against the production function, "read" = the cited lines were read and the arithmetic
redone by hand. Hits that were neither run nor read are listed as not reproduced and do not count.

**Confirms existing findings**: C-01 (KEY day 3,651 kcal with `deficit_suspended: false`, identical figure), C-03
(the coaching ridge can also move caffeine *down*, 5 → 4.875 h, and an explicit setting reaches 12 h), C-05/C-06 (on
enrolment 45 zero days are synthesised, so one session of 100 gives `acwr 4.0`, `tsb −75`; TSS and TRIMP summed),
C-13, C-14 (a kJ-only item voids the coaching day's intake), C-15 (extended below), C-16 (`predictions` = `count(*)`
counts null-N2R rows), C-18 (a 600 kcal meal one hour *after* a 22:00 bedtime gets 7.2 late-meal points: run).

**New, reproduced**

**C-23 · Any two workouts less than 10 hours apart make the day "ultra".** *Code*: `score/strain_budget.go:91–97,
133`: `quick` is set for every workout on the date before the refuel-eligibility test. *Evidence* (run, 70 kg): two
10-minute walks 9 h apart → `ultra`, carbohydrate target **700 g**; the same walks 10 h apart → `low`, **245 g**.
Doc 10 states the sub-10-hour rule for qualifying sessions. *Severity*: S1 proposed. *Fix*: apply the turnaround only to
workouts that open a refuel window. *Moves*: **yes** (carb target, fuel multiplier, `n2r_score`).

**C-24 · Coaching enrolment removes strength evidence from N2R.** *Code*: `store/n2r.go:196–213` replaces the day's
workouts with reconciled ones; `wearables/workouts.go:149` (`Model()`) drops `MuscularLoad`, so `intense()` no longer
sees a strength session (`strain_budget.go:59`). *Evidence* (read): a 60-minute strength session, muscular load 13, no
strain, 70 kg: 35 g refuel allowance before enrolment, 0 g after; the strength-day late-meal exemption goes too.
*Severity*: S2. *Fix*: carry `MuscularLoad` through `Model()`. *Moves*: **yes**.

**C-25 · Unknown intake is scored as zero or as a partial subtotal.** *Code*: `score/n2r_engine.go:52–59`,
`ahei_dynamic.go:129–139`, `autonomic_penalties.go:53–75`. The fuel multiplier and `underfueled_high_strain` use the
known kcal subtotal with no completeness check (carbohydrate has one, energy does not); with no meals at all on a high
day the response shows `logged_kcal 0`, `fuel_multiplier 0.85` and the tag. The saturated-fat tag divides by known kcal
only: 200 kcal + 3 g saturated fat plus an item of unknown energy → 13.5 %, tagged (run). *Severity*: S2.
*Fix*: withhold the multiplier, the tag and the late-meal fractions when energy is incomplete. *Moves*: **yes**.

**C-26 · Learned expenditure moves on unconfirmed evidence and restarts after one missing forecast.** *Code*:
`energy/adaptive.go:117–150` counts credible intake whether or not it is confirmed (`Confidence` is only reported);
`store/coaching.go:541` passes `prev = 0` when yesterday's frozen row is missing, so `Learn` restarts from the prior.
*Evidence* (read): 14 days at 2,500 kcal, none confirmed, flat weight: 2,000 → 2,100 with confidence 0. *Severity*:
S2. *Fix*: gate the update on confirmed days; fall back to the latest frozen forecast. *Moves*: **yes** (saved plans).

**C-27 · The coaching calibrations read their inputs loosely.** *Code*: `store/coaching_eval.go:194–264`,
`evaluation/calibrate.go:51–83, 124–230`. Missing exposure enters the ridge fit as 0, and exposure is the value saved
with the forecast (a 23:00 coffee after a 22:00 projection counts as 0 mg); one outcome with 14 rows can move a
parameter (alcohol 1.000 → 1.025 on RHR alone); the density learner multiplies an old predicted/actual ratio by the
*current* density (a forecast at 7,700 that implies 8,556 votes for 9,444 once density is 8,500); 14-day residuals
overlapping by 13 days count as 21 independent samples. *Evidence*: read. *Severity*: S2 (with C-03). *Fix*: part of
C-03's single documented calibration. *Moves*: **yes**.

**C-28 · Rehydration volumes from unchecked masses and modelled sweat.** *Code*: `periodization/plan.go:171–176`,
`plan.go:203–219`, `store/coaching.go:560–563`. Pre and post mass are each checked to 25–350 kg but not against each
other: 350 → 25 kg gives **487.5 L**; with a measured 2 kg loss the volume is 3 L but sodium stays at the modelled
1,080 mg; with no weigh-in 1.8 L is served from the default sweat rate. *Evidence*: read. *Severity*: S3 (a number
that reads as a measurement). *Fix*: bound loss to a share of body mass, label modelled values. *Moves*: yes
(saved plans' fuelling block).

**C-29 · A perfectly flat RMSSD series is labelled "moderate".** *Code*: `score/calibration.go:65–92` divides by any
positive SWC. *Evidence* (run): seven nights at 25 ms and today 25 ms → SD 4.8e-16, SWC 9.6e-17, `change: moderate`.
*Severity*: S3. *Fix*: an SWC floor (measurement resolution). *Moves*: yes (stored `change`).

**C-30 · Partial diaries can unlock a deficit; a fasting flag erases known carbohydrate.** *Code*:
`periodization/availability.go:79–110` ignores `intake_complete` (the 50 %-of-median rule only);
`store/coaching.go:455–459` sets kcal *and* carbohydrate to 0 when fasting and kcal is unknown, even when carbohydrate
was logged. The window streaks need 14 and 20 calendar days for "8" and "14" windows, which the API does not say.
*Evidence*: read. *Severity*: S3. *Fix*: require confirmed days for GREEN under a deficit; keep known macros.
*Moves*: yes.

**C-31 · The 45-minute boundary.** `strain_budget.go:99, 102`: high-endurance uses `≥ 45`, the refuel window `> 45`.
Run: a 45:00 run at strain 12 → `high`, allowance **0 g**; 45:01 → 70 g. S4. Moves: yes (small).

**C-32 · Date and clock edges** (read; S4, moves: yes where noted). An expired `next_workout_start_at` is dropped
for every date once the clock passes it, rewriting yesterday's allowance (`n2r.go:163`); the energy calibration parses
the race date in UTC while the plan uses the account zone (`coaching_eval.go:285` vs `coaching.go:545`); a planned
session's energy drops to 0 at its start time if nothing has synced (`coaching.go:554`); a date's targets depend on the
requested range through the 45-day lookback (`coaching.go:405`, `n2r.go:168`). Not run: the DST examples
(Santiago, Berlin).

**C-33 · Doc gaps** (S4, moves: no). The N2R blend `0.7 × quality × fuel + 0.3 × CGM − penalty` (77.6 for 80 / 0.85 /
100 / 0, by hand), the omega normalisation (0 mg today + 1,000 mg yesterday → 464.29 mg: run), the sugar inference when
`sugary_drink` is missing (`quality.go:124–140`: read), and the coaching cards that the guidance endpoint prepends to
doc 10's six rules (`n2r_guidance.go:33`) are not in the docs.

**C-34 · Catalog and portion edges** (read; S5). The calculator picks each nutrient's reference independently, quality
first (`calculate.go:162–188`), so one item can mix two sources' profiles; snapshots round to 6 decimals while the
catalog keeps 9 (`calculate.go:207`, `catalog.go:111–133`), so a tiny positive can become a stored 0. The OFF
adapter's missing ethanol, the per-volume cap, the importer's kJ-only plausibility skip, the last-used selection edges
and the export example were not read: **not reproduced**.

**C-15 extended** (claim): `AUTONOMIC_FATIGUE` on one morning at −1 SWC with any CV rise, `ACUTE_LIFESTYLE_SUPPRESSION`
from a late-meal tag, `LEA_SUBCLINICAL_CARB_BOOST` with energy availability above the optimum, and caffeine-card targets
(25–50 mg residual) served with no caffeine logged (`availability.go:54`, `guidance.go:36–73`: read).

**Not reproduced, not counted**: one wake day mixing providers (`n2r_calibration.go:17`), native-only nights never
queued (needs the migration's SQL and a database), the strict-25 % boundary (the code rounds to 6 decimals as for the
quality gate: a documentation nit), sparse CGM traces (follow the documented trapezoid rule).

**What Codex found that the first pass missed**: C-23 to C-30 (C-23 is the largest: a 455 g swing from two short
walks), and the C-01 mechanism stated as "`deficit_suspended` records only the gating decision".

## Verdict (scoring-scientist)

The scoring-scientist re-read every cited line on `a629381` (read-only). C-01's plan arithmetic and C-11's t-value
were recomputed by hand; the C-12 rates are an analytic estimate (no simulation was run). This verdict sets the
severities; where it differs from the proposal above, the verdict stands.

| ID | Proposed | Verdict | Agreed severity | One-line reason |
|---|---|---|---|---|
| C-00 | S4 | Confirmed | S4 | MET table served with no doc and no source |
| C-01 | S1 | Confirmed | **S1** | 1,901 / 2,776 / 3,651 reproduced; the `(carb+protein)·4/0.8` floor binds above maintenance and the flag stays false; no doc or D-entry covers it; the floor scales with mass, so weight feedback can't correct it, and it inflates the N2R target, so the fuel multiplier penalises eating to the goal |
| C-02 | S2 | Confirmed, reframed | S2 | Doc 10 never defines "strain tier", so an undefined rule rather than a contradiction; a 75-min walk still gets 8 g/kg and the fuel multiplier, far outside intensity-based tiers |
| C-03 | S2 | Confirmed | S2 | Undocumented ridge (±0.125 h, 2.5–9 h, no gate) replaces doc 10's rule; exposure computed with the parameter it updates; D271 only says "bounds parameter changes" |
| C-04 | S2 | Confirmed | S2 | Same component, two scales (7 vs 10 points at 250 mg); AHEI-2010 gives 10 |
| C-05 | S3 | Confirmed | S3 | `tsb` is a rolling-sum difference, not CTL − ATL; API.md's own example serves `acwr 4.0` from one session |
| C-06 | S4 | Confirmed | S4 | 1 h at FTP = 100 TSS vs ≈ 195 TRIMP |
| C-07 | S4 | Confirmed | S4 | D271 labels them app rules; no user-facing doc does |
| C-08 | S4 | Confirmed | S4 | Fix is the label; don't switch equations without data |
| C-09 | S4 | Confirmed, nuance | S4 | 1.8–2.0 g/kg sits inside Morton's CI (upper ≈ 2.2); 120 g/h has trial support for gut-trained athletes: document, don't change |
| C-10 | S4 | Confirmed | S4 | Constants missing from doc 10 |
| C-11 | S4 | Confirmed | S4 | Implemented exactly as documented (t = 1.51, one-sided p ≈ 0.08), ratchet documented too: a method finding |
| C-12 | S4 | Confirmed, **raised** | S3 | On a stable series ≈ 85 % of mornings reach ≥ 1 SWC (0.2·SD); `AUTONOMIC_FATIGUE` fires ≈ 1 morning in 5 from noise and switches the plan to protective |
| C-13 | S4 | Confirmed | S4 | Fibre-inclusive and available carbohydrate summed against g/kg targets |
| C-14 | S4 | Confirmed | S4 | `count(kcal)=count(*)`: one kJ-only item voids the day |
| C-15 | S3 | Confirmed | S3 | Supplement doses are outside wellness scope; removing the `targets` keys needs an API.md changelog entry |
| C-16 | S3 | Confirmed | S3 | `1 − n2r/100` isn't calibrated; operator-facing |
| C-17 | S5 | Note | S5 | Default sweat model is documented |
| C-18 | S5 | Note | S5 | Full weight for a meal after expected bedtime is defensible (the user was awake) |
| C-19 | S5 | Note | S5 | Baseline follows the documented rule; the 10,000 mg/dL bound is loose |
| C-20 | S4 | Confirmed | S4 | The −78 midpoint needs a "RYFT heuristic" label |
| C-21 | S5 | Note | S5 | EWMA warm-up, damped by ±100 kcal/day |
| C-22 | S5 | Note | S5 | ≤ 1.6 % |
| C-23 | S1 | Confirmed | **S1** | `quick` is set for any workout before the qualifying test; doc 10 ties the rule to the qualifying workout; also fires via `next_workout_start_at` after any short workout; "ultra" brings the 0.85 multiplier, the tag and a lower stored `n2r_score` |
| C-24 | S2 | Confirmed, partly overstated | S2 | Dropping `MuscularLoad` loses the strength refuel window; the late-meal exemption survives (`Sport()` → "strength"). Also: partner workouts carry strain 0, and "hiking" → "walking" drops out of `endurance()` |
| C-25 | S2 | Partly | S3 | Doc 10 lets known energy count toward underfuelling and the score is gated at 30 %; what remains: tag and multiplier served with zero meals, saturated-fat share over known kcal only (`late_satfat_meal` is a readiness confounder and can keep a fat-loss deficit) |
| C-26 | S2 | Partly | S2 (restart) / S4 (gate) | `prev = 0` restarts from the prior and the next frozen row saves the reset (learned 2,600 → ≈ 2,100, then re-learned at 100 kcal/day); using unconfirmed intake is an undocumented design choice, not a deviation |
| C-27 | S2 | Confirmed | S2 (fold into C-03) | Missing exposure enters as 0; 21 overlapping residuals treated as independent |
| C-28 | S3 | Confirmed | S3 | Pre and post mass never checked against each other |
| C-29 | S3 | Confirmed, lowered | S4 | Needs 7 identical RMSSDs; a one-line floor fixes it |
| C-30 | S3 | Partly rejected | S4 | Partial diaries lower availability (toward YELLOW/UNKNOWN), so they can't unlock GREEN or a deficit; zeroing carbs on a fasting day is conservative; what remains is the undocumented window-streak rule |
| C-31 | S4 | Confirmed | S4 | `≥ 45` vs `> 45` |
| C-32 | S4 | Confirmed (read) | S4 | DST cases not run |
| C-33 | S4 | Confirmed | S4 | Doc gaps |
| C-34 | S5 | Note | note | Partly not reproduced |

- **Fix first: C-23, then C-01.** C-23 is a one-line gate (set `quick` only for workouts that open a refuel window)
  with a calibration test for two short walks 9 h vs 10 h apart. C-01 needs a product decision; the honest minimum is
  to fit the macros inside the energy target and, when the carbohydrate floor must win, serve
  `deficit_suspended: true` with an additive reason (API.md change), plus a green fat-loss training-day test.
- **N2R 1.0.0 → 1.1.0, one bump for the bundle:** C-23, C-02, C-24, C-25, C-31, C-29, C-13, and C-04 if the scale
  changes; `changelog.json` (en + de), doc 10 and SCORING. `scripts/rescore_all.sh` has no nutrition scope, so the
  stored nightly `daily_biometric_baselines.n2r_score`/`change` need a re-run path written before merge.
- **Coaching (`coachingModelVersion` 1.0.0) → 1.1.0:** C-01, C-26 (restart), C-03 + C-27 (one documented calibration
  with the fixed 5 h exposure; clamp stored `caffeine_half_h` into the documented range), C-12 (rolling mean, larger
  multiplier), C-28, C-30's docs. Plans frozen under D295 stay as served: forward only; evaluation rows keep their
  `model_version`.
- **Nutrition Score 1.0.0:** no bump needed by this audit (only if the C-19 glucose bound is tightened).
- **Wording only, no bump, can ship now:** C-15 (with an API changelog entry), C-05, C-16, and the documentation in
  C-00, C-07, C-08, C-09, C-10, C-12, C-20, C-33.

**Final counts (agreed severities, 35 findings C-00–C-34):**
- S1 2: C-01, C-23.
- S2 6: C-02, C-03, C-04, C-24, C-26, C-27 (C-27 to be fixed with C-03).
- S3 6: C-05, C-12, C-15, C-16, C-25, C-28.
- S4 15: C-00, C-06, C-07, C-08, C-09, C-10, C-11, C-13, C-14, C-20, C-29, C-30, C-31, C-32, C-33.
- S5 6: C-17, C-18, C-19, C-21, C-22, C-34.

The severities in the "Findings" section above are the first-pass proposals; this table supersedes them.

## What moves stored numbers if fixed

C-01, C-02, C-03, C-04 (if the scale changes), C-08 (if the equation changes), C-11, C-12, C-13, C-14, and from the
Codex round C-23 to C-32. Each needs the
owner's decision, a model version for the scores it touches (N2R `1.0.0`, Nutrition Score `1.0.0`) and a changelog
text. Wording-only fixes that can go at once: C-05 (docs and copy), C-15, C-16, and the documentation in C-00, C-07,
C-09, C-10, C-12, C-20.
