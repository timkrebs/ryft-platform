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

"Fails before" checked by the lead with the old `plan.go` and `strain_budget.go` under the new tests: C-01 gives
1,901 / 2,776 / 3,651 / 2,730 kcal (the audit's table), C-02 gives B7 high 560 g and B8 ultra 700 g, C-23 fails, the
floors and RDA tests fail. C-04 (old points 8 / 7 / 3.5) and C-24 (0 g) were run red by Codex. The Postgres-guarded
store tests (C-03 REC1, the coaching calibration, C-26 store, the recompute) did not run locally; CI runs them.
