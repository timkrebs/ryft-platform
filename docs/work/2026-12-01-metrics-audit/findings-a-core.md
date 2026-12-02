# Metrics audit, part A: the core scores (RFT-173)

1 December 2026 · platform-lead · read-only audit of `origin/main` `a629381` · method: the head-architect's plan
`docs/work/2026-12-01-metrics-audit/plan.md` (root repository), sections 2, 3 and 7. **Nothing that computes a number is
changed by this pull request.** Verdicts on each finding: scoring-scientist (column *Verdict*).

Evidence lives next to this file: `codex-a-core/<metric>/spec.md` and `vectors.json` (the blind recomputation's
input, written from the docs, not the code), `codex-a-core/comparison.md` (Codex's results against the production
functions), `codex-a-core/adversarial.md` (Codex's read of docs against code, each hit reproduced or rejected).

## Summary

| Severity | Count | Findings |
| --- | --- | --- |
| S1 · a user sees a wrong number | 1 | A-07 |
| S2 · code deviates from its documented formula or cited source | 9 | A-01, A-02, A-03, A-04, A-05, A-09, A-22, A-24, A-25 |
| S3 · a text claims more than the computation carries | 5 | A-10, A-14, A-16, A-23, A-26 |
| S4 · a constant without a source or label, or a metric without a pinned test | 5 | A-06, A-12, A-17, A-27, A-28 |
| S5 · a note | 17 | A-08, A-11, A-13, A-15, A-18, A-19, A-20, A-21, A-29, A-30, A-31, A-32, A-33, A-34, A-35, A-36, A-37 |

Severities after the scoring-scientist's verdicts (each finding's *Verdict* line): A-07 raised from S2 to S1 (a
phone-only user is served a recovery and readiness from time in bed alone); every other severity as proposed. A-22 to
A-37 come from the adversarial read (25 hits reproduced; #34 joined A-09, #40 joined A-05).

**Fixes that would move stored numbers** (each needs the owner's decision, a model version, a changelog text and a
rescore): A-01 (b) (sex-specific strain coefficients), A-05 (a) (debt and planner by calendar night), A-07 (an
in-bed-only night stops producing a recovery and readiness), A-08 (one rounding per night), A-09 (wall-clock night
and nap windows, and the day from `DayStartIn` on skipped-midnight days), A-10 / A-24 (one baseline window: calendar
or rows with data), A-22 (sources per local hour, a sample to one hour), A-23 (one source per night for the overnight
signals), A-25 (heart-zone interval clipped at an average-only workout), A-30 (a zero resting HR as missing), A-31
(the details' night window only with sleep), A-33 (overlapping same-source segments unioned), A-34 (the learned
base's edge night). The scoring-scientist's order: A-07, then A-24 with A-05 and A-10 (one calendar window), then
A-23; the rest with the next model change that touches their code. Everything else is wording, a doc line or a test.

**Section 6 of the plan, items for part A:** 1 confirmed (A-01: 14.4 male vs 15.3 female, recomputed by hand, by
Codex blind and by the production function); 2 confirmed (A-02); 3 confirmed for the TRIMP midpoint (A-12; the
resting-energy −78 is part B/C's); 7 confirmed (A-14); 8 confirmed and wider than stated (A-07).

## The register

One row per served number of part A. *Class*: P published formula, A adapted, H RYFT heuristic. *Verified by*:
hand (the lead's arithmetic), blind (Codex from the docs, `comparison.md`), prod (the production function on the same
vectors), source (the primary source read; "abstract" when only its abstract or index entry could be fetched; "not
verified" when it could not be read; the papers in `../docs/research/` could not be read from this session).

| Served number | Computed in | Class | Source | Pinned by | Doc | Verified by | Findings |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Source per hour (HR, steps, energy) and per night (sleep) | `scoring/sources.go` `DedupSources`, `DedupSleepSources` | H | — | `TestDedupSources*`, `TestDedupSleepSourcesCountsANightOnce`, `sources_fixtures_test.go` | SCORING → Several sources | hand | A-19, A-22 |
| `workouts.duplicate_of`, `also_recorded_by`, `details.workouts` | `scoring/workout_dups.go`, `scoring/workoutdup` | H | — | `TestCrossSource*`, `TestSameWorkout*`, `TestFoldClusters*`, engine tests | SCORING → Workouts | hand (rules read against the doc) | — |
| `hrv_baseline_ms`, `rhr_baseline` | `algorithms.go` `NewBaseline`, `HRVBaselineMS`, `RHRBaseline` | A (log-space HRV) | — | `TestHRVBaselineIsGeometricMean`, `TestBaselines` | ARCHITECTURE → Baselines | hand, blind, prod (R1) | A-06, A-10, A-23, A-24, A-27 |
| `baseline_days`, `baseline_hrv_days`, `baseline_rhr_days`, `calibrating`, `calibrating_reason` | `calibrating.go`, `compute_steps.go` `calibration` | H | — | `calibrating_test.go` (every reachable state), engine tests | SCORING → Calibrating | hand, blind, prod (C1–C9) | A-07 (W), A-24 |
| `recovery`, `details.recovery` | `algorithms.go` `Recovery` | H | — | `TestRecoveryAtBaselineIsMid`, `TestRecoveryRespondsToHRV`, `TestRecoveryCalibratingWithShortHistory`, `TestRecoveryNoData` | ARCHITECTURE → Recovery; science page | hand, blind, prod (R1–R8) | A-06, A-07, A-23, A-29 |
| `readiness`, `details.readiness_penalty`, `state` | `algorithms.go` `Readiness`, `ReadinessPenalty`, `ReadinessState`; `compute_steps.go` `readinessOf` | H | — | `TestReadiness`, `TestReadinessState`, `TestReadinessOf` | ARCHITECTURE → Readiness; API `readiness`, `state` | hand, blind, prod (R1–R9) | A-07, A-18 |
| `strain`, `details.trimp`, `hr_minutes`, `zone_minutes`, `DayDetail.strain` | `algorithms.go` `Strain`, `StrainFromTRIMP`; `compute_steps.go` `strainScore` | A (Banister) + H (floor, scale) | Banister TRIMP: Morton, Fitz-Clarke, Banister 1990, *J Appl Physiol* 69:1171 — citation verified, coefficients **not verified** (secondary sources only) | `TestStrainScale` (bands), `TestStrainIgnoresGaps`, `TestHRRZoneBoundaries`, golden files; **new** `TestStrainCalibrationSentences` | ARCHITECTURE → Strain; science page | hand, blind, prod (S1–S9) | A-01, A-02, A-03, A-17, A-22, A-29, A-30 |
| Workout `strain`, `trimp`, `zone_min` | `compute_steps.go` `workoutLoad`, `algorithms.go` `LoadFromAverage` | A + H | as strain | `TestWorkoutLoad`, `TestLoadFromAverageCreditsOneZone`, `TestStrainFromAverageMatchesIntegration` | ARCHITECTURE → Strain detail | hand, blind, prod (S8, S10) | A-04, A-22, A-29 |
| `User.max_hr` (estimated) | `maxhr.go` `EstimatedMaxHR` | P | Tanaka, Monahan, Seals 2001, *JACC* 37:153 — **abstract** (208 − 0.7 · age, one equation for men and women) | `TestEstimatedMaxHR` | SCORING → Max heart rate | hand, blind, prod (M1, M2), source | A-11, A-26 |
| `sleep_actual_min`, `SleepSummary.total_min`, `in_bed_min`, stage minutes | `algorithms.go` `SummarizeSleep`, `sleep.go` `InBedMinutes`, `SplitDay` | H | — | `TestSleepSummaryAndNeed`, `TestSleepFallbackWithoutStages`, `TestInBedMinutes`, `TestSplitDay` | ARCHITECTURE → Sleep; API `SleepSummary` | hand, blind, prod (P3, Q2, Q3) | A-07, A-08, A-09, A-31, A-33 |
| `nap_min`, `sleep_need_nap_min` | `sleep.go` `NapMinutes`, `SplitNight` | H | — | `TestNapMinutes`, `TestSplitNightKeepsTheNightAndTakesTheMorningNap` | SCORING → Sleep | hand, blind, prod (Z1) | A-09 |
| `sleep_need_min` and its terms | `sleep.go` `SleepNeedParts` | H | — | `TestSleepNeedParts`, `TestSleepNeedStep` | ARCHITECTURE, SCORING → Sleep; API | hand, blind, prod (N1, N2) | A-05 |
| `sleep_debt_min` | `algorithms.go` `SleepDebt`, `sleep.go` `SleepDebtFrom` | H | — | `TestSleepSummaryAndNeed` (three nights, no gap), `sleep_upgrades_test.go` | ARCHITECTURE → Sleep; API `sleep_debt_min`; science page | hand, blind, prod (D1–D5) | **A-05**, A-24 |
| `sleep_performance` | `algorithms.go` `SleepPerformance` | H | — | `TestSleepSummaryAndNeed` | ARCHITECTURE → Sleep | hand, blind, prod (P1, P2) | A-07 |
| `efficiency`, stage `pct`, `restorative`, `sleep_quality`, `quality_label` | `sleep.go` | H | — | `TestNightSummaryMatchesBrandBoard`, `TestSharesOf100`, `TestRestorativeAndQuality`, `TestSleepQualityLabel` | SCORING → Sleep; API `SleepSummary` | hand, blind, prod (Q1–Q3) | A-15, A-28 |
| `sleep_consistency` | `sleep.go` `SleepConsistency` | H | — | `TestSleepConsistencyPins` | SCORING → Sleep | hand, blind, prod (C1–C3) | A-20 |
| `User.sleep_base_min` (learned) | `sleep.go` `LearnedSleepBase`, `learn.go` | H | — | `TestLearnedSleepBase`, `TestLearnDue` | SCORING → Learned baseline | hand | A-07 (an in-bed night qualifies), A-34 |
| `GET /v1/sleep/plan` | `sleep.go` `SleepPlan`, `PlanEfficiency`, `TonightPlan` | H | — | `TestSleepPlan`, `TestTonightPlan` | SCORING → Planner | hand, blind, prod (L1, L2) | A-05, A-15 |
| `sleep_regularity` | `sleep_regularity.go` `SleepRegularity` | A | Phillips et al. 2017, *Sci Rep* 7:3216 — **abstract** (same state 24 h apart; the −100–100 range **not verified**) | `TestSleepRegularity` (`sleep_regularity_test.go`) | SCORING → Sleep regularity | hand, blind, prod (G1–G8) | A-21, A-31 |
| `social_jetlag_min` | `sleep_regularity.go` `SocialJetlag` | A | Wittmann et al. 2006, *Chronobiol Int* 23:497 — **abstract**; MSF/MSW from a later Roenneberg review | `sleep_regularity_test.go` | SCORING → Social jetlag | hand, blind, prod (J1–J5) | A-31 |
| Check-in `recovery_score`, components, `acute_drop` | `checkin.go` `CheckinScore` | H (self-report after Hooper & Mackinnon 1995, Saw et al. 2016; not fetched) | constants RYFT's, labelled so | `checkin_test.go` | SCORING → Check-in recovery | hand, blind, prod (K1–K9) | A-35 |
| `Workout.session_rpe_load` | `energy/exercise.go` `SessionRPELoad` | P | Foster et al. 2001, *J Strength Cond Res* 15:109 — **abstract**; the RPE × minutes form from a 2017 review | `energy` tests | SCORING → Session RPE; API | hand, blind | A-13 |
| `DailyScore.training_load` (cardio, muscular) | `trainingload.go`, `cmd/api/days.go` | A (band) + H | band "after Gabbett 2016", *BJSM* 50:273 — citation verified, **0.8–1.3 not found** in the primary's indexed text (secondary only; contested since 2020) | `trainingload_test.go`, `cmd/api/trainingload_test.go` | SCORING → Training load | hand, blind, prod (F2, T1–T4) | A-13, A-21, A-36, A-37 |
| `CoachingBriefing.training_load.acwr`, `.tsb` | `energy/adaptive.go` `Load` | A/H | — | `energy` tests | API (names only) | hand | **A-14** |
| `strain_target` | `strain_target.go`, `cmd/api/today.go` | H | — | `strain_target_test.go` | SCORING → Strain target | hand, blind, prod (U1–U3) | A-07 |
| `heart_zone_minutes`, `hr_minutes_awake` | `heart_zone.go` | A | moderate 40–59 % / vigorous ≥ 60 % HRR (ACSM), vigorous × 2 (WHO 2020): secondary sources only, **not verified** | `TestHeartZoneMinutes`, `TestEngineHeartZoneWiring` | SCORING → Heart-zone minutes | hand, blind, prod (H1–H8) | A-03, A-15, A-25 |
| `steps`, `active_kcal` | `sources.go` `DayTotal`, `compute_steps.go` `activity` | arithmetic | — | `TestDayTotalCountsOverlappingDevicesOnce` | SCORING → Steps and active energy | hand | A-19, A-22 |
| Trends `avg`, `min`, `max` | `trends.go` `TrendSummary` | arithmetic | — | `TestTrendSummary` | ARCHITECTURE → Trends | hand | — |
| Insight cards | `insights/rules.go` | H | — | `insights_test.go` (one test per rule) | ARCHITECTURE → Insights | hand | A-07, A-10, A-16, A-26 |
| `GET /v1/model` changelog texts | `scoring/changelog.json` | — | — | `TestChangelog` | SCORING → Model version | hand | A-10 |

Metrics on `main` that are in part A's scope but not in the plan's list: the cross-source workout rules are listed,
the hypnogram (`Hypnogram`, presentation only), the workout curve's down-sampling (`DownsampleHR`, LTTB, presentation
only), `scoring_state` and `coverage` (not served on main for coverage). None computes a score; none has a finding.

## Findings

Each: what the doc or the source says, what the code does (`file:line` on `a629381`), the evidence (a vector with
expected and actual), the severity, a proposed fix, and whether the fix moves stored numbers.

### A-01 · S2 · Strain uses Banister's male coefficients for every user (plan §6 item 1)

- **Doc / source:** the code's own comment, `backend/internal/scoring/algorithms.go:251-252`: "TRIMP per minute =
  i * 0.64 * e^(1.92*i) (Banister, male coefficients; use 0.86 / 1.67 for female)". ARCHITECTURE.md:379 and the
  science page (`web/content/science/en.mdx:80-82`) call it "Banister's" without saying it is the male curve. The
  coaching load uses the sex (`backend/internal/energy/exercise.go:49-57`), so one heart-rate curve gives two loads.
- **Code:** `algorithms.go:294-297` `trimpPerMinute` hard-codes 0.64 / 1.92; `sex` is on the profile since D306 and
  never read by scoring.
- **Evidence:** S1 (60 min at 75 % HRR, rhr 60, max 190): male 92.07 TRIMP → **14.4**; female 104.73 → **15.3**
  (hand, Codex blind, production for the male curve). The female curve weighs every intensity more (0.86 > 0.64 below
  the crossing at HRR ≈ 1.2), so women's strain, their sleep-need top-up (3 min per point) and the readiness penalty
  are understated against the cited source.
- **Fix:** (a) doc only: "the male curve for everyone, a RYFT choice" in ARCHITECTURE, SCORING and the science page
  (moves nothing); or (b) the sex's coefficients and a documented choice for `unspecified` (moves `strain`, every
  workout's strain and TRIMP, `sleep_need_strain_min`, need, performance, recovery, readiness, quality: model version,
  changelog, 400-day rescore).
- **Moves stored numbers:** (a) no, (b) yes.
- **Verdict (scoring-scientist):** agree S2. Not S1: strain is RYFT's scale, calibrated (`trimpScale` 80, the
  sentences of A-17) on the male curve, and no doc promises sex-specific coefficients. Recommend (a) now; (b) only
  with a recalibration of the scale for the female curve, otherwise it raises women's strain by about a point at a
  run without evidence that the scale's anchors still hold.

### A-02 · S2 · Strain's intensity is not Banister's, and the docs say it is (plan §6 item 2)

- **Doc:** "TRIMP per minute is Banister's `i · 0.64 · e^(1.92 i)`" (ARCHITECTURE.md:378-379); "Each minute adds
  Banister's training impulse" (science page :80). Banister's TRIMP weights the heart-rate-reserve fraction itself.
- **Code:** `algorithms.go:295` `i = max(0, hrr − 0.25) / 0.75`, then Banister's weighting of `i`. The floor and
  the rescale are RYFT's (they make sitting earn 0 and compress the curve).
- **Evidence:** S1: with the reserve itself (Banister) 121.56 TRIMP → strain 16.4; with RYFT's `i` 92.07 → 14.4
  (Codex blind variant, hand). At 40 % HRR RYFT's `i` is 0.2, Banister's x is 0.4.
- **Fix:** call it "adapted from Banister (an intensity floor at 25 % of heart-rate reserve, rescaled; RYFT's)" in
  ARCHITECTURE, SCORING, the science page and `DailyScore.strain`'s doc; class A in the register. Also rename nothing
  on the wire (`trimp` stays), but say "TRIMP on RYFT's scale" where it is explained.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S2. The floor and rescale are a sound RYFT choice (sitting earns 0); only
  the attribution is wrong.

### A-03 · S2 · "Gaps over 5 minutes credit nothing" — the code credits 5 minutes of every gap

- **Doc:** "integrated over time (gaps > 5 min credit nothing — the watch was off)" (ARCHITECTURE.md:377); "Gaps of
  more than 5 minutes between samples count nothing: the watch was off" (science page :84); the constant's comment
  says the same (`algorithms.go:242`).
- **Code:** `algorithms.go:276-278` `strainInterval` credits `min(gap, 5 min)` at the earlier point's reserve. So a
  10-minute or a 3-hour gap credits 5 minutes. `TestStrainIgnoresGaps` (algorithms_test.go:105-112) pins "at most 5
  min", and SCORING → Heart-zone minutes says "capped at 5 minutes": the code is intended, the two texts are wrong.
- **Evidence:** S5, two samples 10 min apart at 75 % HRR: documented 0 minutes, strain 0.0 (Codex blind); production
  5 minutes, TRIMP 7.67, strain **1.9**. S7: 10 minutes credited where the doc credits none.
- **Fix:** doc wording: "each sample counts until the next one, for at most 5 minutes (a longer gap: the watch was
  off)". It applies to strain, `hr_minutes`, zone minutes, heart-zone minutes and active time alike.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S2. The served numbers are right by design (pinned by
  `TestStrainIgnoresGaps` and now `TestStrainCalibrationSentences`: two samples 10 min apart → 5 min, strain 1.9);
  it stays S2 because two docs and the constant's comment state another formula. Text-only fix.

