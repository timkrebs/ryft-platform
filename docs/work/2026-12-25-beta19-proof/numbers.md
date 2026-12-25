# Beta 19 January: proof for the numbers (part B)

Read from `main` e2f59c04 (25 Dec 2026). Branch `test/beta19-numbers`. Access, consent, sync and training are part A
(another lead) and not covered here.

**Proof classes.** `test` = ran green: `test·local` on this Mac, `test·CI` in the `test` job of this PR (Postgres;
the tests skip without `RYFT_TEST_POSTGRES_URL`, and docker and the compose lock needed approval in this session).
`test·CI` rows ran green in run 51838398064 on c32ff116 (`test` job, `-race`): the job sets `RYFT_TEST_POSTGRES_URL`
for every step (`.github/workflows/ci.yml:223`), the helpers skip only without it, and the new tests have no
skip of their own. `code` = read, not run. `docs` = only documented. `prod: owner` = only production can prove it.

**Gates for every route below.** `auth.Middleware` → App Attest (`APP_ATTEST=warn`) → `betaGate` (`BETA_GATE=off`)
(`backend/cmd/api/main.go:405`). The sleep, day, range and trend routes have no flag, policy or consent gate of
their own. Flag states in the "Open" column are the intended beta states from `scripts/beta_flags.py`; the live
values are `prod: owner` (`scripts/beta_flags.py --policy-in-force 2026-12-17` against production).

