# P2 review (PR #311, model 2026.12.3)

2 December 2026. Three read-only reviews of the four Codex commits (`b41afdde` A-07, `e1261450` A-24/A-05/A-10,
`d4d10f8b` A-23, `57b36a22` A-01). Lead's hand checks: S1 male 92.07 → 14.4, female 104.73 → 15.3, midpoint
99.27 → 14.9; R2/P3 475 min in bed → 427 asleep, performance 89, before recovery 89 / readiness 89, after null/null;
D2 42, D5 0.

## scoring-scientist

All four rules implemented as written; R2/P3, S1 (three sexes), D2, D5 recompute; each vector test fails on the
parent (read); RYFT Age unchanged; `affects` correct.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | blocker | golden files still 2026.12.2 (`TestGoldenManifest`) | regenerate from CI's Postgres run |
| 2 | should | `user.Sex` used without the profile-body consent check (D310) in scoring and the Fitness RPE read | fix: sex only while the consent names profile body |
| 3 | should | Nutrition `strain_budget.go` compares workout TRIMP with the male reference; women's and midpoint refuel targets move | document in D343 "what moves"; per-sex reference is the owner's call |
| 4 | should | science page :27 "stay empty" overclaims when a resting HR exists | fix with the scientist's sentence |
| 5 | should | API.md :2237/2238/2282 still "scored days" | fix |
| 6 | should | MORNING_SCORE push needs a recovery; phone-only accounts stop getting it | document in D340 |
| 7 | should | changelog text ("wearable night", "Mittelwert") | replace (scientist's text, edited) |
| 8 | nit | science page: midpoint wording, scale open on the female curve | fix |
| 9 | nit | SCORING "What is left alone" heading; version row "rescore 455 days" | fix |

## api-contract-owner

Additive only; `sleep_estimated` correct on DailyScore/SleepSummary and the Swift mirror; `check-api-doc`'s tests pass.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | should | :2196 readiness sentence misleading | fix with the given text |
| 2 | should | :2237/2238 stale "scored days" | fix (same as scientist 5) |
| 3 | should | changelog: `baseline_days` lower / `calibrating` more often after a gap | fix |
| 4 | should | changelog: stored rows change only when rescored; `state` calibrating when readiness null; learned base | fix |
| 5 | should | `sleep_estimated` absent semantics (never false/null; old rows) | fix |
| 6 | should | "wearable night" undefined at :2582/:2591 | fix |
| n | nit | example timestamp moved 05:12 → 04:55 for no reason; carried resting HR; `state` in example; :1151 | fix |

For the iOS lead: `recovery`/`readiness` can be `null` on a phone-only in-bed night; show "no score", not 0 or
yesterday's; `state` is `calibrating` whenever `readiness` is null (not "N nights to go"); with `recovery.checkin`
on, the check-in fills the ring; strain target can be null (fixed band); label sleep as estimated when
`sleep_estimated` is true.

## code-reviewer

Rules sound; walk terminates; SQL valid on PG 11+; `overnightMean` deterministic; outbox untouched.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | blocker | golden files (same as scientist 1) | CI |
| 2 | should | no runtime test that only `details->>'sleep_in_bed_only'` (not other detail keys) triggers re-scoring | add a Postgres store test |
| 3 | should | a sex change re-scores nothing; Fitness RPE uses the current sex at once | document in API.md (recompute after a sex change, as after max HR) |
| 4 | nit | wearable-night `EXISTS` per row in `DailyScores` | accepted (bounded, indexed) |
| 5 | nit | stale comment `cmd/api/syncstatus.go:167` | fix |

## Round 2

- **CI (first run):** `TestEngineSourceFixtures/watch_ring_overnight` (the fixture had no steps or energy; fixed);
  `TestEngineRescoreBehindSeesAStaleCount` (expected the stored-row window; under D341 10-10 holds 11 HRV nights,
  not 20; fixed). Golden files regenerated on CI's Postgres (temporary workflow, run 46968073035, removed again).
- **scoring-scientist on the golden diff:** every move explained. All six golden users have no sex, so A-01 moves
  them to the midpoint; user-a day 16 (phone night) recovery 66 → 56 from the resting HR alone, readiness 70 → 56
  (A-07); user-b's debt after the missing day 9 (A-05), e.g. 361 → 254. A-23 moves nothing (no golden user has two
  overnight sources); no other field moved.
