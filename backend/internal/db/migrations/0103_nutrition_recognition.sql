-- D370-D374: a per-purpose consent, the dispatch claim, and the draft's
-- retention. Recognition never stores the photo.
CREATE TABLE public.ai_consents (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('coach', 'meal_photo')),
    choice text CHECK (choice IN ('granted', 'declined')),
    policy_version text,
    app_version text,
    decided_at timestamptz,
    revision text NOT NULL UNIQUE CHECK (revision ~ '^[A-Za-z0-9_-]{22,32}$'),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, purpose)
);

CREATE TABLE public.ai_consent_history (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('coach', 'meal_photo')),
    choice text NOT NULL CHECK (choice IN ('granted', 'declined')),
    policy_version text NOT NULL,
    app_version text NOT NULL,
    decided_at timestamptz NOT NULL,
    revision text PRIMARY KEY CHECK (revision ~ '^[A-Za-z0-9_-]{22,32}$')
);
CREATE INDEX ai_consent_history_user_at ON public.ai_consent_history(user_id, decided_at);

CREATE TABLE public.nutrition_recognition_admissions (
    id uuid PRIMARY KEY,
    attempt_id uuid NOT NULL UNIQUE,
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    client_request_id uuid NOT NULL,
    admitted_at timestamptz NOT NULL,
    quota_day date NOT NULL,
    claimed_at timestamptz,
    write_started boolean NOT NULL DEFAULT false,
    write_started_at timestamptz,
    input_method text,
    consumed_at timestamptz,
    timezone text,
    meal_type text,
    language text,
    market text,
    ai_revision text NOT NULL,
    ai_decided_at timestamptz NOT NULL,
    consent_rev bigint NOT NULL,
    drafted boolean NOT NULL DEFAULT false,
    usage_recorded boolean NOT NULL DEFAULT false,
    UNIQUE (user_id, client_request_id)
);
CREATE INDEX nutrition_recognition_admissions_at ON public.nutrition_recognition_admissions(admitted_at);