## 1. Sleep

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| Day detail sleep | `GET /v1/days/{day}` L4096, `SleepDetail` L4127–L4160 | `cmd/api/days.go:298` (route `main.go:329`) | none | yes | `test·local`: `TestInBedOnlySleepScores` (scored row and `NightSummary` agree on 427 / 89 / 89) | no HTTP test of the sleep block | platform |
| Sleep week / month | `GET /v1/sleep` L4242 | `cmd/api/days.go:476` (`main.go:332`) | none | yes | `test·local`: `TestSleepRangeSummary` (averages; 3 of 7 nights counted; unstaged nights out of `avg_stages`) | no HTTP test | platform |
| Sleep plan | `GET /v1/sleep/plan` L4271 | `cmd/api/days.go:451` (`main.go:333`) | none | yes | `test·local`: `TestTonightPlan`, `TestTonightPlanCalendarEfficiency` | no HTTP test | platform |
| Same night on day, range and plan | L4127 (`total_min` = `sleep_actual_min`), L4263 (`SleepDay` = `SleepDetail` minus `segments`, `need`) | day and range both read `store.SleepNights` (`internal/store/store.go:1778`, called at `days.go:317`, `:497`) through `scoring.NightSummary` (`internal/scoring/sleep.go:128`); the plan reads `ScoreHistory(tomorrow, 7)` (`days.go:465`) and looks forward to tonight | none | yes | `test·CI` (new): `TestBeta19SameNightOnDayAndSleepRange` (`sleep_actual_min` = `sleep.total_min` = the week night's `total_min`; quality, performance, nap, consistency agree; each night once in the week) | the hypnogram `segments` on the day route are rebuilt on every read from raw segments with today's zone (`days.go:365`), not stored, so they can differ from the stored night after a zone change or an unscored deletion | platform |
| Three sleep values | L3651, L3658, L3660, L4132–L4133 | `scoring/compute_steps.go:204` (`sleepNeed`), stored as three columns | none | yes | `test·local`: `TestInBedOnlySleepScores`, `TestRestorativeAndQuality` | `sleep_quality`, `sleep_performance`, `sleep_actual_min` are three columns and null without a night (pointers). Inside `SleepDetail`, deep/light/rem are 0 without stages, flagged only by `has_stages: false` (documented L4136) | — |
| Quality not from duration alone | L3658 | `scoring/sleep.go:458–475` (`NightQuality`, `Restorative`) | none | yes | `test·local`: `TestRestorativeAndQuality`, `TestInBedOnlySleepScores` | **Defect D3**: without stages, restorative = performance, so quality = 0.8·performance + 0.2·efficiency. With time in bed only, efficiency is ~90 by construction (asleep = 0.9 × in bed, `algorithms.go:392`), so quality comes from duration alone; `TestInBedOnlySleepScores` pins quality == performance == 89. Model frozen until 1 Jan | platform (scoring, after 1 Jan) |
| Missing value ≠ measured zero | Conventions L75–L97 | pointers in `model.DailyScore` (`internal/model/days.go:29–92`) | none | yes | `code` | `sleep_performance` is set for any sleep above 0 minutes (`compute_steps.go:207`); API.md L3811 promises null below 60 min (see contradiction C1) | platform |
| Explaining a difference from Garmin / Apple | `model_version`, `computed_at`, `scoring_state`, `need`, `sleep_need_*`, `has_stages`, `sleep_estimated`, `details.sleep_*`; `GET /v1/model` L3560 | `cmd/api/days.go:298`; `main.go:308` | none | yes | `code` | **the source that won the night is computed (`compute_steps.go:129`) but neither stored nor served**; `coverage` (`sleep_source`, `sleep_origin`, `hrv_metric`) is documented (L3607, L3784) but not on `DailyScore`. So an answer can show period, model version and inputs, not the source | platform, then iOS |
| F-44: unstaged minutes | L4131, L4136, L4158–L4160 | `scoring/sleep.go:82` (`SleepStageBreakdown`), `algorithms.go:354` (`SummarizeSleep`) | none | yes | `code` | minutes recorded only as `asleep` count in `total_min` but in no stage row; on a mixed night `has_stages` is true and deep + light + rem < `total_min`. Unstaged minutes are served only in the day route's `segments` (stage `asleep`). The contract says none of this (C3) | platform (API.md), iOS (the app already shows the rest as Asleep) |

### 1a. The sleep test matrix

A night belongs to day D when its segments end between D−1 20:00 and D 13:00 local (`NightWindow`,
`scoring/sleep.go:22`); sleep ending 13:00–20:00 is nap credit (`SplitDay`, `sleep.go:323`). The zone is
`users.tz` only: segments carry no offset (`model.SleepSegment`, `internal/model/sync.go:88`).

| Case | Proof | What it checks | Gap |
|---|---|---|---|
| Wake-up day | `test·local`: `TestSleepWindowsOnRegularDays`, `TestSleepWindowsTileAcrossTransitions` (`scoring/sleep_cutoffs_test.go:82`, `:31`) | the 20:00 / 13:00 / 10:00 cutoffs; windows tile, no gap or overlap | API.md L86 says "the night that ends on D belongs to D"; the 13:00/20:00 rule is not in Conventions (C2) |
| Daylight saving | `test·local`: `TestSleepWindowsTileAcrossTransitions` (Berlin 2026-03-29 and 2026-10-25, Santiago, Havana, New York), `TestSkippedMidnightSegmentCountsOnce`; `test·CI`: `TestEngineSkippedMidnightSleep` | windows tile across the change; a segment across a skipped midnight counts once | — (28 March 2027: see 1b) |
| Naps | `test·local`: `TestSplitNightKeepsTheNightAndTakesTheMorningNap`, `TestSplitDay`, `TestNapMinutes`; `test·CI`: `TestEngineSleepNapConsistencyQuality` | nap kept out of the night (actual stays 480), counts from 20 min, capped at 90, credited to the next night | — |
| Overlapping sources | `test·local`: `TestDedupSleepSourcesCountsANightOnce`, `TestInBedOnlySourceRankedByUnion`, `TestStagedSourcePreservesSleepAndRecovery`, `TestSourceFixtures`; `test·CI`: `TestEngineSourceFixtures` | one source per night: most asleep minutes, then total, then name (`DedupSleepSources`, `scoring/sources.go:115`) | no device priority; the winner is not served |
| Time in bed only | `test·local`: `TestSleepFallbackWithoutStages`, `TestSummarizeSleepInBedOnly`, `TestInBedOnlySleepScores` | asleep = 0.9 × in bed, `sleep_estimated`, Recovery leaves it out | D3 (quality from duration) |
| Missing stages | `test·local`: `TestRestorativeAndQuality`, `TestSleepRangeSummary` | restorative = performance; unstaged nights out of `avg_stages` | mixed staged + unstaged night: no test (F-44) |
| Duration corrected later | `test·CI`: `TestEngineRescoreFollowsEveryInput` (`scoring/engine_rescore_inputs_test.go:37`), `TestDeletionQueuesDaysAndWritesTheEvent` (`cmd/ingest/sync_deletions_test.go:329`), `TestSleepWithIDAdoptsTheRowOfItsNaturalKey`, `TestGarminRewriteThenDeleteKeepsTheRecord` | a later longer night rescores the following days; deleting a segment queues the day it ends | **Defect D4**: ingest queues only the day a segment ends (`cmd/ingest/main.go:599–601`); a segment ending 20:00–24:00 belongs to the next day's night, so adding or deleting it alone does not queue that day. Segments are insert-only (`store.go:828–853`) |

### 1b. Time zones

| Case | Today (proof) | Gap | Who acts |
|---|---|---|---|
| Europe/Berlin, flies 3 h east, setting unchanged | `code`: days are cut in `users.tz`; a 23:00–07:00 night abroad ends 04:00 Berlin, inside the window, so it stays on the right day | no test | platform |
| Flies 9 h west (e.g. Los Angeles), setting unchanged | `code`: a 23:00–07:00 night ends 16:00 Berlin; segments ending after 13:00 are nap credit (≤ 90 min), so `sleep_actual_min` comes out far too low and the night may go missing from the day | **Defect D2** (no per-night offset; samples carry none) | platform (design), iOS (send or set the zone) |
| Zone changed in Profile (`PATCH /v1/me` `tz`) | `code`: `cmd/api/main.go:657` validates, `store.UpdateUserAt` (`internal/store/store.go:434`, `:513`) saves and takes a lock; nothing is queued or rescored. `test·local`: `TestPatchMeRefusesNonIANAZones` (validation); `test·CI` (new): `TestBeta19ZoneChangeLeavesPastDaysAlone` (Berlin → Los Angeles: stored day, recovery, `sleep_actual_min`, `model_version`, `computed_at` unchanged; no `score_queue` or `outbox` row; `GET /v1/days` serves each day once, same values) | past rows keep their day, UTC times and `model_version` (good), but they are not rescored and `daily_scores` has no column for a rescore reason. The hypnogram is rebuilt in the new zone (D5). A later partial recompute across the boundary can put one night on two days or on none: no test | platform |
| No day twice or missing | `test·local`: `TestSleepWindowsTileAcrossTransitions` (pure windows) | no end-to-end test across a zone change | platform |
| No past day rescored without a recorded reason | `code`: only `POST /v1/recompute` (`main.go:740`) and new data rescore past days; event reasons are not written to the row | no recorded reason anywhere on the row | platform |
| Pushes use the zone they should | `code`: `scanRecipient` reads `users.tz`, UTC if invalid (`internal/store/push.go:170–174`, `:239`). `test·local`: `TestMorningExpiresAtSkippedMidnight`, `TestQuietUntilSkippedMidnight` (Santiago) | the stored zone, not the device's: a traveller who does not change the setting gets the morning push at home time | iOS / owner (product call) |
| DST 28 March 2027, Europe/Berlin | `test·local` (new): `TestBeta19BerlinSleepWindowsTile2027` (windows 26–30 March and 29 Oct–2 Nov 2027 meet, no gap or overlap), `TestBeta19BerlinNightAcrossClockChange2027` (23:00 → 07:00 counts once, on the wake day: 420 min on 28 March, 540 on 31 October, no nap credit) | — | — |

## 2. Recovery, strain, focus, health

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| HRV series | L97 (units), L3663, L4415–L4421 | sample types `hrv_sdnn`, `hrv_rmssd` (`internal/model/sync.go:12–13`); scoring reads SDNN only (`scoring/compute_steps.go:100`); baseline 30 days on ln(HRV) (`compute.go:74`, `compute_steps.go:173,189`), minimum 7 days (`algorithms.go:16`) | none | yes (SDNN from HealthKit) | `test·local`: `TestHRVBaselineIsGeometricMean`, `TestDriversHRVUsesTodaysMetric`, `TestDriverRowsUseServedScore` | `daily_scores.hrv_metric` (migration 0042) is never written; RMSSD (Garmin) never becomes `hrv_ms` (**D6**, only matters once Garmin opens). No source or unit on the row (no `coverage`). `Store.Trend` has no test | platform |
| Respiratory rate, SpO₂ | `DailyScore` fields | stored and served (`store.go:1508–1522`, `:1804`); respiratory rate has a baseline and feeds Recovery (`compute_steps.go:190,238`); SpO₂ feeds nothing | none | yes | `code` | neither is a trend metric (`model/trends.go:23–27`) | — |
| `rhr_carried` in baselines | L3664, L3676 | `scoring/compute_steps.go:109–119` (carry), `:176` (out of baseline), `:530` (flag), `:573` | none | yes | `test·local`: `TestCarriedRestingHROutOfBaseline`, `TestCarriedRestingHRIsNotTheDaysSignal`, `TestDayDetailsRestingHRProvenance`, `TestDriversCarriedRHRAndEstimatedSleep`; `test·CI`: `TestBehindHistoryDaysLeavesCarriedRHROut`, `TestScoreHistoryHasData` | — | — |
| `rhr_carried` in trends | L4412 ("same numbers as the matching DailyScore field") | `internal/store/store.go:1898–1900` (`Trend`, `rhr IS NOT NULL` only) | none | yes | `code` | **Defect D1**: a carried day is a trend point; yesterday's reading counts twice in `points`, `avg`, `min`, `max` | platform |
| Day, range and reasons from one computation | L3592, L4096, L3682 | `days()` `cmd/api/days.go:84` and `day()` `:298` both read `store.DailyScores` (`store.go:1800`) and run the same enrichers; drivers `days.go:410–448` on the served score | none | yes | `test·CI`: `TestDaysFitnessTiles`, `TestDaysFitnessTilesHRRDayAndRounding`, `TestTodayRecommendationReads`, `TestDayDriversResponse` | — ; `test·CI` (new): `TestBeta19DayListAndDayDetailServeTheSameScore` (3 days: the range and the day route serve the same score as JSON, minus `drivers`) | — |
| Recovery without a watch | L6573–L6761; supersede L6605–L6607 | `cmd/api/recovery.go:41–45`; `store/recovery.go:107–110`, `:714–748` | `recovery.checkin` flag (`recovery.go:62`), "policy" in `beta_flags.py`; writes need a current grant (`recovery.go:80`), re-checked in the transaction (`store/recovery.go:314`) | yes, when the flag follows the policy (`prod: owner`) | `test·CI`: `TestRecoveryStatusFollowsTheWearableNight`, `TestRecoveryStatusAsksFromFourAndSupersedes`, `TestRecoveryGates`, `TestRecoveryWritesRefuseAConsentRevokedAfterAdmission`, `TestCheckinIsAnIdempotentUpsertAndRescoresTheLaterOnes`, `TestRecoveryCheckinScoresAndIsIdempotent` | the supersede tests seed `daily_scores` by SQL with a row real scoring no longer makes since D434 | platform |
| Late tracker import for the same day | L6605–L6607 | `superseded` is derived on read (`store/recovery.go:187`) | as above | yes | `code` | no end-to-end test (check-in → `POST /v1/sync` with a night → score → status); no record when the wearable supersedes the check-in | platform |
| Two check-in writes racing | RC1 (app request, 2026-11-29) | `store/recovery.go:311–368`: advisory lock (`:317`), `ON CONFLICT … DO UPDATE` (`:338–348`) | as above | yes | `test·CI` (new): `TestConcurrentCheckinWritesAreSerialisedIntoOneRow` (two simultaneous `PutCheckin`, 5 rounds: both succeed, one row, holding one report whole with its own score; documents today, not a precondition) | last write wins, serialised. No `If-Match`, `If-Unmodified-Since`, `base_updated_at` or revision (`recovery.go:162–195`). Options for the owner below | platform (contract with api-contract-owner), iOS |
| Strain 0–21 | L3646 | `scoring/algorithms.go:305–307` (`21·(1−e^(−TRIMP/80))`, one decimal) | none | yes | `test·local`: `TestStrainScale`, `TestStrainCalibrationSentences`, `TestStrainScore` | no clamp, bounded by the formula; `test·local` (new): `TestBeta19StrainStaysOnTheScaleAtExtremeLoad` (0 at TRIMP 0, 21 at 1e6, within 0–21 and never falling up to `MaxFloat64`, 24 h at max HR, HR plus 1e6 muscular load) | — |
| Strain target / personal ranges | L3684, L3978 | `scoring/strain_target.go:67–72` (clamped 0–21); `cmd/api/today.go:53–90`; D437 usual ranges `scoring/drivers.go:76` | `today.strain_target` ("on"); a status period hides it (D433) | yes | `test·local`: `TestStrainTargetRanges`, `TestStrainTargetForm`; `test·CI`: `TestDailyScoreStrainTargetGate`, `TestTargetRecoveryForDayWearer` | the target is a population formula on recovery and load, not a personal range; the personal part is the 30-day usual range driver | — |
| Active minutes once | — | `scoring/fitness_tiles.go:90–123`, hidden duplicates `active_time.go:30–58` | none | yes | `test·local`: `TestActiveMinutes`; `test·CI`: `TestEngineHidesCrossSourceDuplicates`, `TestCrossSourceDoesNotChangeDayStrain` | — | — |
| Active kcal once | — | `active_kcal` from `active_energy` samples only (`compute_steps.go:440`, `compute.go:382`), `DayTotal` keeps the densest source per hour; workout kcal never added | none | yes | `test·local`: `TestDayTotalCountsOverlappingDevicesOnce` (steps, same function) | — ; `test·local` (new): `TestBeta19DayTotalCountsActiveEnergyOnce` (watch 60 kcal and phone 64 kcal in one hour give 60; an hour only the phone saw adds its 31) | — |
| Incomplete week | L3595 (unscored days absent), L4412 (gaps) | `store.go:1800–1806`, `:1898–1900`; `scoring/trends.go:19–24` | none | yes | `test·local`: `TestTrendSummary` (4 points in 7 days, empty → `[]` and nulls), `TestSleepRangeSummary` (`nights` = 3 of 7) | days are absent, never zero-filled; no coverage count on trends (the client counts `points`); training load has `days_with_data`/`window_days`. No Postgres test of a range with missing days | platform |

**Check-in race, options (nothing built).** (a) The app's RC1: optional `If-Unmodified-Since: <updated_at>` or a
`base_updated_at` field, `412 precondition_failed` with the current check-in; absent keeps today's behaviour. (b)
A `revision` integer on the check-in with `If-Match`, like the goal profile (D381, `cmd/api/coaching.go:111–181`).
(c) `If-None-Match: *` for "create only". (b) matches what the app already uses for the goal profile. It needs a
migration and a contract change: platform-architect and api-contract-owner, after the beta unless the owner says otherwise.

## 3. Nutrition and hydration: closed (owner, 25 Dec: one proof each)

Policy in force 2026-12-17 (`deploy/run/config.env:13`) names neither (`model/account.go:111`,
`model/hydration.go:18`); `TestPrivacyPolicyInForce` (`test·local`) pins it. Both need the policy in force **and**
the user's grant to name the feature (`cmd/api/nutrition.go:117`, `hydration.go:65`). Flags today:
`nutrition.diary_enabled` off, `nutrition.enabled` "nobody", `hydration.enabled` off, so the first answer a tester
gets is the flag's `404`. Withdrawal: `DELETE /v1/me/consent` is part A.

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| Food diary reads (`GET /v1/nutrition/meals`, `/daily`, `/summary`, `/goals`, foods) | Nutrition L652 | `cmd/api/nutrition.go:105`, routes `:126–148` | flag → 404; reads have no policy check | no (404) | `test·CI`: `TestNutritionRoutesUseBearerFlagsConsentAndPrivateResponses` (404 with flag off), `TestDraftDiaryReadsAndErasure` (`privacy_beta_test.go:217`, under 2026-12-17) | — | — |
| Food diary writes (meals, custom foods, goals, favourites, glucose, N2R) | L652 | `nutrition.go:114` (`diaryWrite`), store re-check `store/beta.go:120` | flag → 404; else policy and grant must name the diary → `403 consent_required` | no | `test·CI`: `TestBetaScopeWrites` (`privacy_beta_test.go:193`), `TestAPIPolicyRollbackClosesDraftUses` | — | — |
| Food diary erasure (DELETE meals, favourites, glucose, N2R profile, goal profile; export) | L652 | `nutrition.go:111`; `coaching.go:38`; `main.go:317` | no flag, no consent | yes, erasure works | `test·CI`: `TestBetaFlagsKeepWithdrawalAndErasure` (`beta_erasure_test.go:19`, all flags off), `TestOwnerMealExportAfterWithdrawalAndFlagDisable` | — | — |
| Meal photo | L973 | `meal_photo.go:148`, `meal_photo_routes.go:53`, `:141`, `:154` | recognition + diary flags, policy, AI grant | no (404) | `test·CI`: `TestMealPhotoRollout`, `TestDraftStopsAllowListedMealPhotoWithPreviousAIGrant`; DELETE draft and memory: `beta_erasure_test.go:67,78` | — | — |
| Net energy on days | L3938 | `cmd/api/energy.go:63–64` | diary named? | served: `intake_kcal: null`, `missing: ["intake"]` | `test·local`: `TestDayEnergySkipsMealReadWithoutDiaryCoverage`; `test·CI`: `TestDraftDiaryReadsAndErasure` | after opening: "no meals", "diary closed" and "read failed" give the same answer (`energy.go:122`) and unknown kcal counts as 0 (D7) | platform, when it opens |
| Hydration reads / writes | Hydration L6896 | `cmd/api/hydration.go:30–46`, gate `:48–73` | flag → 404; writes: policy names hydration, else 403 in every mode | no (404) | `test·CI`: `TestHydrationConsentMustNameHydration` (all four writes 403 under a non-naming policy, every mode), `TestDraftDiaryReadsAndErasure` (reads, 2026-12-17) | — | — |
| Hydration erasure (DELETE tag, DELETE log, export, account deletion) | L6896 | `hydration.go:38`, `:41`, `:45`, `:48` (DELETE skips every gate) | none | yes, erasure works | `test·CI`: `TestHydrationHTTP` (DELETE without flag), `TestHydrationUnknownLogDeleteEligibilityAndCap` (flag off and consent withdrawn), `TestBetaFlagsKeepWithdrawalAndErasure` (`beta_erasure_test.go:125`), `TestHydrationExportAndErasure` (`store/hydration_test.go:136`, all three tables) | deleting a tag needs its revision; while closed the app can read it from `GET /v1/me/hydration-export` (first page lists tags), answering the app's 2026-12-11 request | iOS |

Food-diary gaps for when it opens (existing tests only): old meals keep their nutrients: **proven**
(`TestNutritionMealLifecycleAndGoals`, item snapshots). One day boundary: **no** (meals dated in their captured
zone, `nutrition/calculate.go:24`; scores and N2R in the account zone, `store/n2r.go:37`; net energy joins the two,
`store/energy_totals.go:36`). Empty complete day vs missing nutrients vs failed read: `/summary` returns every day
of the range, an empty day as `meals: 0, nutrients: {}` (`store/nutrition_meals.go:436–439`, F-46), a failed read
is 500; net energy merges the three (D7). List and totals under parallel edits: separate snapshots, no shared
revision (`nutrition_meals.go:365`, `:413`). No duplicates on retry: `client_request_id` plus hash, proven for
create; a PATCH that committed then timed out answers a bare `409` without a code (`nutrition.go:202`).

## 4. Contradictions between API.md and the code

| # | API.md line | It says | True today |
|---|---|---|---|
| C1 | L3811–L3815 | `sleep_performance` is null below 60 min of sleep; the floor is in SCORING.md | no such floor in code (`compute_steps.go:207`: any sleep > 0) or SCORING.md. The section belongs to the unserved `coverage` |
| C2 | L86 | the night that *ends* on D belongs to D | ends 13:00–20:00 on D = nap; ends after 20:00 = night of D+1 (`scoring/sleep.go:22`, `:323`) |
| C3 | L4131, L4136, L4158–L4160 | four stages; `has_stages: false` = older firmware | mixed nights: `has_stages: true`, stage minutes sum below `total_min`; unstaged minutes not served on `/v1/sleep` (F-44) |
| C4 | L3607, L3784, L4105, L2967 | `coverage` in the example; the morning push keyed on `coverage.status` | `coverage` is not on `DailyScore` (known drift, `internal/model/apidoc_examples_test.go:56,90`) |
| C5 | L97, L3663, L4418–L4421 | `hrv_ms` is RMSSD when `coverage.hrv_metric` is `rmssd`; the HRV trend keeps one metric | scoring writes SDNN only; `hrv_metric` never written; `Trend` has no metric filter |
| C6 | L43, L6896 | hydration "not served yet" | routes registered (`hydration.go:30–46`), closed by flag and policy |
| C7 | L6912–L6913 | with `CONSENT_ENFORCE=off`, hydration writes bypass the consent gate | the policy in force must name hydration in every mode (`hydration.go:65`) |
| C8 | L654 | diary writes need consent "under `on` or `warn`" | a naming grant is needed in every mode (`nutrition.go:117`) |
| C9 | L3938 | `intake_kcal` null without a meal or with both flags off | also null whenever the policy or grant does not name the diary: every account today |
| C10 | L82, L96 | `POST /v1/nutrition/recognition/image` not served yet | registered (`main.go:408`), closed by flag and policy |

## 5. Defects (shortest reproduction)

| # | P0? | Request | Expected | Got | Where |
|---|---|---|---|---|---|
| D1 | P0 | a day with `rhr` 52, next day without its own reading (carried 52); `GET /v1/trends?metric=rhr&range=7d` | one point at 52 | two points at 52; `avg`/`min`/`max` weighted by the copy | `internal/store/store.go:1898–1900` |
| D2 | P0 | `users.tz` Europe/Berlin, sync a night 23:00–07:00 America/Los_Angeles; `GET /v1/days/{wake day}` | `sleep_actual_min` ≈ 480 on the wake day | the part ending after 13:00 Berlin is nap credit (≤ 90 min); night short or missing | `scoring/sleep.go:22`, `:323`; no offset on `model.SleepSegment` (`model/sync.go:88`) |
| D3 | not P0 (frozen model) | an in-bed-only night of 8 h | a quality that is not just duration | quality == performance (89) | `scoring/sleep.go:458–475`, `algorithms.go:392`; pinned by `TestInBedOnlySleepScores` |
| D4 | not P0 (narrow, read not reproduced) | correct or delete only a sleep segment that ends 21:30 on D, D+1 already past | day D+1 rescored | only day D queued; D's row does not change, so the walk (`scoring/compute.go:182–229`) never reaches D+1. When D+1 is today the regular scoring pass covers it; a past D+1 keeps the old night | `cmd/ingest/main.go:599–601` |
| D5 | not P0 | `PATCH /v1/me {"tz": …}`, then `GET /v1/days/{past day}` | hypnogram and summary from one zone | `segments` rebuilt in the new zone, summary from the stored row | `cmd/api/days.go:363–371` |
| D6 | not P0 (Garmin preview only) | a Garmin-only account with RMSSD | `hrv_ms` from RMSSD, `hrv_metric: rmssd` | no HRV | `scoring/compute_steps.go:100` |
| D7 | not P0 (closed) | diary open, meals without kcal | intake unknown | `intake_kcal: 0`, net energy a deficit | `cmd/api/energy.go:122` |

## 5a. Open cases (no test written in this run)

Hypnogram vs stored night after a zone change (D5); a 9 h westward trip end to end (D2, would fail today: not
committed); a mixed staged + unstaged night (F-44, waits on the contract wording); check-in then a late tracker
import end to end; `/v1/days` and `/v1/trends` with missing days through Postgres; the carried-RHR trend (D1, would
fail today: not committed); a recompute across a zone change.

## 6. Tasks for iOS

- Treat stage minutes below `total_min` as Asleep (already done per F-44); no stage is lost.
- Do not compute a percentage of the strain target (Direction Today 1): there is no denominator on the server.
- A trend has no coverage count: count `points` against the range, and show gaps, not zeros.
- Delete a hydration tag while closed with the revision from `GET /v1/me/hydration-export`.
- Until RC1 is built, keep the GET-before-replay on check-ins.
- A traveller: until D2 has a design, tell testers to set the zone in Profile when they travel.

## 7. Needs the owner

- Two open PRs claim privacy version 2026-12-23 with different scopes: #431 (draft) adds hydration
  (`hydrationPolicyVersions = "2026-12-08 2026-12-23"`), #462 (Garmin) does not. One number, two texts.
- `prod: owner`: `scripts/beta_flags.py --policy-in-force 2026-12-17` against production, to confirm
  `recovery.checkin`, `today.strain_target`, `nutrition.*` and `hydration.enabled` are as listed.
- Decide whether D1 and D2 are fixed before 19 January (D1 is small; D2 needs a design).
