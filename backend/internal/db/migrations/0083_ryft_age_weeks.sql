-- RYFT Age: one row per account and closed week (docs/DECISIONS.md D336; docs/API.md → RYFT Age).
-- Derived from stored rows by the api on GET /v1/age and read by it alone. No row under 18 (the CHECKs)
-- and none without a current consent that names RYFT Age (the api's write under lockApply, the withdrawal,
-- the tick's sweep). Account deletion erases the rows; the cascade is the safety net.
--
-- Additive. Rollback re-pins the previous api image and leaves the table in place (the rows are derived:
-- `DELETE FROM ryft_age_weeks` is always safe, OPERATIONS → RYFT Age).
-- The migrator runs this in a transaction. Bound the wait for the foreign key's lock on users (D116).
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS ryft_age_weeks (
    user_id           uuid             NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    week_end          date             NOT NULL,  -- the week's last local day (v1: the ISO Sunday)
    window_from       date             NOT NULL,  -- the window computed over: window_from … week_end
    status            text             NOT NULL CHECK (status IN ('ok', 'preliminary')),
    chronological_age smallint         NOT NULL CHECK (chronological_age >= 18),
    age               double precision NOT NULL CHECK (age >= 18),
    delta             double precision NOT NULL,  -- the sum of the components' years, unrounded
    interval_low      double precision,
    interval_high     double precision,
    confidence        text             NOT NULL,  -- D335's values; open here on purpose
    valid_weeks       smallint         NOT NULL CHECK (valid_weeks >= 0),
    components        jsonb            NOT NULL,  -- per input: input, value, unit, years, state, quality, source, needs
    model_version     text             NOT NULL,
    inputs_digest     bytea            NOT NULL,  -- SHA-256 of the input vector the model received
    computed_at       timestamptz      NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, week_end),
    CHECK (window_from <= week_end),
    CHECK ((interval_low IS NULL) = (interval_high IS NULL))
);

GRANT SELECT, INSERT, UPDATE, DELETE ON ryft_age_weeks TO ryft_api;

DROP POLICY IF EXISTS ryft_age_weeks_services ON ryft_age_weeks;
CREATE POLICY ryft_age_weeks_services ON ryft_age_weeks TO ryft_api USING (true) WITH CHECK (true);

-- Supabase only, as in 0064 and 0082: RLS on, nothing for the Data API roles.
DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NULL
       OR NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN
        RETURN;
    END IF;
    ALTER TABLE ryft_age_weeks ENABLE ROW LEVEL SECURITY;
    REVOKE ALL ON ryft_age_weeks FROM anon, authenticated, service_role;
END $$;
