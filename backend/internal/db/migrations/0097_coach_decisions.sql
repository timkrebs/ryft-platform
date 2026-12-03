CREATE TABLE public.coach_decisions (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    day date NOT NULL,
    brief jsonb NOT NULL CHECK (jsonb_typeof(brief) = 'object'),
    model_version text NOT NULL,
    coaching_version text NOT NULL,
    written_at timestamptz NOT NULL DEFAULT now(),
    outcome jsonb,
    final_at timestamptz,
    grant_id bigint NOT NULL REFERENCES public.consents(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, day),
    CHECK ((outcome IS NULL) = (final_at IS NULL))
);
CREATE INDEX coach_decisions_day ON public.coach_decisions(day);

CREATE TABLE public.coach_decision_pending (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    day date NOT NULL,
    kind text NOT NULL CHECK (kind IN ('row', 'outcome')),
    grant_id bigint NOT NULL REFERENCES public.consents(id) ON DELETE CASCADE,
    queued_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, day, kind)
);
CREATE INDEX coach_decision_pending_day ON public.coach_decision_pending(day);

CREATE TABLE public.coach_decision_due (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    day date NOT NULL,
    due_at timestamptz NOT NULL,
    trigger text NOT NULL CHECK (trigger IN ('scored', 'end_of_day')),
    -- NULL until the transaction that admitted the day's work commits (with its scored event, when it
    -- queued one). The marker is written with the first morning score, so a failed enqueue leaves it
    -- unemitted and the retry admits against this due_at, never against a later clock (D361 item 2).
    emitted_at timestamptz,
    PRIMARY KEY (user_id, day)
);
CREATE INDEX coach_decision_due_at ON public.coach_decision_due(due_at);

ALTER TABLE public.coach_decisions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.coach_decision_pending ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.coach_decision_due ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON public.coach_decisions, public.coach_decision_pending, public.coach_decision_due FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE ALL ON public.coach_decisions, public.coach_decision_pending, public.coach_decision_due FROM %I', role_name);
    END LOOP;
END $$;
CREATE POLICY coach_decisions_services ON public.coach_decisions
    TO ryft_api, ryft_scoring, ryft_notify USING (true) WITH CHECK (true);
CREATE POLICY coach_decision_pending_services ON public.coach_decision_pending
    TO ryft_api, ryft_scoring, ryft_notify USING (true) WITH CHECK (true);
CREATE POLICY coach_decision_due_services ON public.coach_decision_due
    TO ryft_api, ryft_scoring USING (true) WITH CHECK (true);

GRANT SELECT, DELETE, UPDATE (grant_id, user_id) ON public.coach_decisions TO ryft_api;
GRANT SELECT, DELETE, UPDATE (grant_id) ON public.coach_decision_pending TO ryft_api;
GRANT SELECT, DELETE ON public.coach_decision_due TO ryft_api;
GRANT SELECT (user_id, day) ON public.coach_decisions TO ryft_scoring;
GRANT SELECT, INSERT ON public.coach_decision_pending TO ryft_scoring;
GRANT SELECT, INSERT, DELETE, UPDATE (emitted_at) ON public.coach_decision_due TO ryft_scoring;
GRANT SELECT, INSERT, DELETE, UPDATE (outcome, final_at) ON public.coach_decisions TO ryft_notify;
GRANT SELECT, DELETE ON public.coach_decision_pending TO ryft_notify;