### A-04 · S2 (low) · The workout fallback: "no HR samples" in the doc, "fewer than two" in the code

- **Doc:** "if a workout has no HR samples the average HR × duration is used" (ARCHITECTURE.md:381-382).
- **Code:** `compute_steps.go:365-373` `workoutLoad` uses the average with fewer than **two** samples in the window
  (SCORING → Training load says so: "Two is where workout scoring has a curve"). `Strain` with max HR ≤ resting HR
  returns 0 (`algorithms.go:255`), which no doc states.
- **Evidence:** S10, a 30-minute workout with one sample and an average of 150: documented reading 0 (Codex);
  production 30 min, TRIMP 35.13, strain **7.5**. S9 (max = rest): the doc divides by zero; production 0.
- **Fix:** ARCHITECTURE: "with fewer than two heart-rate samples in its window"; add "no heart-rate reserve (max HR
  at or below resting HR): no load".
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S2 (low). See also A-36: two samples are "a curve" however little of the
  workout they cover.

### A-05 · S2 · Sleep debt decays per recorded night, over the last 7 stored rows, not per calendar night

- **Doc:** "debt is the shortfall over the last 7 nights with 0.7/day decay" (ARCHITECTURE.md:393-394); "Debt is the
  shortfall over the last 7 nights, each night counting 0.7 times the one after it" (science page :117); "Decayed
  shortfall of the 7 nights before last night" (API.md:2208).
