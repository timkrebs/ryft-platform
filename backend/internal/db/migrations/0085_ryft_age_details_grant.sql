-- RYFT Age (docs/DECISIONS.md D336): the api strips the per-day heart-zone keys (heart_zone_minutes,
-- hr_minutes_awake) from daily_scores.details at a withdrawal, at a birth-year change and in its tick's
-- sweep. A column grant: the api may change details and no other column of daily_scores (it keeps
-- SELECT and DELETE on the table). The RLS policy daily_scores_services (0009) already admits ryft_api.
--
-- Additive. Rollback re-pins the previous api image and leaves the grant in place (unused by it).
-- The migrator runs this in a transaction. Bound the wait for the table lock (D116).
SET LOCAL lock_timeout = '5s';

GRANT UPDATE (details) ON daily_scores TO ryft_api;
