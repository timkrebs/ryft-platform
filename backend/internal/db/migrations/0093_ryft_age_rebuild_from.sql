-- The oldest RYFT Age week a check-in delete erased and the next read has not rebuilt yet (RFT-186, the architect's review
-- of #306). A delete erases every stored window that holds the wake date (store.eraseAgeWeeksForCheckin), up to 13 weeks.
-- GET /v1/age evaluates the newest 12 weeks or goes back to the oldest stored row, so with a run of stored weeks the
-- erased ones lay behind that boundary and were never rebuilt. The delete now sets this date to the oldest week it erased
-- (LEAST with a date already set), in the statement that advances age_rev. The read extends its range back to it (at most
-- to the 52-week keep range), and the save clears it under lockApply once it has written the rebuilt weeks
-- (store.SaveRyftAgeWeeks; the age_rev check guarantees it is the date the read saw). A date, no health value.
-- Additive: nullable, no default, no rewrite (as 0091). The revision before this one never reads it; rollback leaves it.
-- The services' table-level grants on users cover the new column (0009: ryft_api has SELECT, INSERT, UPDATE, DELETE).
-- 0093: 0092 is the latest on main; the migrator applies by set.
-- The migrator runs this in a transaction. Bound the wait for the lock on users (D116).
SET LOCAL lock_timeout = '5s';

ALTER TABLE users ADD COLUMN IF NOT EXISTS age_rebuild_from date;
