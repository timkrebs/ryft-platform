# RFT-188 review (code-reviewer, 2026-12-02, on the Codex draft)

No blockers. The stored paths behave exactly as before in every zone. In normal zones the served paths give the same
answers as before. The platform lead made the fixes.

| # | Sev | Where | Finding | Fix | State |
|---|-----|-------|---------|-----|-------|
| 1 | should | `scoring/strength.go` | Any shown target that differs from the replay was treated as a late sync, so lowering a plan target (100 → 80) was lost. | `ShownKG` counts only when it equals a target the replay served before; test "plan edit ignores an older shown" | fixed |
| 2 | should | `cmd/api/days.go` `dateRangeAt` | The default `from` changed from today − 29 to `to` − 29 for every user. | The default stays today − 29, stepped on the civil date; test cases added | fixed |
| 3 | should | HRR tests | Deleting `HRRMean` lost the 0 / 120 / 121 bound cases and the month-13 case. SCORING.md still named the deleted tests. There was an orphan comment. | `TestDaysFitnessTilesHRRDayAndRounding` gains the bounds day; `TestDayBoundsIn` added; SCORING.md updated; the comment removed | fixed |
| 4 | should | `docs/OPERATIONS.md` | The rollback SQL was incomplete. | A full query (sessions by plan day or by plan exercise, `-infinity` plans included, built-in plans too) and the cost | fixed |
| n1 | nit | `localday.ClockIn` | A wall time inside a skipped hour lands at 01:00. | Documented and pinned in `TestClockIn` | fixed |
| n2 | nit | `internal/localday` | The package had no tests. | `day_test.go` | fixed |
| n3 | nit | shown target | No Postgres test runs the field through `PlanExerciseAttempts` to `GET /v1/plans/today`. | Left: the store round-trip and the pure rule are tested | open |
| n4 | nit | `TestEditableSkippedMidnight` | It passes on the old code too. | Kept as a regression guard for the civil-date change | wontfix |
| n5 | nit | `docs/STATUS.md` | The "On merge" entry had no exact commands. | Added | fixed |

# Architect review (Codex, against origin/main, on 8766ed51): the one fix round

| # | Sev | Where | Finding | Fix | State |
|---|-----|-------|---------|-----|-------|
| A1 | high | `scoring/strength.go:508-529` | Late sync can discard a displayed target: 101 kg start, +1 kg, deload after 1 miss; B met 100 → 102.5, C lifted 100 vs 102.5 → 92.5; a late missed A replays to 102.5 (C credited as met). | Reproduced (`TestNextTargetKGLateSyncAfterDeload` got 102.5). Option (b) with the scoring-scientist: `NextTargetKG` ignores `ShownKG` (the D349 rule again), field stored; the sequence gives 92.5; `TestNextTargetKGIgnoresShown`. Late-sync improvement left for the owner (D352). | fixed |
| A2 | medium | `cmd/api/days.go:449-461` | Strain lists sessions from the civil window, but its stored load uses the scoring window (Santiago 23:30 on 09-05 feeds 09-06). | Scoring's legacy day window for `strain.sessions`; `TestDayStrainSessionsScoringWindow` (Postgres: runs in CI only; local Postgres refused in this session) | fixed |
| A3 | medium | `localday/day.go:34-45` | Skipped wall times can resolve after the transition (Cairo 2026-04-24 00:30 → 01:30). | Reproduced (got 22:30 UTC). `ClockIn` compares with the first instant's wall clock first; Cairo cases in `TestClockIn` | fixed |
| A4 | medium | `docs/OPERATIONS.md:2931-2942` | The rollback cutoff update reclassifies pre-window attempts. | SQL removed; one paragraph: a rollback past #305 is the owner's call, repair needs rollback intervals | fixed |
| A2-n | nit | `cmd/api/days.go:456` | (code-reviewer on bab961dd) `strain.sessions` and `workouts` use different windows on a skipped-midnight day. | One sentence in D352 | fixed |
