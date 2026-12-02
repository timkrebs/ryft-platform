# Review: audit fixes P4 (RFT-173)

## scoring-scientist (read-only, on the Codex draft, 2026-12-02)

No blockers. The derivation (0.7317 TRIMP/min at 60 % HRR) and vectors B2, B6, B7, B8 recompute by hand. One
calibration path remains.

**Should-fix**
1. **Quick gate looks only at the first workout** (`strain_budget.go` quick loop; pinned by
   `strain_budget_test.go`). A 65-min jog at strain 4 (TRIMP 16.9, w 0.355, 23.1 load min → low, 245 g) plus a
   10-min walk 8 h later → ultra, 700 g: C-23's jump again. Causes: endurance qualifies on > 60 min alone, and the
   next session need not be demanding. Fix: require load on both sessions.
2. **Same-sport pieces keep the whole workout's strain** (`wearables/workouts.go` `Slice`): strain is not scaled
   by the piece's share, so the leftover piece's weight is inflated. Apple walk 08:00–10:00 strain 8 + Garmin FIT
   walk 08:00–09:00 → 82.4 load min, high (Apple alone: 52.4, moderate).
3. **Partner workouts never carry a strain**, and `Reconcile` drops the Apple strain when a FIT copy wins (it
   carries RPE, muscular load and session, not strain). A 2-h ride at strain 14 → high; the same ride also as a FIT
   file → weight 0.5, moderate.
4. **Strain 0.0 vs 0.1** (`strain_budget.go` `workoutIntensityWeight`): 0 counts as missing (w 0.5), 0.1 as
   measured (w ≈ 0.01). A stored 0 means both "no heart rate" and "measured zero".