- **security-privacy-reviewer on sex in strain:**

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | blocker | `StrainSex` opens under `NamesProfileBody` (2026-11-28, 2026-12-01), whose §3 lists sex's uses as resting energy and RYFT Age only; an Art. 9(2)(a) consent must name the purpose | fix: a separate, empty list of policy versions that name sex for strain; everyone at the midpoint until a policy PR adds the version and the §3 sentence |
| 2 | should | a sex change leaves strain computed with the old sex until a rescore | documented (D343: recompute after a sex change); §8 wording with the policy PR |
| 3 | nit | sex not re-checked under the consent lock at save | accepted, noted in D343 |
| 4 | nit | coaching load reads sex from the n2r profile, outside `StrainSex` (pre-existing) | out of scope, noted |

## Round 3

- **Fix (8850ffe8):** `model.NamesSexInStrain`, an empty list of policy versions; `StrainSex` reads the sex only
  under it, so every account scores at the midpoint today. CI on c2fb254 had `TestDaysServeTrainingLoad` still on
  the male curve; now 437.4 / 113.4 / 109.3 (lead's hand check: RPE 10 270.876, RPE 8 123.08, + 10.04 + 33.37).
- **security-privacy-reviewer, re-verification:** blocker cleared. Every Strain/workout-load/Fitness path goes
  through `StrainSex`; nil under every published version; tests catch a listed version without the profile-body
  text and pin the open path; user texts claim no use of sex today. Remaining: coaching's n2r sex read without a
  consent check (medium, pre-existing: its own ticket, D343); D343 now says the policy PR also updates the test pin.

## Round 4: Codex review of c9464b1 (r1)

Source: the architect's `docs/work/2026-11-29-codex-reviews/plattform311-c9464b1-r1.md` (root workspace).

| # | Level | Finding | Test (fails on c9464b1) | Fix |
| --- | --- | --- | --- | --- |
| 1 | high | the rescore keeps a sleep base learned from phone nights when the new learner is insufficient | `TestRescoreResetsALearnedBaseThatMeasuredNightsCannotConfirm` (PG, cmd/scoring) | 360b784d: `ReconcileLearnedBase` before the range; `store.ResetLearnedBase` |
| 2 | medium | RYFT Age weeks can mix two resting-HR fallbacks while the rescore is partial | `TestAgeTreatsRowsBeforeTheZoneFallbackChangeAsUnrescored` (ran red on c9464b1) | f415f215: `ryftage.FirstZoneModel` = 2026.12.3 (D339's hold) |
| 3 | medium | a zero reading wins the overnight source | `TestOvernightMeanSkipsUnusableReadings` (ran red on c9464b1), `TestWearableNightNeedsAPositiveHRV` (PG) | 9161d990: drop readings ≤ 0; `hrv_ms > 0` |
| 4 | medium | the learned-base window loses the oldest night's prior-day strain | `TestEngineLearnedBaseReadsTheStrainBeforeItsWindow` (PG), `TestLearnedSleepBaseReadsTheDayBeforeItsWindow` | 360b784d: one extra date for strain only |

The PG tests could not run in this session (no local Postgres reachable); traced by hand and by code-reviewer, CI runs them.
Golden files do not move (generated overnight values are all positive; the generator never runs the estimate).

- **code-reviewer:** no blockers.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | should | "a rerun repeats it to the same base" is false: the window is scored with the base in use, which moves recovery on borderline nights | fixed: the comment, D340 and OPERATIONS say a rerun reconciles again from the rescored rows and can end on another base for such an account |
| 2 | nit | `rescore -days` < 31 leaves window days scored with the old base after a change | fixed: a changed base widens a shorter range to the window |
| 3 | nit | the store test stub still admits 2026.12.1 | fixed: the stub's floor is `ryftage.FirstZoneModel` |
| 4 | nit | `age_rebuild_test.go` comment says 2026.12.1 | fixed |
- **code-reviewer, re-verification (8bbbaa8a, 97ed2d91):** all four cleared, no blockers. New nit, accepted: the
  job's `user rescored` line logs the requested `from`, not the window a moved base widens a short range to.
- **CI on 4631891a: red (`test`).** `d.hrv_ms > 0` is NULL for a NULL `hrv_ms`, so `wearableNightSQL` could be NULL and
  `DailyScores` failed to scan it into a bool (four `internal/scoring` engine tests, `TestTodayRecommendationReads`).
  Fix: `COALESCE(d.hrv_ms > 0, false)`; `TestWearableNightNeedsAPositiveHRV` now reads the rule as a column and through
  `DailyScores`, so a NULL fails it. The new PG tests of this round passed on that run (`cmd/scoring`, `internal/store`).
