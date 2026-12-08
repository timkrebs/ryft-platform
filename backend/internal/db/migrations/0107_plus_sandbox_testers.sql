-- D413: sandbox eligibility is independent of the purchase rollout.
SET LOCAL lock_timeout = '5s';

CREATE TABLE public.plus_sandbox_testers (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    reason text NOT NULL CHECK (char_length(btrim(reason)) BETWEEN 1 AND 200),
    added_by text NOT NULL,
    added_at timestamptz NOT NULL DEFAULT now()
);

GRANT SELECT, INSERT, UPDATE, DELETE ON public.plus_sandbox_testers TO ryft_api;
ALTER TABLE public.plus_sandbox_testers ENABLE ROW LEVEL SECURITY;
CREATE POLICY plus_api ON public.plus_sandbox_testers TO ryft_api USING (true) WITH CHECK (true);

DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NOT NULL
       AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
        REVOKE ALL ON public.plus_sandbox_testers FROM anon, authenticated, service_role;
    END IF;
END $$;

INSERT INTO public.plus_sandbox_testers (user_id, reason, added_by)
SELECT u.id, 'moved from the plus.enabled allow-list (D413)', 'migration'
FROM public.feature_flags f JOIN public.users u ON u.id = ANY(f.allow_user_ids)
WHERE f.key = 'plus.enabled';