- **Code:** `sleep.go:494-503` `SleepDebtFrom` takes the first 7 rows of `ScoreHistory` (stored rows, newest first,
  no calendar bound: `store.go:1042-1047`) that have a need and a night, and `algorithms.go:398-406` `SleepDebt`
  applies weight 1, 0.7, 0.49 … to them in order. A night without sleep data is skipped and the next one moves up a
  weight; a row from weeks ago counts as "last week".
- **Evidence:** D2: newest night unrecorded (watch off), the one before 60 min short. Documented (0.7 per calendar
  night): **42**; production **60** (Codex blind gives 42 under the calendar reading and 60 only under "count only
  recorded nights"). D5: yesterday met its need, the next stored row is 58 days old and 180 min short: documented
  **0** (outside the 7 nights); production **126**. The debt feeds the need (`min(60, 0.3 · debt)`), so D5 adds 38
  minutes to tonight's need, lowers performance and with it recovery, readiness and quality.
- **Fix:** (a) code: weight by calendar offset (`0.7^(k−1)` for the night k days back, k = 1…7), skip missing
  nights without promoting older ones, and ignore rows older than 7 days (moves `sleep_debt_min`, the debt top-up,
  need, performance, recovery, readiness, quality, the planner: model version and rescore); or (b) doc: "the shortfall
  of the last 7 recorded nights, each counting 0.7 of the one recorded after it" (moves nothing, but D5's
  two-month-old night stays).
