-- D469: launch controls. The account block (users.blocked_at), the maintenance pauses per scope and the scoring
-- events deferred by a pause or a block. Additive: a nullable column and two new tables, no row rewrite, and the
-- wearable claim leaves blocked accounts out.
-- ALTER TABLE users takes ACCESS EXCLUSIVE on users for the catalog change only (no default, no rewrite).
-- Held inbox rows are neither expired nor purged while held, and the hold never counts toward their age: the
-- release (unblock, resume) restarts it.
-- Roll back (after every account is unblocked and every scope resumed; the services before D469 never read these):
-- the bodies of nutrition.claim_wearable(timestamptz,text,text[]) from 0048 and nutrition.purge_wearable(timestamptz)
-- from 0047 (CREATE OR REPLACE), then
-- DROP FUNCTION nutrition.release_wearable(uuid);
-- ALTER TABLE public.provider_inbox DROP COLUMN hold_released_at;
-- DROP TABLE public.scoring_deferred;
-- DROP TABLE public.maintenance_pauses;
-- REVOKE SELECT (blocked_at) ON public.users FROM ryft_notify;
-- ALTER TABLE public.users DROP COLUMN blocked_at;
SET LOCAL lock_timeout = '2s';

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
-- The withdrawal (api, store.RevokeConsent) deletes the account's deferred events with its other derived rows.
GRANT SELECT (user_id), DELETE ON public.scoring_deferred TO ryft_api;

ALTER TABLE public.maintenance_pauses ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.scoring_deferred ENABLE ROW LEVEL SECURITY;
CREATE POLICY maintenance_pauses_api ON public.maintenance_pauses TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY maintenance_pauses_read ON public.maintenance_pauses FOR SELECT TO ryft_ingest, ryft_scoring, ryft_notify USING (true);
CREATE POLICY scoring_deferred_scoring ON public.scoring_deferred TO ryft_scoring USING (true) WITH CHECK (true);
CREATE POLICY scoring_deferred_withdrawal ON public.scoring_deferred FOR DELETE TO ryft_api USING (true);
-- The withdrawal's DELETE ... WHERE user_id = $1 reads user_id, so Postgres applies the SELECT policies too: without
-- one the delete sees no row and removes nothing. The column grant above keeps the read to user_id.
CREATE POLICY scoring_deferred_withdrawal_read ON public.scoring_deferred FOR SELECT TO ryft_api USING (true);

-- A partner delivery's 7-day expiry counts from hold_released_at when set: the unblock of its account and the resume
-- of connections or all set it on the pending rows they release (api, in the transaction of the change), so the
-- time a row was held never counts. NULL: from received_at, as before. No default, no rewrite. The api's update
-- grant is this column only; ingest's table-wide grant (0042) covers it.
ALTER TABLE public.provider_inbox ADD COLUMN hold_released_at timestamptz NULL;
GRANT UPDATE (hold_released_at) ON public.provider_inbox TO ryft_api;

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

-- The wearable retention (0047) no longer deletes a held delivery: a pending row of a blocked account is kept, and
-- while connections or all is paused only completed rows are purged. A failed read fails the call, which purges
-- nothing. The rest is 0047's function as it was; CREATE OR REPLACE keeps its owner and its grant to ryft_api.
CREATE OR REPLACE FUNCTION nutrition.purge_wearable(at_time timestamptz)
RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
    DELETE FROM nutrition.wearable_inbox
    WHERE id IN (
        SELECT i.id FROM nutrition.wearable_inbox i
        WHERE i.completed_at<at_time-interval '31 days'
           OR i.completed_at IS NULL AND (
                i.attempts>=5 AND i.due_at<at_time-interval '1 day'
                OR i.due_at<at_time-interval '7 days')
           AND NOT EXISTS (SELECT FROM public.maintenance_pauses p WHERE p.scope IN ('connections','all'))
           AND NOT EXISTS (SELECT FROM nutrition.wearable_links l JOIN public.users u ON u.id=l.user_id
               WHERE l.provider=i.provider AND l.provider_user=i.provider_user AND u.blocked_at IS NOT NULL)
        ORDER BY i.id LIMIT 100 FOR UPDATE SKIP LOCKED
    )
$$;

-- The release of held deliveries (api, in the transaction of the unblock or the resume): a pending row still due
-- in the past is due now, so the hold never counts toward the 7 days above. owner_id NULL: every account's (the
-- resume of connections or all).
CREATE FUNCTION nutrition.release_wearable(owner_id uuid)
RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog AS $$
    UPDATE nutrition.wearable_inbox i SET due_at=now()
    WHERE i.completed_at IS NULL AND i.attempts<5 AND i.due_at<now()
    AND (owner_id IS NULL OR EXISTS (SELECT FROM nutrition.wearable_links l
        WHERE l.provider=i.provider AND l.provider_user=i.provider_user AND l.user_id=owner_id))
$$;
REVOKE ALL ON FUNCTION nutrition.release_wearable(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.release_wearable(uuid) TO ryft_api;

DO $$
BEGIN
    IF to_regprocedure('auth.uid()') IS NOT NULL
       AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
        REVOKE ALL ON public.maintenance_pauses, public.scoring_deferred FROM anon, authenticated, service_role;
        REVOKE ALL ON FUNCTION nutrition.release_wearable(uuid) FROM anon, authenticated, service_role;
    END IF;
END $$;
