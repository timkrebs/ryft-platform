SET LOCAL lock_timeout = '5s';

CREATE TABLE public.companion_preferences (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    kind text NOT NULL,
    mode text NOT NULL,
    motion boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    request_id uuid NOT NULL,
    CHECK ((mode = 'off' AND kind = '') OR
           (mode IN ('text','illustrated') AND kind IN ('zip','pli','loop','bloc','moa','pip'))),
    CHECK (NOT motion OR mode = 'illustrated')
);

GRANT SELECT, INSERT, UPDATE ON public.companion_preferences TO ryft_api;
ALTER TABLE public.companion_preferences ENABLE ROW LEVEL SECURITY;
CREATE POLICY companion_api ON public.companion_preferences TO ryft_api USING (true) WITH CHECK (true);

DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NOT NULL
       AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
        REVOKE ALL ON public.companion_preferences FROM anon, authenticated, service_role;
    END IF;
END $$;
