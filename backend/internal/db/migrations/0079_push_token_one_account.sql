-- D327: A push token and an install belong to at most one account. Keep the
-- latest registration for each install before enforcing device uniqueness.
-- The migrator runs each file in a transaction under its lock_timeout, so
-- CREATE INDEX CONCURRENTLY is unavailable. SHARE ROW EXCLUSIVE, taken first and
-- held to the commit, keeps every writer out from the cleanup through the index
-- build (a registration in between could add a second binding of a device and
-- fail the build) and lets reads go on; no ACCESS EXCLUSIVE lock is needed.
-- push_tokens is small, with one row per beta install after cleanup.
LOCK TABLE push_tokens IN SHARE ROW EXCLUSIVE MODE;

WITH ranked AS (
    SELECT user_id, device_id,
           row_number() OVER (PARTITION BY device_id ORDER BY updated_at DESC, user_id) AS device_rank
    FROM push_tokens
)
DELETE FROM push_tokens p USING ranked r
WHERE p.user_id = r.user_id AND p.device_id = r.device_id AND r.device_rank > 1;

CREATE UNIQUE INDEX IF NOT EXISTS push_tokens_one_account_per_device ON push_tokens(device_id);
