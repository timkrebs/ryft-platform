-- D425: remember deleted same-source copies so a stale sync cannot make one current again.
-- Additive. Rollback re-pins the old images and leaves this table in place.
SET LOCAL lock_timeout = '5s';

CREATE TABLE public.workout_folds (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    id uuid NOT NULL,
    kept_id uuid NOT NULL,
    folded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);

-- kept_id records the choice at the time of the fold. That workout can later be
-- folded or deleted, so the mapping is anchored only to the account.
ALTER TABLE public.workout_folds ENABLE ROW LEVEL SECURITY;
GRANT INSERT, SELECT ON public.workout_folds TO ryft_ingest;
GRANT SELECT, UPDATE (user_id) ON public.workout_folds TO ryft_api;
CREATE POLICY workout_folds_ingest ON public.workout_folds TO ryft_ingest USING (true) WITH CHECK (true);
CREATE POLICY workout_folds_api ON public.workout_folds TO ryft_api USING (true) WITH CHECK (true);

DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NOT NULL
       AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
        REVOKE ALL ON public.workout_folds FROM anon, authenticated, service_role;
    END IF;
END $$;
