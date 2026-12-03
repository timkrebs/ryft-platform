# A3 · Review record

## Hand-backs (recorded on arrival)

### scoring-scientist (rules 1–2), 2026-12-03

- Files: `periodization/plan.go` (Plan → internal `plan()`, same expressions; bit-for-bit test), `periodization/deficit.go`
  (new), `periodization/availability.go`, `scoring/brief.go`; tests `periodization/deficit_test.go`,
  `scoring/brief_fuel_test.go`. SCORING.md untouched; every vector matched exactly.
- Call order: `periodization.CompleteAvailability(days, mass, ffm, sex, recovery)` → `scoring.EvaluateBriefFuel(hasPlan,
  history, taggedYesterday, avail)` → `term.Inputs(&in)` → `scoring.EvaluateBrief(in)` (+ `DeficitSignals`) →
  `periodization.DecideDeficit(frozenPlan, goal, term.AvailRED, signals)` → `periodization.ClassFromTarget(class,
  planned, target)` → `periodization.Variant(frozenPlan, fit, d, class)` → `scoring.BriefFuelDecided(...)`.
- Frozen rows must save a `periodization.Fit` beside each plan: `fit`, `recovery_off_fit`, `protective_fit`,
  `protective_recovery_off_fit`. Pre-A3 rows (no fit) serve their plan unchanged, no decision.
- Coaching version: `coachingModelVersion` `store/coaching_eval.go:23` 1.2.0 → 1.3.0, and add 1.3.0 to
  `seedingModelVersions` (`store/coaching.go:649`) in the same change (else forecasts stop seeding → stored calorie
  targets move). Do not touch `N2RVersion` or `verifiedN2RExposureVersions`.
- Tests: `TestBriefDeficitVectorsE18`, `TestBriefDeficitF2FuelBlock`, `TestCoachBriefFuelF2Served`,
  `TestBriefDeficitSingleSignalsNeverMove`, `TestBriefVariantsKeepProteinAndFillCarbohydrateFirst`,
  `TestBriefClassFromTarget`, `TestCompleteAvailabilityE15d`, `TestCoachBriefFuelE15d`, `TestCoachBriefFuelTermVectors`,
  `TestCoachBriefShiftFloor`.
- Store gaps for the draft: (1) `store/coach_brief.go:171,:236` pass the raw saved plan's energy as `ref`, ignoring
  `recovery_off`/protective; (2) frozen days can't compute `avail` (need carbs, net exercise, high-strain days,
  recovery markers); (3) the read doesn't pass D − 1's `underfueled_high_strain` tag.
- Choices to confirm: reason values rounded (`fuel_low`, `underfueled_yesterday` whole kcal; `availability_*` one
  decimal); `active` after `loosened` reports `deficit_resumed`.

### platform-architect (design for 3–5), 2026-12-03

- `design.md` in this folder, D379/D380 drafts. No Terraform or topology change.
- notify computes the brief and writes the log (needs the fuel term for `COACH_GUARDRAIL` anyway); read-only grant
  expansion for `ryft_notify` incl. nutrition, alone in 0100. The brief moves to `internal/coach`. The `scored` event
  is the trigger (scoring enqueues at the MORNING_SCORE hook and at end of day via a scoring tick step; body gains
  `due`); each delivery processes every pending record up to its day. 0097: decisions, pending records, due markers
  (the due marker survives a withdrawal so the end-of-day fallback can't rebuild an erased day). Guardrail
  once-per-period via `notifications_sent`; `since` looked up 14 days back (60 if the walk hits the limit). Morning
  body depends on the flag alone.
- Found: "first final" isn't implemented in Go (due moment tied to the MORNING_SCORE hook); scoring produces no brief
  data so gets no `PRIVACY_POLICY_VERSION`; API's `MORNING_SCORE_BODY_BRIEF` example omits `loc-args` while the payload
  always writes `[]` (fix the doc); `since` unbounded in the contract (14 days); check-in-only accounts never get
  `COACH_GUARDRAIL`; a guardrail claim reveals an episode (D380 deletes claims on withdrawal; January text should
  mention them); rollback: remove the version from the naming list rather than revert once a version names the log.
