-- RYFT Age (docs/DECISIONS.md D336): the api strips the per-day heart-zone keys (heart_zone_minutes,
-- hr_minutes_awake) from daily_scores.details at a withdrawal, at a birth-year change and in its tick's
-- sweep. A column grant: the api may change details and no other column of daily_scores (it keeps
-- SELECT and DELETE on the table). The RLS policy daily_scores_services (0009) already admits ryft_api.
--
-- The sweep (and each strip) finds the days that still hold either key by (user_id, day). A partial index on
-- exactly that predicate keeps the tick from reading every day row of every account that does not name RYFT Age
-- (D336). The store writes the predicate in this very form (`details ?| array[...]`, store.hasHeartZoneKeysSQL) so
-- the planner can use the index; change the two together. It is built now, in this file, while it matches no row
-- (the flag is at 0 % and no privacy version names RYFT Age): the index stays empty and the build is one pass over
-- the table that writes no entry. The pass holds a SHARE lock on daily_scores (scoring's writes wait), which is
-- short while the table is small.
--
-- Additive. Rollback re-pins the previous api image and leaves the grant and the index in place (unused by it).
-- The migrator runs this in a transaction (so no CONCURRENTLY). Bound the wait for the table lock (D116).
SET LOCAL lock_timeout = '5s';

GRANT UPDATE (details) ON daily_scores TO ryft_api;

CREATE INDEX IF NOT EXISTS daily_scores_ryft_age_keys ON daily_scores (user_id, day)
    WHERE details ?| array['heart_zone_minutes','hr_minutes_awake'];
