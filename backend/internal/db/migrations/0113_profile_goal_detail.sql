-- Profile goal detail (D436). Existing table grants cover the new column.
-- Old API revisions can still write goal alone. The read path handles stale pairs.
SET LOCAL lock_timeout = '5s';

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS goal_detail text
        CONSTRAINT users_goal_detail_check CHECK (goal_detail IN ('get_fitter', 'strength', 'event', 'sleep_recovery', 'health'));
