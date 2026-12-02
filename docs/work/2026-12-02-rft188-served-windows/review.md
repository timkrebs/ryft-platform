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
