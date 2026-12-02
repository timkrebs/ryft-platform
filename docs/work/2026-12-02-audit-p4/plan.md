# Audit fixes P4: coaching energy and Nutrition-to-Recovery (RFT-173)

2 December 2026 · platform-lead · from `origin/main` `a629381` · findings: `docs/work/2026-12-01-metrics-audit/findings-c-nutrition.md`
(#300). One PR: `nutrition: targets inside the energy budget, load tiers, one calibration (RFT-173)`.

| Ticket | Finding | Fix | Test (fails before, passes after) |
|---|---|---|---|
| T1 | C-01 (S1) | Plan: protein first, fat to its floor, carbohydrate to what remains; a carbohydrate floor (130 g every day, 3 g/kg on MODERATE/KEY, 4.5 on protective days, the class target on RACE and carb-load); floors that don't fit suspend the deficit with `deficit_suspended_reason: macro_floors` (additive field) | C-01 evidence table, a floors-don't-fit case |
| T2 | C-23 (S1) | The sub-10-hour turnaround only for a workout that opens a refuel window | two 10-min walks 9 h apart → `low`, 245 g |
| T3 | C-02 (S2) | Tier from load minutes: wall minutes × an intensity weight from the workout's strain (TRIMP rate against RYFT's strain model at 60 % HRR, capped at 1; unknown 0.5, HIIT/strength load ≥ 12 → 1), overlaps counted once | B2, B6, B7, B8 |
| T4 | C-03 + C-27 (S2) | `evaluation.Recovery` removed; doc 10's caffeine rule (fixed 5 h exposure, NULL exposure left out) for every account; no alcohol calibration | engine and store tests |
| T5 | C-24 (S2) | `MuscularLoad` and `SessionID` carried through `readWorkoutFacts` → `Reconcile` → `Model()` | 60-min strength, load 13 → 35 g |
| T6 | C-26 (S2) | Learned expenditure starts from the latest frozen forecast, not 0, when yesterday's is missing | helper test 2,600 kept |
| T7 | C-04 (S2) | One EPA+DHA scale (doc 09: 250 mg = 10) shared by both scores | O1: 500 mg → 10, 250 → 10 |
| T8 | — | N2R 1.1.0, coaching 1.1.0 (Nutrition Score unchanged: no rule in it moves), changelog EN/DE in doc 10, D344–D347, `api n2r-recompute` for the stored nights, OPERATIONS runbook | flag bounds, store test |

**Owner:** Codex drafts (one run, `.codex-prompt.md`), the lead owns, checks C-01 and C-23 by hand; the scoring-scientist
checks the tier rule and the calibration (read-only). **Not touched:** `internal/ryftage`, the heart-zone code and the
model version in `internal/scoring` (P1). **Migrations:** none. **Rollback:** revert the merge; stored nights written
at 1.1.0 are rewritten by the next tick (yesterday, today) or the recompute job; frozen plans stay as served (D295).

**Needs the owner (after merge and the deploy):** the one-off Cloud Run job `api n2r-recompute` (OPERATIONS.md →
Rescoring → Nutrition-to-Recovery nights).