CREATE TABLE public.nutrition_recognition_drafts (
    id uuid PRIMARY KEY REFERENCES public.nutrition_recognition_admissions(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    state text NOT NULL CHECK (state IN ('ready', 'no_food', 'failed', 'expired', 'confirmed', 'discarded')),
    failure_reason text,
    input_method text,
    consumed_at timestamptz,
    timezone text,
    meal_type text,
    language text,
    items jsonb NOT NULL DEFAULT '[]',
    clarifications jsonb NOT NULL DEFAULT '[]',
    generated_by text,
    model text,
    generated_at timestamptz,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    meal_id uuid REFERENCES nutrition.meals(id) ON DELETE SET NULL
);
CREATE INDEX nutrition_recognition_drafts_expires ON public.nutrition_recognition_drafts(expires_at);
CREATE INDEX nutrition_recognition_drafts_created ON public.nutrition_recognition_drafts(created_at);
CREATE INDEX nutrition_recognition_drafts_user ON public.nutrition_recognition_drafts(user_id);
CREATE INDEX nutrition_recognition_drafts_meal ON public.nutrition_recognition_drafts(meal_id) WHERE meal_id IS NOT NULL;

CREATE TABLE public.nutrition_recognition_quota (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    day date NOT NULL,
    photos int NOT NULL DEFAULT 0 CHECK (photos >= 0),
    unsupported int NOT NULL DEFAULT 0 CHECK (unsupported >= 0),
    PRIMARY KEY (user_id, day)
);
CREATE INDEX nutrition_recognition_quota_day ON public.nutrition_recognition_quota(day);

CREATE TABLE public.nutrition_recognition_usage (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    month date NOT NULL CHECK (EXTRACT(DAY FROM month) = 1),
    calls bigint NOT NULL CHECK (calls >= 0),
    input_tokens bigint NOT NULL CHECK (input_tokens >= 0),
    output_tokens bigint NOT NULL CHECK (output_tokens >= 0),
    cost_micro_usd bigint NOT NULL CHECK (cost_micro_usd >= 0),
    PRIMARY KEY (user_id, month)
);

CREATE TABLE public.model_spend_monthly (
    purpose text NOT NULL CHECK (purpose IN ('coach', 'meal_photo')),
    month date NOT NULL CHECK (EXTRACT(DAY FROM month) = 1),
    calls bigint NOT NULL CHECK (calls >= 0),
    cost_micro_usd bigint NOT NULL CHECK (cost_micro_usd >= 0),
    reserved_micro_usd bigint NOT NULL DEFAULT 0 CHECK (reserved_micro_usd >= 0),
    PRIMARY KEY (purpose, month)
);

-- An opaque attempt survives erasure of the admission. It carries no account ID.
CREATE TABLE public.model_spend_attempts (
    id uuid PRIMARY KEY,
    purpose text NOT NULL CHECK (purpose IN ('coach', 'meal_photo')),
    month date NOT NULL CHECK (EXTRACT(DAY FROM month) = 1),
    reserved_micro_usd bigint NOT NULL CHECK (reserved_micro_usd >= 0),
    state text NOT NULL CHECK (state IN ('reserved', 'armed', 'settled', 'released')),
    created_at timestamptz NOT NULL,
    armed_at timestamptz,
    settled_at timestamptz,
    cost_micro_usd bigint CHECK (cost_micro_usd >= 0),
    -- Bounds while reserved or armed, then the charged token counts.
    input_tokens bigint NOT NULL CHECK (input_tokens >= 0),
    output_tokens bigint NOT NULL CHECK (output_tokens >= 0),
    reported_month date CHECK (EXTRACT(DAY FROM reported_month) = 1),
    account_usage_recorded boolean NOT NULL DEFAULT false
);
CREATE INDEX model_spend_attempts_armed_at ON public.model_spend_attempts(armed_at) WHERE state = 'armed';
CREATE INDEX model_spend_attempts_created_at ON public.model_spend_attempts(created_at) WHERE state = 'reserved';
CREATE INDEX model_spend_attempts_missing_usage ON public.model_spend_attempts(id)
    WHERE purpose = 'meal_photo' AND state = 'settled' AND NOT account_usage_recorded;
CREATE INDEX model_spend_attempts_settled_at ON public.model_spend_attempts(settled_at) WHERE state IN ('settled', 'released');

ALTER TABLE public.ai_consents ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.ai_consent_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_admissions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_drafts ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_quota ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_usage ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.model_spend_monthly ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.model_spend_attempts ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON public.ai_consents, public.ai_consent_history, public.nutrition_recognition_admissions,
    public.nutrition_recognition_drafts, public.nutrition_recognition_quota, public.nutrition_recognition_usage,
    public.model_spend_monthly, public.model_spend_attempts FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE ALL ON public.ai_consents, public.ai_consent_history, public.nutrition_recognition_admissions,
            public.nutrition_recognition_drafts, public.nutrition_recognition_quota, public.nutrition_recognition_usage,
            public.model_spend_monthly, public.model_spend_attempts FROM %I', role_name);
    END LOOP;
END $$;

CREATE POLICY ai_consents_api ON public.ai_consents TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY ai_consent_history_api ON public.ai_consent_history TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_admissions_api ON public.nutrition_recognition_admissions TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_drafts_api ON public.nutrition_recognition_drafts TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_quota_api ON public.nutrition_recognition_quota TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_usage_api ON public.nutrition_recognition_usage TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY model_spend_monthly_api ON public.model_spend_monthly TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY model_spend_attempts_api ON public.model_spend_attempts TO ryft_api USING (true) WITH CHECK (true);

GRANT SELECT, INSERT, UPDATE ON public.ai_consents TO ryft_api;
GRANT SELECT, INSERT ON public.ai_consent_history TO ryft_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON public.nutrition_recognition_admissions TO ryft_api;
GRANT SELECT, INSERT, UPDATE ON public.nutrition_recognition_drafts TO ryft_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON public.nutrition_recognition_quota TO ryft_api;
GRANT SELECT, INSERT, UPDATE ON public.nutrition_recognition_usage TO ryft_api;
GRANT SELECT, INSERT, UPDATE ON public.model_spend_monthly TO ryft_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON public.model_spend_attempts TO ryft_api;

ALTER TABLE nutrition.meal_items ADD COLUMN photo_amount_unedited boolean;

INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('nutrition.recognition', true, 0)
ON CONFLICT (key) DO NOTHING;

-- Match the spend sweep's lock order. Lock attempts first, then the affected
-- monthly rows in order. Only definite refusals may release armed attempts.
CREATE FUNCTION public.release_meal_photo_recognition_spend(attempt_ids uuid[])
RETURNS void LANGUAGE sql SET search_path = '' AS $$
    WITH locked_attempts AS MATERIALIZED (
        SELECT id FROM public.model_spend_attempts
        WHERE id = ANY(attempt_ids) AND purpose = 'meal_photo' AND state IN ('reserved', 'armed')
        ORDER BY id FOR UPDATE
    ), released AS (
        UPDATE public.model_spend_attempts a SET state = 'released', settled_at = pg_catalog.clock_timestamp()
        FROM locked_attempts l WHERE a.id = l.id
        RETURNING a.purpose, a.month, a.reserved_micro_usd
    ), totals AS (
        SELECT purpose, month, sum(reserved_micro_usd)::bigint AS reserved
        FROM released GROUP BY purpose, month
    ), locked_months AS MATERIALIZED (
        SELECT m.purpose, m.month FROM public.model_spend_monthly m JOIN totals t USING (purpose, month)
        ORDER BY m.purpose, m.month FOR NO KEY UPDATE OF m
    )
    UPDATE public.model_spend_monthly m SET reserved_micro_usd = m.reserved_micro_usd - t.reserved
    FROM locked_months l JOIN totals t USING (purpose, month)
    WHERE m.purpose = l.purpose AND m.month = l.month;
$$;

-- An admission cascades to its draft. An armed attempt may have sent and
-- survives erasure, so only unclaimed admissions get a quota and spend refund.
CREATE FUNCTION public.erase_meal_photo_recognition(account_id uuid)
RETURNS void LANGUAGE plpgsql SET search_path = '' AS $$
DECLARE unclaimed uuid[];
BEGIN
    WITH removed AS (
        DELETE FROM public.nutrition_recognition_admissions WHERE user_id = account_id
        RETURNING quota_day, claimed_at, attempt_id
    ), refunds AS (
        SELECT quota_day, count(*)::int AS photos FROM removed WHERE claimed_at IS NULL GROUP BY quota_day
    ), quota AS (
        UPDATE public.nutrition_recognition_quota q SET photos = q.photos - r.photos
        FROM refunds r WHERE q.user_id = account_id AND q.day = r.quota_day
    )
    SELECT ARRAY(SELECT attempt_id FROM removed WHERE claimed_at IS NULL) INTO unclaimed;
    IF pg_catalog.cardinality(unclaimed) > 0 THEN
        PERFORM public.release_meal_photo_recognition_spend(unclaimed);
    END IF;
END;
$$;

-- Of the service roles, only ryft_api can update consents.revoked_at, and its
-- existing recognition grants suffice. The migration owner can also withdraw.
CREATE FUNCTION public.erase_meal_photo_on_health_withdrawal()
RETURNS trigger LANGUAGE plpgsql SET search_path = '' AS $$
BEGIN
    -- The pre-D2 transaction bumps this row after revocation. Acquire
    -- its lock before erasure reaches the attempts and the month rows.
    PERFORM id FROM public.users WHERE id = NEW.user_id FOR NO KEY UPDATE;
    PERFORM public.erase_meal_photo_recognition(NEW.user_id);
    RETURN NULL;
END;
$$;

CREATE TRIGGER erase_meal_photo_on_health_withdrawal
AFTER UPDATE OF revoked_at ON public.consents
FOR EACH ROW WHEN (NEW.kind = 'health_processing' AND OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL)
EXECUTE FUNCTION public.erase_meal_photo_on_health_withdrawal();

-- ryft_ingest also has table-level UPDATE on users but has no ai_consents
-- grants. Use the migration owner's privileges for this trigger only.
CREATE FUNCTION public.rotate_meal_photo_on_health_revision()
RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = '' AS $$
BEGIN
    INSERT INTO public.ai_consents AS ai (user_id, purpose, revision)
    VALUES (NEW.id, 'meal_photo',
        pg_catalog.translate(pg_catalog.rtrim(pg_catalog.encode(pg_catalog.uuid_send(pg_catalog.gen_random_uuid()), 'base64'), '='), '+/', '-_'))
    ON CONFLICT (user_id, purpose) DO UPDATE SET revision = EXCLUDED.revision,
        updated_at = GREATEST(pg_catalog.clock_timestamp(), ai.updated_at);
    RETURN NULL;
END;
$$;

CREATE TRIGGER rotate_meal_photo_on_health_revision
AFTER UPDATE OF consent_rev ON public.users
FOR EACH ROW WHEN (NEW.consent_rev IS DISTINCT FROM OLD.consent_rev)
EXECUTE FUNCTION public.rotate_meal_photo_on_health_revision();

REVOKE EXECUTE ON FUNCTION public.release_meal_photo_recognition_spend(uuid[]),
    public.erase_meal_photo_recognition(uuid), public.erase_meal_photo_on_health_withdrawal(),
    public.rotate_meal_photo_on_health_revision() FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE EXECUTE ON FUNCTION public.release_meal_photo_recognition_spend(uuid[]),
            public.erase_meal_photo_recognition(uuid), public.erase_meal_photo_on_health_withdrawal(),
            public.rotate_meal_photo_on_health_revision() FROM %I', role_name);
    END LOOP;
END $$;
GRANT EXECUTE ON FUNCTION public.release_meal_photo_recognition_spend(uuid[]),
    public.erase_meal_photo_recognition(uuid) TO ryft_api;
