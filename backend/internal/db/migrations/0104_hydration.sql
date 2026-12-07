-- D390: account-owned hydration records and their commit-ordered change sequence.
-- All accounts share the generation, including accounts with no writes yet.
CREATE TABLE public.hydration_sync_generation (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    generation uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO public.hydration_sync_generation DEFAULT VALUES;

CREATE TABLE public.hydration_sync_state (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    last_seq bigint NOT NULL CHECK (last_seq > 0),
    eligible_at timestamptz,
    pruned_seq bigint NOT NULL DEFAULT 0 CHECK (pruned_seq BETWEEN 0 AND last_seq),
    revision_floor int NOT NULL DEFAULT 0 CHECK (revision_floor >= 0)
);

CREATE TABLE public.hydration_tags (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    tag_id uuid NOT NULL,
    name text CHECK (char_length(btrim(name)) BETWEEN 1 AND 60),
    volume_ml int CHECK (volume_ml BETWEEN 50 AND 3000),
    drink_type text CHECK (drink_type IN ('water', 'electrolytes', 'coffee', 'tea')),
    default_mode text CHECK (default_mode IN ('instant', 'ask_half')),
    caffeine_mg numeric CHECK (caffeine_mg BETWEEN 0 AND 1000),
    revision int NOT NULL CHECK (revision > 0),
    created_at timestamptz,
    updated_at timestamptz,
    deleted_at timestamptz,
    change_seq bigint NOT NULL CHECK (change_seq > 0),
    erased_revision int CHECK (erased_revision BETWEEN 1 AND revision),
    erased_at timestamptz,
    PRIMARY KEY (user_id, tag_id),
    CHECK ((erased_revision IS NULL) = (erased_at IS NULL)),
    CHECK (
        (deleted_at IS NULL AND ROW(name, volume_ml, drink_type, default_mode, created_at, updated_at) IS NOT NULL)
        OR
        (deleted_at IS NOT NULL AND ROW(name, volume_ml, drink_type, default_mode, caffeine_mg, created_at, updated_at) IS NULL)
    )
);
CREATE INDEX hydration_tags_changes ON public.hydration_tags(user_id, change_seq);
CREATE INDEX hydration_tags_retention ON public.hydration_tags(deleted_at, user_id, tag_id) WHERE deleted_at IS NOT NULL;
CREATE INDEX hydration_tags_erasure_retention ON public.hydration_tags(erased_at, user_id, tag_id)
    WHERE erased_at IS NOT NULL AND deleted_at IS NULL;

CREATE TABLE public.hydration_logs (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    client_log_id uuid NOT NULL,
    tag_id uuid,
    volume_ml int CHECK (volume_ml BETWEEN 1 AND 5000),
    drink_type text CHECK (drink_type IN ('water', 'electrolytes', 'coffee', 'tea')),
    caffeine_mg numeric CHECK (caffeine_mg BETWEEN 0 AND 1000),
    effective_hydration_ml int CHECK (effective_hydration_ml >= 0),
    factor_version text,
    logged_at timestamptz,
    logged_at_offset_minutes smallint CHECK (logged_at_offset_minutes BETWEEN -1439 AND 1439),
    timezone text,
    local_date date,
    source text CHECK (source IN ('nfc', 'quick_add', 'manual')),
    healthkit_sample_uuid uuid,
    create_fingerprint bytea CHECK (octet_length(create_fingerprint) = 32),
    revision int NOT NULL CHECK (revision > 0),
    created_at timestamptz,
    updated_at timestamptz,
    deleted_at timestamptz,
    change_seq bigint NOT NULL CHECK (change_seq > 0),
    unknown_delete boolean NOT NULL DEFAULT false CHECK (NOT unknown_delete OR deleted_at IS NOT NULL),
    PRIMARY KEY (user_id, client_log_id),
    CHECK (
        (deleted_at IS NULL AND ROW(volume_ml, drink_type, effective_hydration_ml, factor_version, logged_at,
            logged_at_offset_minutes, timezone, local_date, source, create_fingerprint, created_at, updated_at) IS NOT NULL)
        OR
        (deleted_at IS NOT NULL AND ROW(tag_id, volume_ml, drink_type, caffeine_mg, effective_hydration_ml, factor_version,
            logged_at, logged_at_offset_minutes, timezone, local_date, source, healthkit_sample_uuid,
            create_fingerprint, created_at, updated_at) IS NULL)
    )
);
CREATE INDEX hydration_logs_day ON public.hydration_logs(user_id, local_date) WHERE deleted_at IS NULL;
CREATE INDEX hydration_logs_changes ON public.hydration_logs(user_id, change_seq);
CREATE INDEX hydration_logs_export ON public.hydration_logs(user_id, logged_at, client_log_id) WHERE deleted_at IS NULL;
CREATE INDEX hydration_logs_retention ON public.hydration_logs(deleted_at, user_id, client_log_id) WHERE deleted_at IS NOT NULL;
CREATE INDEX hydration_logs_unknown_deletes ON public.hydration_logs(user_id) WHERE unknown_delete;

-- D396: take the writers' account and sequence locks in the same order. Busy accounts and any
-- rows past a batch wait for a later tick. Only this function needs physical DELETE privileges.
CREATE FUNCTION public.prune_hydration(as_of timestamptz) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH cutoff AS (
        SELECT least(as_of, statement_timestamp()) - interval '2160 hours' AS at
    ), candidates AS MATERIALIZED (
        (SELECT user_id, tag_id AS id, 'tag' AS kind FROM public.hydration_tags
         WHERE deleted_at < (SELECT at FROM cutoff)
         ORDER BY deleted_at, user_id, tag_id LIMIT 500)
        UNION ALL
        (SELECT user_id, client_log_id, 'log' FROM public.hydration_logs
         WHERE deleted_at < (SELECT at FROM cutoff)
         ORDER BY deleted_at, user_id, client_log_id LIMIT 500)
        UNION ALL
        (SELECT user_id, tag_id, 'metadata' FROM public.hydration_tags
         WHERE erased_at < (SELECT at FROM cutoff) AND deleted_at IS NULL
         ORDER BY erased_at, user_id, tag_id LIMIT 500)
    ), accounts AS MATERIALIZED (
        SELECT id FROM public.users WHERE id IN (SELECT user_id FROM candidates)
        ORDER BY id FOR KEY SHARE SKIP LOCKED
    ), locked AS MATERIALIZED (
        SELECT state.user_id FROM accounts
        JOIN public.hydration_sync_state state ON state.user_id = accounts.id
        ORDER BY state.user_id FOR UPDATE OF state SKIP LOCKED
    ), tags AS (
        DELETE FROM public.hydration_tags tag USING candidates c JOIN locked USING (user_id)
        WHERE c.kind = 'tag' AND (tag.user_id, tag.tag_id) = (c.user_id, c.id)
          AND tag.deleted_at < (SELECT at FROM cutoff)
        RETURNING tag.user_id, tag.change_seq, tag.revision
    ), logs AS (
        DELETE FROM public.hydration_logs log USING candidates c JOIN locked USING (user_id)
        WHERE c.kind = 'log' AND (log.user_id, log.client_log_id) = (c.user_id, c.id)
          AND log.deleted_at < (SELECT at FROM cutoff)
        RETURNING log.user_id, log.change_seq, log.revision
    ), clear_metadata AS (
        UPDATE public.hydration_tags tag SET erased_at = NULL, erased_revision = NULL
        FROM candidates c JOIN locked USING (user_id)
        WHERE c.kind = 'metadata' AND (tag.user_id, tag.tag_id) = (c.user_id, c.id)
          AND tag.deleted_at IS NULL AND tag.erased_at < (SELECT at FROM cutoff)
    ), pruned AS (
        SELECT user_id, max(change_seq) AS seq, max(revision) AS revision
        FROM (SELECT * FROM tags UNION ALL SELECT * FROM logs) changes GROUP BY user_id
    )
    UPDATE public.hydration_sync_state state
    SET pruned_seq = greatest(state.pruned_seq, pruned.seq),
        revision_floor = greatest(state.revision_floor, pruned.revision)
    FROM pruned WHERE state.user_id = pruned.user_id;
$$;
REVOKE ALL ON FUNCTION public.prune_hydration(timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.prune_hydration(timestamptz) TO ryft_api;

ALTER TABLE public.hydration_tags ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.hydration_logs ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.hydration_sync_state ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.hydration_sync_generation ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON public.hydration_tags, public.hydration_logs, public.hydration_sync_state, public.hydration_sync_generation FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE ALL ON public.hydration_tags, public.hydration_logs, public.hydration_sync_state, public.hydration_sync_generation FROM %I', role_name);
        EXECUTE format('REVOKE ALL ON FUNCTION public.prune_hydration(timestamptz) FROM %I', role_name);
    END LOOP;
END $$;

CREATE POLICY hydration_tags_api ON public.hydration_tags TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY hydration_logs_api ON public.hydration_logs TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY hydration_sync_state_api ON public.hydration_sync_state TO ryft_api USING (true) WITH CHECK (true);
GRANT SELECT, INSERT, UPDATE ON public.hydration_tags, public.hydration_logs, public.hydration_sync_state TO ryft_api;
CREATE POLICY hydration_sync_generation_api ON public.hydration_sync_generation FOR SELECT TO ryft_api USING (true);
GRANT SELECT ON public.hydration_sync_generation TO ryft_api;
-- The users foreign keys cascade on account deletion. The global generation has no account data.

INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('hydration.enabled', true, 0)
ON CONFLICT (key) DO NOTHING;
