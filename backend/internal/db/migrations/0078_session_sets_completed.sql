-- The working sets of an account by completion time (D309): GET /v1/days/{day} reads the 14-day fatigue window and
-- the 90-day lookback of last_trained_at through this index instead of the account's whole set history
-- (session_sets_exercise). Partial like the statement (store.muscleHistorySQL): completed sets, no warm-ups.
--
-- Locks and size (as D284's 0058): the migrator runs each file in a transaction, so CREATE INDEX CONCURRENTLY is not
-- available; plain CREATE INDEX holds a SHARE lock on session_sets (blocks writes, not reads: Train's set saves wait)
-- for the build. session_sets is a beta cohort's training log, a build of well under a second. Accepted in D309
-- (Codex round 2); revisit with a separate maintenance step before session_sets is large. lock_timeout bounds the
-- wait for the lock, not the build: a build that cannot start fails the migrate job and the old revision keeps serving.
--
-- Rollback = re-pin the images: the index stays and costs only its upkeep; nothing else reads it. IF NOT EXISTS
-- makes a rerun a no-op.
SET LOCAL lock_timeout = '5s';

CREATE INDEX IF NOT EXISTS session_sets_user_completed
    ON session_sets (user_id, completed_at) WHERE completed_at IS NOT NULL AND NOT is_warmup;
