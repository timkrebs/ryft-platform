-- The working sets of an account by completion time (D309): GET /v1/days/{day} reads the 14-day fatigue window and
-- the 90-day lookback of last_trained_at through this index instead of the account's whole set history
-- (session_sets_exercise). Partial like the statement (store.muscleHistorySQL): completed sets, no warm-ups.
-- 0076 and 0077 are taken by the open #270 and #271.
--
-- Locks and size: a plain CREATE INDEX takes SHARE on session_sets, which blocks writes (sync's set upserts wait,
-- reads go on) for the length of the scan; the migrator runs each file in one transaction, so CONCURRENTLY is not
-- available (as 0030, 0058). At beta size that is well under a second. lock_timeout bounds the wait for the lock, not
-- the build: a build that cannot start fails the migrate job and the old revision keeps serving.
--
-- Rollback = re-pin the images: the index stays and costs only its upkeep; nothing else reads it. IF NOT EXISTS
-- makes a rerun a no-op.
SET LOCAL lock_timeout = '5s';

CREATE INDEX IF NOT EXISTS session_sets_user_completed
    ON session_sets (user_id, completed_at) WHERE completed_at IS NOT NULL AND NOT is_warmup;
