-- D390: account-owned hydration records and their commit-ordered change sequence.
-- All accounts share the generation, including accounts with no writes yet.
CREATE TABLE public.hydration_sync_generation (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    generation uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO public.hydration_sync_generation DEFAULT VALUES;

CREATE TABLE public.hydration_sync_state (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    last_seq bigint NOT NULL CHECK (last_seq > 0)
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
    PRIMARY KEY (user_id, tag_id),
    CHECK (
        (deleted_at IS NULL AND ROW(name, volume_ml, drink_type, default_mode, created_at, updated_at) IS NOT NULL)
        OR
        (deleted_at IS NOT NULL AND ROW(name, volume_ml, drink_type, default_mode, caffeine_mg, created_at, updated_at) IS NULL)
    )
);
CREATE INDEX hydration_tags_changes ON public.hydration_tags(user_id, change_seq);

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