**Notes**
- 60 % HRR reference: conservative but defensible if written in SCORING.md (w 0.26/0.39/0.55/0.75 at
  40/45/50/55 % HRR; a 90-min ride at 50 % gets 5 g/kg where Thomas's "high" starts at 6). Unknown 0.5 ≈ 48 % HRR.
- Calibration: no Go reader of `caffeine_half_h`/`alcohol_sensitivity` left. Pre-existing: any item with a
  caffeine field marks the night observed, so sparse logs enter as 0 mg.
- Stale 1.0.0 nightly breakdowns keep feeding coaching (previous night's tags, logged exposure) until the
  recompute; `-days` is capped at 120. The version check also replaces valid past calibrations of non-coaching
  accounts with today's value on a past night's first refresh: say so.
- C-01: no red flag. REST/ZONE2 have no carbohydrate floor: 60 kg, FFM 45, base 1,300 → 78 g, below the 130 g/day
  reference intake.

## code-reviewer (read-only, PR #302 at fb8647cc)

No blockers. Plan floors, load sweep, turnaround, Reconcile, store SQL types, contract and test inserts checked
sound.

**Should-fix**
1. `cmd/api/n2r_recompute.go` + `RecomputeN2RNights`: accounts without a consent to the current policy (2026-12-01
   asks everyone again) are skipped silently and not counted; their older nights stay 1.0.0 after the job is
   deleted. Count `no_consent`, and tell the owner to rerun after re-consents.
2. `n2r_recompute.go`: the failure log drops `err`; `scoring rescore` logs it.

**Nits**
- `wearables/workouts.go` `Model()`: `positive(w.Strain)` makes a measured 0 nil under coaching (0.5) while the
  non-coaching path gives 0.
- `plan.go`: `race_window` is unreachable for FAT_LOSS (RACE/carb-load only for race goals).
- `n2r_calibration.go`: dropping a 1.0.0 night's half-life depends on today's coaching state, not that night's.

## Lead's disposition

| # | Finding | Done | Test |
|---|---|---|---|
| 1 | Quick gate | Fixed: the next completed workout must open a refuel window too (a planned `next_workout_start_at` counts as declared); the turnaround raises only a day that is already `high` (it still extends the first window to 4 h) | `strain_budget_test.go`: jog + walk → low 245 g; two easy jogs → moderate; two hard runs → ultra; run + walk → high, 2-h window |
| 2 | Sliced strain | Fixed: `Slice` gives a piece `21·(1 − (1 − s/21)^share)` (TRIMP × share, same rate) | `TestReconcileSlicesAndCarriesStrain` (strain 8, half → 4.48) |
| 3 | Partner strain | Fixed where an Apple copy exists: `Reconcile` carries its strain to the partner file that wins. Partner-only workouts still have none (weight 0.5): open, D345 | same test (FIT wins, strain 14 kept) |
| 4 | Strain 0 | Fixed: 0 with a heart rate is measured (weight 0); 0 or nil without one is missing (0.5) | C-02 table: two yoga rows |
| note | 60 % HRR, 0.5 | Written into SCORING.md with the 50 %-HRR example | — |
| note | Past calibrations | Narrowed: only a 1.0.0 night of a coaching day without an explicit half-life drops its saved value; all other nights keep their snapshot | `TestN2RRecomputeRewritesPastNight` (6.125 kept on a non-coaching night) |
| note | REST carbohydrate | 130 g/day floor (adult RDA) on every day | `TestPlanRestDayKeepsCarbohydrateRDA` (60 kg → 1,312 kcal, 130 g, `macro_floors`) |
| note | Sparse caffeine logs enter as 0 mg | Pre-existing, not in scope: left open | — |
| note | 120-day cap | N2R exists since 2026-11-24 (D268), so 60 days covers all of it | — |

code-reviewer: **1** fixed (`RecomputeN2RNights` returns `enrolled`; the job logs `n2r recompute skipped, no
consent` and counts `no_consent` in the done line; OPERATIONS.md says to rerun after re-consents). **2** fixed (`err`
logged). Nit `Model()` strain 0: kept as nil on purpose: under coaching `readWorkoutFacts` reads
`coalesce(w.strain,0)` and partner rows a literal 0, so a 0 there is not a measurement. Nit `race_window` for fat
loss: unreachable today, kept in the open set (harmless if a fat-loss race date is ever allowed). Nit coaching state
of a 1.0.0 night: accepted; coaching exists only for the owner, who is still enrolled.

"Fails before" checked by the lead with the old `plan.go` and `strain_budget.go` under the new tests: C-01 gives
1,901 / 2,776 / 3,651 / 2,730 kcal (the audit's table), C-02 gives B7 high 560 g and B8 ultra 700 g, C-23 fails, the
floors and RDA tests fail. C-04 (old points 8 / 7 / 3.5) and C-24 (0 g) were run red by Codex. The Postgres-guarded
store tests (C-03 REC1, the coaching calibration, C-26 store, the recompute) did not run locally; CI runs them.

## Architect (Codex, adversarial, `--base origin/main`, on f94eb8b) and the one fix round

| # | Finding | Reproduced on f94eb8b | Fix (one rule, one choke point) | Test |
|---|---|---|---|---|
| H1 | Fueling minimum above the day's carbs | Yes: 223 g budgeted vs 240 g during a 4-h key ride (60 kg, FFM 45, base 1,700), and the planned exercise dropped out at the start | `periodization.Plan`: the fueling card is computed first and the carb floor includes `CarbMinGPerH × hours`; `store.plannedExerciseKcal`: the planned session counts from before its start until a measured workout or the day's end | `TestCarbTargetCoversSessionFuelingMinimum`, `TestPlannedExerciseCountsFromTheStartUntilMeasured` |
| H2 | Sparse caffeine logs as true zeros | Yes (score level): a 0 mg item + a coffee without amount gave a non-nil comparison value, which f94eb8b persisted as the pair | `score.CaffeineCalibrationMg`: the pair is written only when every item to bedtime has a known caffeine amount; tuning gates on it | `TestCaffeineCalibrationMgNeedsCompleteExposure`; CI: `TestN2RCalibrationIgnoresIncompleteCaffeineLog` |
| M1 | Ultra without a qualifying session; fragments as two workouts | Yes: 301-min walk → ultra 700 g; 61 + 61 split run → ultra, 406 g (unsplit: high, 105 g) | `workoutBudget`: ultra from load needs a qualifying session; `joinSessions` merges same-activity pieces ≤ 1 min apart before qualification, windows and turnaround | `TestUltraNeedsQualifyingSessionM1`, `TestReconciledFragmentsAreOneSessionM1` |
| M2 | Measured zero strain dropped by coaching | Yes (unit): `Model()` returned nil for a measured 0 | `wearables.Workout.StrainKnown` from `w.strain IS NOT NULL`; Model, Slice and Reconcile carry it | `TestMeasuredZeroStrainSurvives`; CI: `TestCoachingKeepsMeasuredZeroStrain` |
| M3 | Learned expenditure resets after 45 days | Yes: 46-day gap → 0, want 2,450 | `readEarlierFrozenTDEE` (PK lookup, `LIMIT 1`) seeds `latestFrozenTDEE`, no age limit | `TestLatestFrozenTDEEReachesPastTheWindow`; CI: `TestCoachingBaseSurvivesMissingFrozenForecast` (2 and 46 days) |
| M4 | Live tick ahead of the recompute | Not locally (needs Postgres); by code: f94eb8b committed one night per transaction (`n2r_calibration.go:133`), so the tick could tune in between | `RecomputeN2RNights`: one transaction per account; `resetN2RCalibration` first (locks the profile row the tick locks), then the nights oldest first with tuning | CI: `TestN2RRecomputeRebuildsCalibration`, `TestN2RRecomputeHoldsAccountLock` |
| M5 | Retired half-life relabelled 1.1.0 | Yes: kept 7 h after unenrolment / explicit setting | `keptN2RHalfLife`: NULL/1.0.0 rows never contribute; a rebuild ignores every saved value | `TestKeptN2RHalfLifeByRecordedProvenance` |

The 130 g floor is the adult RDA (IOM DRI 2005), cited in D344 and SCORING.md. Consequence of H2 for the owner:
foods imported without a caffeine value (most OFF items) make the night incomplete, so calibration learns more
slowly and stays nearer the 5 h prior.

### code-reviewer on the fix round (read-only, uncommitted diff on f94eb8b)

No blockers; all seven findings addressed; UNION column count (24) and lock order (profile, then baselines) checked.
Should-fix: (1) the rebuild transaction has no time limit and the tick (8 s) waits on the profile row; (2)
`TestN2RRecomputeHoldsAccountLock` passes on the old code too (M4's red test is `TestN2RRecomputeRebuildsCalibration`);
(3) `processed_at=now()` is the transaction start, so inside one rebuild transaction a rewritten night is hidden from
the next nights' coaching history (`processed_at<=asOf`); (4) the reset clears pairs of the whole account while
`-days` may be shorter than the 29-day tuning lookback. Nits: hiking > 60 min qualifies at any intensity; H2 is strict
(catalog items without a caffeine key); `joinPiece` keeps the first piece's AvgHR.

Lead's disposition: (1) fixed in part: each account's rebuild gets two minutes (`recomputeAccountTimeout`), so a
stuck account cannot hold its profile row for the whole job; the tick still waits on the row during a rebuild
(8 s, retried next minute, one-off job, coaching only for the owner): `SKIP LOCKED` in the tick is left for the
owner. (2) kept as an extra guard; M4's red test is `TestN2RRecomputeRebuildsCalibration`. (3) fixed: a rebuild
stamps its nights with the job's `now` (`coalesce($17, now())`; the tick unchanged). (4) fixed: `-days` is 30–120
(29-day lookback and today). Nits: hiking left as D345's endurance rule (open in D345); H2's strictness accepted and
reported to the owner; AvgHR of a joined session unused by the tier rules, left.
