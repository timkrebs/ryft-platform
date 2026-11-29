-- The workouts whose window this date's integrated heart-rate curve covers (D321): scoring writes, with the row's
-- trimp, the ids of the workouts (this date's and the day before's, hidden duplicates included) with at least two of
-- the date's de-duplicated heart-rate samples inside their window, sorted. The api's training load adds a workout's
-- average-heart-rate or rating fallback only when no row lists it, so the fallback follows what each rollup
-- integrated, not a recount of the live samples. NULL: the row was rolled up before 0074 (the api's rule for it is in
-- SCORING.md → Training load); '{}': rolled up, no workout covered. The grants on daily_scores are table-level
-- (0009: scoring writes, api reads); notify's column grant (0015) does not need it. Additive: a revert leaves the
-- column, which nothing then reads.
ALTER TABLE daily_scores ADD COLUMN IF NOT EXISTS hr_workouts uuid[];

COMMENT ON COLUMN daily_scores.hr_workouts IS
  'Workouts whose window holds >= 2 of this date''s de-duplicated heart-rate samples, as the rollup integrated them (D321). NULL: rolled up before 0074.';
