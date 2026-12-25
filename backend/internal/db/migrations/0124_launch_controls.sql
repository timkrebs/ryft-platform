-- D469: launch controls. The account block (users.blocked_at), the maintenance pauses per scope and the scoring
-- events deferred by a pause or a block. Additive: a nullable column and two new tables, no row rewrite, and the
-- wearable claim leaves blocked accounts out.
-- ALTER TABLE users takes ACCESS EXCLUSIVE on users for the catalog change only (no default, no rewrite).
-- Roll back (after every account is unblocked and every scope resumed; the services before D469 never read these):
-- the body of nutrition.claim_wearable(timestamptz,text,text[]) from 0048 (CREATE OR REPLACE), then
-- DROP TABLE public.scoring_deferred;
-- DROP TABLE public.maintenance_pauses;
-- REVOKE SELECT (blocked_at) ON public.users FROM ryft_notify;
-- ALTER TABLE public.users DROP COLUMN blocked_at;
SET LOCAL lock_timeout = '5s';

-- Set and cleared only by POST and DELETE /v1/admin/users/{id}/block (api), with the audit row in the same
-- transaction. ryft_api (CRUD), ryft_ingest (SELECT, INSERT, UPDATE) and ryft_scoring (SELECT) hold table-wide
-- grants on users since 0009, so they read the column already; ryft_notify reads users column by column.
ALTER TABLE public.users ADD COLUMN blocked_at timestamptz NULL;
GRANT SELECT (blocked_at) ON public.users TO ryft_notify;

-- A row pauses its scope; no row is open. A scope this build does not know pauses nothing (the readers drop it).
CREATE TABLE public.maintenance_pauses (
    scope text PRIMARY KEY CHECK (scope ~ '^[a-z_]{1,32}$'),
    retry_after_sec integer NOT NULL CHECK (retry_after_sec BETWEEN 30 AND 3600),
    reason text NOT NULL CHECK (char_length(btrim(reason)) BETWEEN 1 AND 200),
    paused_at timestamptz NOT NULL DEFAULT now(),
    paused_by_key text NULL,
    paused_by_user uuid NULL,
    CHECK (num_nonnulls(paused_by_key, paused_by_user) <= 1)
);

-- The events scoring received while its scope or the account was paused (T3b drains them through the same
-- idempotent handler, D100). The account's deletion takes its rows with it.
CREATE TABLE public.scoring_deferred (
    event_id text PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    event jsonb NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX scoring_deferred_user ON public.scoring_deferred (user_id);

REVOKE ALL ON public.maintenance_pauses, public.scoring_deferred FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON public.maintenance_pauses TO ryft_api;
GRANT SELECT ON public.maintenance_pauses TO ryft_ingest, ryft_scoring, ryft_notify;
GRANT SELECT, INSERT, DELETE ON public.scoring_deferred TO ryft_scoring;

ALTER TABLE public.maintenance_pauses ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.scoring_deferred ENABLE ROW LEVEL SECURITY;
CREATE POLICY maintenance_pauses_api ON public.maintenance_pauses TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY maintenance_pauses_read ON public.maintenance_pauses FOR SELECT TO ryft_ingest, ryft_scoring, ryft_notify USING (true);
CREATE POLICY scoring_deferred_scoring ON public.scoring_deferred TO ryft_scoring USING (true) WITH CHECK (true);

-- The api's wearable tick leases a delivery and counts an attempt before it knows the account (0048); a blocked
-- account's deliveries are not leased, so a block does not use up their five attempts: they wait, pending, for the
-- unblock. The rest is 0048's function as it was; CREATE OR REPLACE keeps its owner and its grant to ryft_api.
CREATE OR REPLACE FUNCTION nutrition.claim_wearable(at_time timestamptz, policy text, allowed_providers text[])
RETURNS TABLE(job_id bigint, src text, owner_id uuid, payload jsonb, attempt smallint)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
    WITH next AS (
        SELECT i.id,l.user_id FROM nutrition.wearable_inbox i
        JOIN nutrition.wearable_links l USING(provider,provider_user)
        WHERE i.completed_at IS NULL AND i.due_at<=at_time AND i.attempts<5
        AND i.provider=ANY(allowed_providers)
        AND EXISTS (SELECT FROM nutrition.n2r_profiles n WHERE n.user_id=l.user_id)
        AND NOT EXISTS (SELECT FROM public.users u WHERE u.id=l.user_id AND u.blocked_at IS NOT NULL)
        AND (policy='' OR policy=(SELECT c.policy_version FROM public.consents c
            WHERE c.user_id=l.user_id AND c.kind='health_processing' AND c.revoked_at IS NULL
            ORDER BY c.granted_at DESC LIMIT 1))
        ORDER BY i.due_at,i.id LIMIT 1 FOR UPDATE OF i SKIP LOCKED
    )
    UPDATE nutrition.wearable_inbox i SET due_at=at_time+interval '15 minutes',attempts=i.attempts+1
    FROM next WHERE i.id=next.id RETURNING i.id,i.provider,next.user_id,i.body,i.attempts
$$;

DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NOT NULL
       AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
        REVOKE ALL ON public.maintenance_pauses, public.scoring_deferred FROM anon, authenticated, service_role;
    END IF;
END $$;