- **Moves stored numbers:** (a) yes, (b) no.
- **Also (adversarial #40, scoring-scientist):** the planner's efficiency has the same cause. "efficiency the mean of
  the last 7 nights" (SCORING.md:726); `TonightPlan` averages the efficiencies among the first 7 stored rows
  (`sleep.go:516-518`, `cmd/api/days.go:520` `ScoreHistory(…, tomorrow, 7)`, no date bound). Vector: today's row 95
  and a row 60 days old at 70 → mean 82.5 → 85 % applies → time in bed 565 min instead of 505, the 100 % bedtime an
  hour early. Computed on read; the calendar bound of fix (a) fixes both. And `SleepDebtFrom` filters by row index
  (`idx < debtDays`, `sleep.go:497`), not by qualifying rows as its comment says: empty stored rows (A-24) take slots.
- **Verdict (scoring-scientist):** agree S2. Not S1: the common case (a night without the watch promotes the older
  shortfall from weight 0.7 to 1) moves the debt by tens of minutes and the need by 0.3 of that; D5's two-month-old
  night needs ≥ 48 h without any sync (the tick's `activeWindow`, `cmd/scoring/main.go:28`) and no rescore since.
  Prefer fix (a): with A-24 the 7 rows mean seven calendar days after a rescore and anything before one, and one
  calendar bound fixes A-05, the planner and part of A-24.

### A-06 · S4 · Two baseline rules are in the code only: the first night and the flat history

- **Doc:** "With fewer than 7 days … a population SD is used instead of yours" (ARCHITECTURE.md:335-336). Nothing
  says what z is with no history at all, or with an exactly constant one.
- **Code:** `algorithms.go:75-80`: no history (N = 0) → z = 0 → every present signal scores 50. `algorithms.go:45-47`:
  a personal SD below 1e-6 → the population SD.
- **Evidence:** R8, an account's first night, HRV 70, RHR 50, sleep 100: Codex blind "undetermined"; production
  sub-scores 50 and 50, **recovery 63**, readiness 78, `calibrating`. R7, eight identical nights then HRV 55:
  undetermined; production z = 0.53 (SD 0.18), recovery 68.
- **Fix:** document both in ARCHITECTURE → Baselines and on the science page ("without any history each signal
  counts as your average, 50"); pin R8 in a test.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S4. Both rules are sound (no history → 50 is the honest prior, with
  `calibrating`); they need a line and a pin, not a change. The fallback constants themselves are A-27.

### A-07 · S1 (proposed S2; raised by the verdict) · An in-bed-only night yields a recovery and a readiness the docs say need heart rate (plan §6 item 8)

- **Doc:** "If a source records only `inbed` (old firmware), 90 % of it counts as asleep" (ARCHITECTURE.md:395).
  But: "Without any heart rate (an iPhone alone …), Strain, Recovery and Readiness stay empty" (science page :27);
  "Strain, recovery and readiness all start from heart rate" (SCORING.md:151-152; the card's text,
  `insights/rules.go:372-374`: "Strain, recovery and readiness need a watch or ring"); a day with only "time in bed"
  does not count toward `W` (SCORING.md:811). The check-in contract: an `inbed`-only night is not a wearable night
  (`store/recovery.go:73-83`, API.md:6277).
- **Code:** `algorithms.go:379-382` turns 90 % of time in bed into `AsleepMin`; `Recovery` then scores the sleep
  performance alone (`algorithms.go:162-176`), `readinessOf` gives readiness = recovery (`compute_steps.go:429-439`),
  `sleep_actual_min` is set, so `HasData` counts the day (`store.go:1031-1035`), and the night can qualify for the
  learned baseline. `cmd/api/today.go:77-83` `targetRecovery` takes `DailyScore.recovery` as `wearable` for every
  reason but `short_history`/`null`, while `RecoveryStatus` (`store/recovery.go:663`) serves the check-in for the
  same morning.
- **Evidence:** R2/P3: an iPhone that logs 475 min in bed and nothing else: asleep 427, performance 89, **recovery 89,
  readiness 89**, state `calibrating` (`no_hrv` from day 8), quality 89 (production). With `recovery.checkin` and
  `today.recommendation` on and a check-in of 60: Today's recovery status shows 60 (`checkin`), the strain target is
  built from 89 and labelled `recovery_source: "wearable"` (from code; both flags are allow-list only today).
- **Fix:** decide what an in-bed-only night is. Either it scores no recovery (the docs' promise; then the check-in is
  the recovery for such mornings), or the docs, the card and the science page say "time in bed alone gives a
  sleep-only recovery". In both cases `targetRecovery` should use the wearable-night rule, and the `W` row of SCORING
  should drop "time in bed". Consider a served flag for "asleep estimated from time in bed".
- **Moves stored numbers:** yes if such nights stop scoring recovery/readiness (and leave `W`); the strain-target fix
  alone is computed on read and moves nothing stored.
- **Verdict (scoring-scientist):** change to **S1** because a real user sees the number: an iPhone alone with
  iOS sleep tracking writes `inBed`, so a phone-only user is served a Recovery and a Readiness (89 in P3) built from
  90 % of time in bed and nothing else, where the science page (`web/content/science/en.mdx:27`) and the info card
  promise both stay empty without heart rate. The phone-only fixture (`testdata/sources/iphone_only.json`) has no
  in-bed night, so no test sees it. The state is `calibrating` (`no_hrv`); how prominently the app shows the number
  is the app's, which does not make the number right. Recommend the docs' promise: no recovery and no readiness
  without HRV or resting HR (sleep performance stays served), `targetRecovery` on the wearable-night rule, `W` without
  time in bed, and an in-bed night in the iPhone fixture. Model version and rescore.

### A-08 · S5 · Sleep minutes are rounded per segment, and the in-bed estimate truncates

- **Code:** `algorithms.go:348` rounds each segment to whole minutes before summing; `algorithms.go:381` truncates
  `0.9 × in bed`.
- **Evidence:** P3: 475 min in bed → production 427, documented 90 % = 427.5 → 428 (Codex). 100 core segments of
  89 s (148.3 min) → production **100** min (each rounds to 1). Real stage segments are minutes long, so the drift is
  small, but it has no bound.
- **Fix:** sum durations, round once; round the in-bed estimate.
- **Moves stored numbers:** yes, by a minute or so on most nights (model version).
- **Verdict (scoring-scientist):** agree S5. Fold it into the next sleep model change (with A-33) rather than ship
  it alone.

### A-09 · S2 (low) · On the two DST days the night and nap windows move by an hour

- **Doc:** night window "D−1 20:00 to D 13:00 local"; naps "ending 13:00–20:00 local", morning naps "from 10:00"
  (SCORING.md:666-676; API.md:2204 `nap_min` "10:00–20:00 local").
- **Code:** `sleep.go:19-21` `NightWindow` and `sleep.go:241-243` `NapWindow` add durations to local midnight
  (`compute.go:76-77`); `wearableNightSQL` adds `interval '13 hours'` the same way.
- **Evidence:** Europe/Berlin (production): 2026-03-29 night window ends **14:00**, naps 11:00–21:00; 2026-10-25 ends
  **12:00**, naps 09:00–19:00. A 12:30 wake on 2026-10-25 falls outside the night window.
- **Fix:** build the window edges on the wall clock (`time.Date(y, m, d, 13, 0, 0, 0, loc)`), in Go and in the SQL.
- **Moves stored numbers:** yes, rarely (two days a year, sleep near an edge).
- **Also (adversarial #34, scoring-scientist):** the day itself, in zones whose DST starts at midnight
  (America/Santiago, America/Havana, Asia/Beirut). `compute.go:314` `time.ParseInLocation` and `localDay`
  (`compute_steps.go:62-63`, `d`, `d.AddDate(0, 0, 1)`). Vector (Santiago): 2026-09-05 is [09-05 00:00−04, 09-05
  23:00−04), 2026-09-06 is [09-05 23:00−04, 09-06 23:00−03), 2026-09-07 starts 09-07 00:00−03: 09-05 23:00–24:00
  counts on 09-06 and 09-06 23:00–24:00 on no day (steps, energy, strain, active time); the 09-06 night window opens
  at 19:00. `DayStartIn` (`day_start.go:5-9`) exists for this and is used only by `cmd/api/days.go:475`. Same fix:
  wall-clock edges, the day from `DayStartIn`.
- **Verdict (scoring-scientist):** agree S2 (low), now with #34: one root (day edges built by duration arithmetic on
  a parsed local midnight), one fix.

### A-10 · S3 · "Your last 30 days": the baseline is the last 30 stored days, however old

- **Doc:** SCORING.md:805-807 is exact ("stored rows, not calendar days"). The user-facing texts are not:
  `changelog.json` 2026.10.1 "compares … with your own last 30 days"; insight bodies "your 30-day baseline"
  (`insights/rules.go:42`, `:56`); API.md:2213-2214 "The 30-day HRV baseline".
- **Code:** `store.go:1042-1047` `ScoreHistory`: `day < $2 ORDER BY day DESC LIMIT 30`, no lower bound.
- **Evidence:** a user back after three months away is scored against nights from before the break and is not
  calibrating (from code; no vector needed).
- **Fix:** wording ("your last 30 scored days") in the insights and API.md; the changelog text of a shipped version
  stays, a future entry can say it. Or bound the window (e.g. 60 calendar days), which moves numbers.
- **Moves stored numbers:** no for the wording.
- **Verdict (scoring-scientist):** agree S3. Narrower than stated: after a rescore, gap days are stored as empty rows
  (A-24), so for rescored ranges the window is 30 calendar days; it is unbounded only for rows no rescore has
  reached. The texts overclaim either way; decide the window in A-24 first.

### A-11 · S5 · Maximum heart rate: Tanaka as published, an age that runs up to a year ahead, frozen at entry

- **Source:** Tanaka, Monahan, Seals 2001 (abstract): HRmax = 208 − 0.7 × age, the same for men and women, SEE about
  10 bpm. **Code** `maxhr.go:22-25` matches, rounded half up in integer tenths.
- **Evidence:** M1: born 1991 → 184, 1966 → 166, 1981 → 177 (hand, blind, production agree). M2: entered in 2026,
  used in 2030 → still 177 (the documented "a stored number never moves by itself"); by the formula it would be 174.
  `age = year − birth_year` overstates the age by up to a year (−0.7 bpm), documented (D81).
- **Fix:** none required; the science page could mention the ±10 bpm spread next to the 190 default.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S5. Worth the ±10 bpm line: it is the largest single uncertainty in every
  heart-rate-reserve number.

### A-12 · S4 · The "unspecified" midpoint 0.75 / 1.795 reads as Banister's (plan §6 item 3)

- **Doc:** "(Banister 1991: 0.64/1.92 male, 0.86/1.67 female; 0.75/1.795, their midpoint, otherwise)" (SCORING.md:
  1023-1024); code comment `energy/exercise.go:47-48`.
- **Code:** `energy/exercise.go:56`. The midpoint is RYFT's, and the midpoint of the coefficients is not the midpoint
  of the curves: at 75 % HRR 0.75·e^(1.795·0.75) = 2.161 per minute against the curves' mean 2.141 (hand).
- **Fix:** label it "RYFT's midpoint, not from the source" in SCORING and the code comment. The resting-energy −78
  midpoint is part B/C's.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S4.

### A-13 · S5 · Two RPE-to-TRIMP maps, and Foster's load

- Fitness (`trainingload.go:41-48`): `i = max(0, RPE/10 − 0.25)/0.75`, male curve: 60 min at RPE 8 → **115.1**.
  Coaching (`energy/exercise.go:85-92`): `r = RPE/10`, no floor, the sex's curve → **143 / 151 / 157**. Both are
  documented (SCORING.md:1020-1026, 1114-1119; API.md:4446-4456) and both readings of RPE as a reserve fraction are
  labelled RYFT heuristics. Foster's session load (`SessionRPELoad`) is RPE × minutes as the review of Foster 2001
  describes it (F1 agrees). No fix needed beyond keeping "not the same number" next to both.
- **Verdict (scoring-scientist):** agree S5.

### A-14 · S3 · `acwr` and `tsb` are served without a definition, and `tsb` is not a training-stress balance (plan §6 item 7)

- **Doc:** API.md names the fields (`:756`, `:2385`, `:4446`, `:4512`) and never defines them.
- **Code:** `energy/adaptive.go:157-174`: `acwr = acute_7d / (sum of 28 days / 4)`, the coupled rolling-average ratio,
  only with 28 days; `tsb = chronic_28d_weekly − acute_7d`, a difference of weekly sums. The name "TSB" belongs to a
  fitness–fatigue model with exponentially weighted daily loads (its definition was not fetched here: not verified);
  this field is "how far this week's load is above your four-week weekly average", in TRIMP and TSS mixed.
- **Evidence:** the API example: acute 151.3, chronic 37.8 → acwr 4.0, tsb −113.5 (hand).
- **Fix:** define both in API.md (formula, units, "not an injury-risk or fitness–fatigue measure", "the coupled
  ratio"); the names stay (v1).
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S3. The definition should also say that TRIMP and TSS are summed in one
  unit there, which is itself a RYFT simplification.

### A-15 · S5 · Three places where the docs leave the number open

- `hr_minutes_awake` with an average-only workout: API.md:2224 "the minutes with a heart rate outside the day's main
  night"; production counts sample intervals only (H5, H6, H8: 0), Codex's reading counts the workout (45, 90, 40).
- The planner's rounding: L2 70 % bedtime 23:55 (production rounds `0.7 × unrounded in bed`) or 23:54 (rounding in
  bed first). SCORING → Planner does not say.
- Q3 (no `inbed` record, segments span 430 min): production 430 (span), as API.md:2636 says; fine, listed because
  Codex found two readings of "without an inbed record".
- **Fix:** one sentence each in API.md / SCORING. **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S5. For the API owner: `heart_zone_minutes` and `hr_minutes_awake` are
  served on `a629381` behind the RYFT Age consent (`cmd/api/days.go:576-592`) while API.md:2223-2224 still say "not
  served yet".

### A-16 · S3 · Insight texts claim causes, risks and readiness the rules do not compute

`backend/internal/insights/rules.go`:
- `:91-92` "Stacking load without recovering **raises injury and illness risk** — … until recovery is back above
  **67 %**." No risk is computed; recovery is a 1–100 score, not a percentage, and the rule's bar is ≥ 67.
- `:43` "That usually means accumulated stress, **a cold coming on** or too little recovery"; `:57` "can **precede
  illness**".
- `:143-144` "**Whatever you changed is working**" (a 7-day least-squares slope of readiness).
- `:169-170` "your body is **well recovered**. A good day for a harder session." (last night's HRV is the highest
  of 30 days; recovery may still be low).
- `:119` "improves sleep quality and recovery"; `:265-266` "helps you fall asleep faster and recover better".
- **Fix:** wording that states the observation and hedges the interpretation ("can be a sign of …", "may"), no
  "risk", no "%" on recovery. **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S3, first in the wording queue: "raises injury and illness risk", "a cold
  coming on" and "can precede illness" are medical wording the wellness rule excludes, not just overclaims.

### A-17 · S4 · The calibration sentences were pinned only by wide bands

- **Doc:** "sitting all day ≈ 0, an hour's brisk walk ≈ 2, a 60-min run at 75 % HRR ≈ 14, a two-hour race effort
  ≈ 20" (ARCHITECTURE.md:379-381, science page table).
- **Tests:** `TestStrainScale` accepts 12–16 for the run, 18–21 for the race, 1–4 for the walk, with resting HR 50.
- **Evidence:** at rhr 60 / max 190: sitting 0.0, walk 2.8 at 40 % HRR (1.7 at 35 %), run **14.4**, race at 85 % HRR
  **20.4** (hand, blind, production). "Brisk walk" names no intensity.
- **Fix (in this PR):** `TestStrainCalibrationSentences` pins the four values and the 5-minute gap credit as they are
  today. Doc: name the walk's intensity ("at 40 % of heart-rate reserve ≈ 3").
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S4. The test half is done: `TestStrainCalibrationSentences`
  (`algorithms_test.go`) passes on `a629381` and pins 0.0 / 2.8 / 14.4 / 20.4 and the gap's 5 min → 1.9, the values
  above exactly. The doc half (name the walk's intensity) stays open.

### A-18 · S5 · Readiness counts sleep performance twice

`readiness = 0.6 · recovery + 0.4 · sleep performance`, and recovery holds sleep performance at 0.25 of its weight:
with every signal present sleep performance weighs 0.55 in readiness, HRV 0.27. Documented formula, a design choice
(H); noted so the owner sees the effective weights. No fix proposed.
- **Verdict (scoring-scientist):** agree S5.

### A-19 · S5 · Steps and energy: the source with the most samples per hour wins, not the one with the most steps

`sources.go:17-54`. For cumulative types the count of samples says how a device writes, not whether it was worn; a
phone that writes many small step samples can win an hour against a watch. Documented as the rule (SCORING table);
pinned by `TestDayTotalCountsOverlappingDevicesOnce`. A note for the owner, no fix proposed.
- **Verdict (scoring-scientist):** agree S5. The bucket itself (absolute hour, by sample start) is A-22.

### A-20 · S5 · Consistency reads past nights in today's time zone

`sleep.go:393-400` places every bedtime on the account's current zone (`loc`); after a time-zone change, last week's
nights move by the offset and consistency drops for a week. Sleep regularity and social jetlag use each night's stored
local offset (`sleep_regularity.go:15-29`). A note; a fix would move `sleep_consistency`.
- **Verdict (scoring-scientist):** agree S5.

### A-21 · S5 · Sources that could not be verified against the primary

The papers in `../docs/research/` could not be read from this session (outside the allowed directory). Fetched
instead, by web search:
- Banister's 0.64/1.92 and 0.86/1.67: Morton, Fitz-Clarke, Banister 1990 exists (*J Appl Physiol* 69:1171); the
  coefficients appear only in secondary sources: **not verified**.
- Gabbett 2016's 0.8–1.3: the paper is verified; the band appears only in secondary descriptions, and two later
  studies (2020, 2021) found no "sweet spot": **not verified**. SCORING already calls the band a display heuristic.
- Phillips 2017's SRI scale −100…100: the abstract says 100 for identical days and 0 for random ones; the negative
  half is **not verified**.
- ACSM's 40–59 % / 60–89 % HRR bands and WHO's 2:1 vigorous ratio (heart-zone minutes): secondary sources only.
- Tanaka 2001, Foster 2001, Wittmann 2006: verified from abstracts and reviews (register).
- **Verdict (scoring-scientist):** agree S5. SCORING should carry "secondary source only" next to the Banister
  coefficients and the ACSM bands until someone reads the primaries in `../docs/research/`.

## Findings from the adversarial read (A-22 onward)

Reproduced by the scoring-scientist from `codex-a-core/adversarial.md` (the hit numbers are in brackets). Vectors ran
against the production functions in scratch tests (deleted); "code read" means the chain was followed line by line
on `a629381`. Hit #40 joined A-05 and hit #34 joined A-09 (same cause; see their "Also" lines).

### A-22 · S2 · The source per hour is picked per absolute hour by sample start: a sample across the hour is summed next to the other source, and day and workout can disagree (#1, #2)

- **Doc:** "scoring never sums or mixes sources that overlap; it picks one" (SCORING.md:17); unit of decision "each
  clock hour" (:21); "a workout always uses the same source per hour as the day it belongs to" (:36-37).
- **Code:** `sources.go:22` keys on `x.Start.Truncate(time.Hour)`, an absolute hour (the local clock hour only in
  whole-hour zones), and `DayTotal` sums each kept sample whole (`sources.go:129-135`). The day reads the local
  `[00:00, 24:00)` (`compute_steps.go:257-262`), a workout whole absolute hours (`SampleWindow`, `sources.go:60-66`;
  `compute_steps.go:348`).
- **Evidence:** vector: phone 09:10–09:20 10 and 09:55–10:05 500 steps, watch 10:00–10:10 500 and 10:10–10:20 10:
  the phone wins 09:00 and the watch wins 10:00, so the two overlapping samples are both kept: `DayTotal` **1020**
  (documented: one source per overlap, 520). Vector (Asia/Kolkata, +05:30): the local day's first and last buckets
  are half hours; day strain picks the ring (30 samples), the workout over the same minutes the watch (13). Bounded:
  one sample's overlap per source switch, plus the edge half hours in non-whole-hour zones.
- **Fix:** bucket by the local wall-clock hour; give a cumulative sample to the hour of its midpoint (or pro rata);
  read the day's heart rate over `SampleWindow(dayStart, dayEnd)` before cutting it to the day.
- **Moves stored numbers:** yes (steps, active and resting energy, strain at the edges).
- **Verdict (scoring-scientist):** agree S2. Not S1: the double count is one sample per source switch, tens of steps
  on a typical day; worth fixing with the next activity model change.

### A-23 · S3 · "A second source moves the overnight value slightly": HRV and respiratory rate are pooled across sources by sample count (#13)

- **Doc:** "a second source moves the value slightly but never doubles it" (SCORING.md:1370-1372; science page
  `web/content/science/en.mdx:25`). Not de-duplicating them is documented ("What is left alone").
- **Code:** `compute.go:360-371` `mean` averages every sample of every source in the window; `compute_steps.go:88-90`
  feeds it HRV, respiratory rate and SpO₂.
- **Evidence (code read and arithmetic):** a watch writes 3 × 42 ms, a ring 24 × 70 ms of `hrv_sdnn`: mean **66.9**
  (+59 %); against a baseline from the watch alone z = ln(66.9 / 42) / 0.18 = +2.6, HRV sub-score **96** instead of
  50. A ring worn on some nights only swings recovery night to night. No fixture in `testdata/sources/` has a night
  with HRV from two devices.
- **Fix:** the text now ("can move it a lot when the two devices disagree"); then one source per night for the
  overnight signals (the night's sleep winner), with a Watch + ring HRV night in the fixtures.
- **Moves stored numbers:** no for the text; yes for the source pick (`hrv_ms`, `resp_rate`, baselines, recovery for
  two-device users: model version, rescore).
- **Verdict (scoring-scientist):** agree S3 (the pooling is documented, its size is not). For the owner: the largest
  swing found in part A for a real configuration; the source pick is the fix I would propose.

### A-24 · S2 · The 30-row baseline window counts empty stored rows, so a rescore shortens it; `W` also counts resting energy (#16)

- **Doc:** "the scored days stored before it, at most 30 (`store.ScoreHistory`; stored rows, not calendar days, so a
  week without data does not shorten it)" (SCORING.md:805-807); the `W` row (:811) lists HRV, resting HR, respiratory
  rate, strain, sleep, steps and active energy.
- **Code:** `persist` upserts every scored day, data or not (`compute_steps.go:555-559`); `scoring rescore` walks
  every calendar day of the range (`cmd/scoring/rescore.go:58-60`, `compute.go:102-108`); the 15-minute pass covers
  only users who synced within 48 h (`cmd/scoring/main.go:28`); `ScoreHistory` takes `LIMIT 30` over every row
  (`store.go:1042-1047`); `dataColumns` includes `resting_kcal` (`store.go:1037`). Debt and planner read the first 7
  rows by index the same way (`sleep.go:497`, `:516`).
- **Evidence (code read):** ten days without any sync. Before a rescore the gap has no rows and the window reaches
  past it to 30 rows. After a model-version rescore the gap holds 10 empty rows: `H` and `R` drop by up to 10,
  `baseline_days` and possibly `calibrating` change, and recovery moves for the same data. Whether a user's numbers
  match depends on whether a rescore has run.
- **Fix:** choose one window: calendar (the last 30 days; fixes A-10's wording, bounds A-05) or rows with data
  (`AND hasData` in `ScoreHistory`); then the doc. Add resting energy to the `W` row.
- **Moves stored numbers:** yes for either code fix; no for the doc.
- **Verdict (scoring-scientist):** agree S2. I would take the calendar window: it is what every user-facing text
  already says (A-10).

### A-25 · S2 (low) · Heart-zone minutes count a minute twice where a curve interval runs into an average-only workout (#26)

- **Doc:** "a minute with the heart rate at 40–59 % … counts once, at 60 % or more twice" (API.md:2223); "A curve
  interval whose point lies in such a workout's window is replaced by it" (SCORING.md:330-331).
- **Code:** `heart_zone.go:80-87` skips an interval only when its start point lies inside an average-only workout; one
  that starts before and runs into it is kept whole.
- **Evidence (vector):** points 09:58 and 10:40 at 70 % HRR, an average-only workout 10:00–10:03 at 70 %:
  **16** weighted minutes over 5 clock minutes, where the documented maximum is 10 (10 without the workout). Bounded
  by one capped interval (≤ 5 min × 2) per average-only workout. Served: behind the RYFT Age consent
  (`cmd/api/days.go:580-586`), and an input of RYFT Age (`internal/ryftage/window.go:196`).
- **Fix:** clip the curve interval at the workout's start.
- **Moves stored numbers:** yes (`details.heart_zone_minutes`, the RYFT Age rows).
- **Verdict (scoring-scientist):** agree S2 (low). Not S1: ≤ 10 weighted minutes per such workout, and average-only
  workouts beside a curve are rare.

### A-26 · S3 · Five insight cards state a number or a night other than the one their rule tested (#31, #66, #69, #70)

`backend/internal/insights/rules.go`:
- `:357-359` maximum heart rate: "… up to %d bpm" quotes the lower of the two days above (the rule needs two).
  Vector: peaks 205 and 195, current 185 → "up to 195 bpm"; the peak was 205.
- `:36-44` HRV streak: quotes one baseline ("your 30-day baseline of 48 ms") while each night was tested against its
  own. Vector: nights 49.4/50, 48/49, 47/47.5 → "under … 48 ms for 3 nights"; night 1 was 49.4.
- `:157-168` "Best HRV in 30 days": a tie with an earlier night suppresses it (vector: 80 and 80 → no card, 79 and
  80 → card); its "Last night's HRV" can be yesterday's value (`h.Latest` looks back a day).
- `:69-70` debt: "Part of it is added to tonight's sleep need"; day D's `sleep_debt_min` fed D's own need, last
  night's (`compute_steps.go:184-185`, API.md:2208).
- `:274-282` naps: the rule tests the day's total `nap_min` against 45, API.md:2917 says "A nap of ≥ 45 min" (and
  "tonight's" for the yesterday case, where the code's "last night's" is right).
- `:309` learned baseline: titled "Your sleep need: " + the baseline; the need is base + strain + debt − nap, as the
  body says.
- **Fix:** wording ("below your baseline each night", "your two highest days reached …", "matches your best", "fed
  last night's need", "naps", "Your sleep baseline"); API.md:2917 to the code.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S3.

### A-27 · S4 · The fallback spreads 0.18 / 3.5 / 1.0 have no source (#15)

- **Doc:** "typical population spreads" (`algorithms.go:11-18`; SCORING.md:817; science page :39; ARCHITECTURE.md:336),
  no citation.
- **Evidence:** they stand in for a person's day-to-day SD in the first 6 days and for a flat history (A-06); a
  population spread (between people) is another quantity. 0.18 in ln HRV is about ±20 % a day, plausible for
  within-person variation, but unsourced.
- **Fix:** cite a within-person variability source, or label them "RYFT defaults, chosen so a first week reads near
  50"; pin them under that label.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S4.

### A-28 · S4 · The 40 % restorative target has a rationale but no source (#44)

- **Doc / code:** SCORING.md:693-694 (formula only), D65 ("Adults typically spend roughly 15–20 % in deep and 20–25 %
  in REM", no citation), `sleep.go:434-440`. The "double rounding" part of the hit is not a defect: the doc's formula
  takes the stored whole-minute parts, as the code does.
- **Fix:** cite an adult sleep-stage norm, or label the target a RYFT heuristic in SCORING.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S4. Such norms are polysomnography figures; the label should say the target
  is applied to a wearable's stages.

### A-29 · S5 · Edge rules the docs do not state: overnight windows, the resting-HR fallback, the HRR clamp, strain `null`, rounded wire parts (#12, #21, #22, #24)

- Overnight HRV, respiratory rate and SpO₂ are averaged from 1 h before the sleep to 2 h after it; resting HR is the
  day's last reading, else yesterday's (`compute_steps.go:95-125`). ARCHITECTURE.md:334 says "overnight signals".
- The HRR clamp to 0..1 and the resting-HR fallback chain (day, yesterday, baseline mean, 60) are documented for
  crossing workouts only (SCORING.md:1078-1079), not in ARCHITECTURE.md:376 or the science page :74-76.
- Strain is `null` with one heart-rate sample, or two with the same timestamp (vector: 0 credited minutes), and on a
  day with only a zero-load session (`compute_steps.go:443-456`); API.md:2193: "`null` when there was neither
  heart-rate data nor such a session".
- The wire's parts are rounded: trimp 10.4 + muscular 10.4 store strain 4.8, recomputed from the served 10 + 10 it is
  4.6 (API.md:2662 "the strain of `trimp + muscular_trimp`"); zone minutes are rounded twice, 12.46 → 12.5 stored
  (`store.go:995-1001`) → 13 served (`workout.go:69-77`).
- **Fix:** one sentence each in ARCHITECTURE, the science page and API.md :2193, :2662 ("of the unrounded parts");
  round zone minutes once.
- **Moves stored numbers:** no (rounding once moves a served `zone_min` by ≤ 1).
- **Verdict (scoring-scientist):** agree S5.

### A-30 · S5 · A stored zero resting HR is used by strain (#17)

- **Code:** recovery and the baselines treat ≤ 0 as missing (`algorithms.go:141-160`, `compute_steps.go:152-160`);
  `strainRHR` (`compute_steps.go:211-219`) takes the day's value as is; `mean`/`last` pass a 0 through.
- **Evidence (vector):** resting HR 0, 16 h at 70 bpm, max 190 → strain **16.9** instead of 0.0; an `hrv_ms` of 0 is
  served next to `calibrating_reason` `no_hrv` (API.md:2255 assumes `null`). No realistic source writes 0, and ingest
  has no lower bound.
- **Fix:** treat ≤ 0 as missing in `strainRHR` and in `mean`/`last`.
- **Moves stored numbers:** yes, for such rows only.
- **Verdict (scoring-scientist):** agree S5.

### A-31 · S5 · An awake-only record gives regularity and jetlag a night (#59)

- **Doc:** "A day without a night … has none" (SCORING.md:1216).
- **Code:** `SummarizeSleep` sets `Start`/`End` from any stage (`algorithms.go:352-357`); `compute_steps.go:482-485`
  writes `details.sleep_start`/`sleep_end` whenever `Start` is set, while the sleep columns stay empty (`:488-491`);
  regularity and jetlag read the details (`store/today.go:17-19`, `cmd/api/today.go:21-41`).
- **Evidence (vector):** awake-only 23:00–07:00 → window 23:00–07:00, asleep 0; regularity and jetlag count it,
  consistency (from the sleep columns) does not.
- **Fix:** write the window only when asleep > 0.
- **Moves stored numbers:** the details only; the served regularity and jetlag (computed on read) move.
- **Verdict (scoring-scientist):** agree S5.

### A-32 · S5 · A sleep that ends 20:00–24:00 queues its own date, not the night it belongs to (#33)

- **Code:** `cmd/ingest/main.go:582-584` queues `s.End`'s date; day D's night is D−1 20:00 to D 13:00 (SCORING.md:666),
  so the segment belongs to D+1, which is not queued; D's row does not change, so `compute.go:220-223` does not carry
  it on.
- **Evidence (code read):** D+1 stays stale only when such a segment arrives ≥ 2 days late with nothing else for D+1;
  otherwise the next sync or the 15-minute pass (today and yesterday) re-scores it.
- **Fix:** also queue the next date for a segment ending at or after 20:00 local.
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S5.

### A-33 · S5 · Overlapping same-stage segments: the hypnogram merges them, the summary sums them (#37)

- **Code:** `sleep.go:201-205` merges; `SummarizeSleep` sums (`algorithms.go:347-376`); the unique key folds exact
  copies only (`store.go:640-646`).
- **Evidence (vector):** one source's core 0–60 and 30–90 → summary core **120** min, hypnogram 90. HealthKit
  promises no overlap within a source; it takes re-written copies without deletions.
- **Fix:** union a source's intervals before summing (with A-08's "sum, round once").
- **Moves stored numbers:** yes, on input that breaks the contract only.
- **Verdict (scoring-scientist):** agree S5.

### A-34 · S5 · Learned sleep base: the window's oldest night is judged without its previous day (#43)

- **Doc:** a night counts after an easy day; "no score that day counts as easy" (SCORING.md:713-715).
- **Code:** `learn.go:52` loads 30 rows; `sleep.go:360-376` looks the previous day up among them, so the oldest row's
  previous day is missing and counts as easy, even when its stored strain was 15.
- **Evidence (vector):** 6 qualifying nights + that edge night → estimate **480**; with the earlier day passed in, no
  estimate (7 needed).
- **Fix:** load 31 rows, judge 30.
- **Moves stored numbers:** yes, rarely (`sleep_base_min`).
- **Verdict (scoring-scientist):** agree S5.

### A-35 · S5 · Check-in regularity reads the calendar nights D−1…D−7, not "the newest ≤ 7" (#45)

- **Doc:** "against the circular mean of the newest ≤ 7 prior nights … ≥ 3 of them" (SCORING.md:965).
- **Code:** `store/recovery.go:444-452` collects D−1…D−7; `checkin.go:243-249` only truncates to 7.
- **Evidence (code read):** check-ins on D−2, D−9 and D−10 → 1 prior night, regularity `null`; the doc's words read 3.
- **Fix:** the doc: "of the 7 calendar nights before".
- **Moves stored numbers:** no.
- **Verdict (scoring-scientist):** agree S5; the code's reading is the better one (a midpoint from ten days ago says
  nothing about regularity).

### A-36 · S5 · Fitness's "average" fallback can be a two-sample curve (#50)

- **Doc:** "the workout's stored `workouts.trimp`, which workout scoring computed from that average"
  (SCORING.md:1046-1047).
- **Code:** `workoutLoad` uses the curve from two samples in the window (`compute_steps.go:365-372`);
  `hrcoverage.go:28`; `cmd/api/days.go:251-256`.
- **Evidence (vector):** a 90-min workout, `avg_hr` 150, one heart-rate sample on each side of midnight: neither date
  covers it, and the stored `trimp` is the two-sample curve (5 min, TRIMP 5.9, strain 1.5), not the average's
  105.4 / 15.4. Fitness adds 5.9.
- **Fix:** the doc ("the workout's stored load"), or the average when the curve covers far less than the workout
  (moves Fitness, computed on read, and workout strain if done in `workoutLoad`).
- **Moves stored numbers:** no (doc).
- **Verdict (scoring-scientist):** agree S5; same family as A-04.

### A-37 · S5 · Fitness drops a hidden duplicate's RPE rating; coaching keeps it (#54)

- **Code:** Fitness reads visible workouts only (`store.go:836`, `includeHidden=false`) and the rating from that row
  (`store.go:855`); ratings move only on the same-source fold (`store/recovery.go:838-850`), not when a cross-source
  duplicate is hidden. SCORING.md:1033-1035 states the inheritance for coaching only.
- **Evidence (code read):** a rated copy hidden behind a primary without `avg_hr` and without a rating → Fitness loses
  the rating's load, coaching keeps it. Behind `recovery.checkin` only.
- **Fix:** Fitness takes a hidden copy's rating when the primary has none, or the doc says it does not.
- **Moves stored numbers:** no (computed on read).
- **Verdict (scoring-scientist):** agree S5.
