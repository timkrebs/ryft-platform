-- The account's running COACH_GUARDRAIL period (D380): one row from the day its alert was claimed until a GREEN
-- day closes it (an UNKNOWN or missing day keeps it). The row, not the 60-day lookback over notifications_sent,
-- makes the alert one per period: a pruned claim cannot reopen a running period and a GREEN day that left the
-- 14-day walk still ends it. seen_on is the last local day notify observed the period: a row not seen for more
-- than 14 days is dropped (the walk cannot bridge the gap), and one not seen for 15 days is pruned.
-- The row says the account had a guardrail, so it is health data: deleted on a withdrawal and with the account.
CREATE TABLE public.coach_guardrail_periods (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    claimed_on date NOT NULL,
    seen_on date NOT NULL,
    CHECK (seen_on >= claimed_on)
);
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

-- notify claims, observes and prunes; the api only erases (a withdrawal, a merge).
GRANT SELECT, INSERT, DELETE, UPDATE (seen_on) ON public.coach_guardrail_periods TO ryft_notify;
GRANT SELECT, DELETE ON public.coach_guardrail_periods TO ryft_api;
