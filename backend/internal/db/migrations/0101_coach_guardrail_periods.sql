-- The account's running COACH_GUARDRAIL period (D380): one row from the day its alert was claimed until a GREEN
-- day closes it (an UNKNOWN or missing day keeps it). A period has no timeout: it ends only where notify observes
-- a GREEN day (or on a withdrawal, a merge, the account's deletion), however long nobody observed it. The row, not
-- the 60-day lookback over notifications_sent, makes the alert one per period: a pruned claim cannot reopen a
-- running period and a GREEN day that left the 14-day walk still ends it. seen_on is the last local day notify
-- observed the period; it is informational (nothing reads it to drop or prune a row).
-- The row says the account had a guardrail, so it is health data: deleted on a withdrawal and with the account.
CREATE TABLE public.coach_guardrail_periods (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    claimed_on date NOT NULL,
    seen_on date NOT NULL,
    CHECK (seen_on >= claimed_on)
);
-- seen_on only answers "which periods were last observed when" (an operator's look); no query on the request
-- or event path filters on it, and no job prunes by it.
CREATE INDEX coach_guardrail_periods_seen ON public.coach_guardrail_periods(seen_on);

ALTER TABLE public.coach_guardrail_periods ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON public.coach_guardrail_periods FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE ALL ON public.coach_guardrail_periods FROM %I', role_name);
    END LOOP;
END $$;
CREATE POLICY coach_guardrail_periods_services ON public.coach_guardrail_periods
    TO ryft_api, ryft_notify USING (true) WITH CHECK (true);

-- notify claims, observes and ends a period (DELETE on a GREEN day or a replaced one); the api only erases
-- (a withdrawal, a merge).
GRANT SELECT, INSERT, DELETE, UPDATE (seen_on) ON public.coach_guardrail_periods TO ryft_notify;
GRANT SELECT, DELETE ON public.coach_guardrail_periods TO ryft_api;
