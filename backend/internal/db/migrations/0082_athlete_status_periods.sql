-- Athlete status periods (docs/DECISIONS.md D332; docs/API.md → the status switch).
-- Both dates are inclusive local days. NULL until_date is open. The API serializes
-- writes under the account's lock to keep periods disjoint. Reads, writes, account
-- deletion and merge use the API role alone, with cascade as a safety net.
--
-- Additive. Rollback can re-pin the previous API image and leave the table in place.
-- The migrator runs this in a transaction. Bound the wait for the foreign key's lock
-- on users (D116).
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS athlete_status_periods (
    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status     text        NOT NULL CHECK (status IN ('sick', 'injured', 'travelling', 'on_break')),
    from_date  date        NOT NULL,
    until_date date        CHECK (until_date IS NULL OR until_date >= from_date),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, from_date)
);

GRANT SELECT, INSERT, UPDATE, DELETE ON athlete_status_periods TO ryft_api;

DROP POLICY IF EXISTS athlete_status_periods_services ON athlete_status_periods;
CREATE POLICY athlete_status_periods_services ON athlete_status_periods TO ryft_api USING (true) WITH CHECK (true);

-- Supabase only, as in 0064: RLS on, nothing for the Data API roles.
DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NULL
       OR NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN
        RETURN;
    END IF;
    ALTER TABLE athlete_status_periods ENABLE ROW LEVEL SECURITY;
    REVOKE ALL ON athlete_status_periods FROM anon, authenticated, service_role;
END $$;
