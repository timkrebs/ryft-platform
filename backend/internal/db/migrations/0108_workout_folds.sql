-- D425: remember folded copies and explicit HealthKit workout deletions across sync replays.
-- Additive. Rollback re-pins the old images and leaves these tables in place.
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
GRANT SELECT ON public.workout_folds TO ryft_scoring;
CREATE POLICY workout_folds_services ON public.workout_folds
    TO ryft_ingest, ryft_api USING (true) WITH CHECK (true);

CREATE POLICY workout_folds_scoring ON public.workout_folds FOR SELECT TO ryft_scoring USING (true);

CREATE TABLE public.workout_deletions (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    id uuid NOT NULL,
    deleted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);

ALTER TABLE public.workout_deletions ENABLE ROW LEVEL SECURITY;
GRANT INSERT, SELECT ON public.workout_deletions TO ryft_ingest;
GRANT SELECT, DELETE, UPDATE (user_id) ON public.workout_deletions TO ryft_api;
CREATE POLICY workout_deletions_services ON public.workout_deletions
    TO ryft_ingest, ryft_api USING (true) WITH CHECK (true);

DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NOT NULL
       AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
        REVOKE ALL ON public.workout_folds, public.workout_deletions FROM anon, authenticated, service_role;
    END IF;
END $$;
