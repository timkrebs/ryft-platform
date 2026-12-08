ALTER TABLE public.users
    ADD COLUMN recognition_memory_enabled boolean,
    ADD COLUMN recognition_memory_revision bigint NOT NULL DEFAULT 0;
ALTER TABLE public.nutrition_recognition_admissions ADD COLUMN recognition_memory_revision bigint;
ALTER TABLE public.nutrition_recognition_drafts ADD COLUMN recognition_memory_revision bigint;

CREATE TABLE public.nutrition_recognition_memory (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    label text NOT NULL,
    language text NOT NULL,
    -- Keep the selection until the next lookup can detect a retired catalog entry.
    food_id uuid NOT NULL,
    quantity double precision NOT NULL,
    unit text NOT NULL,
    portion_id uuid,
    times_chosen bigint NOT NULL DEFAULT 1,
    last_chosen_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, label, language)
);

CREATE INDEX nutrition_recognition_memory_last_chosen
    ON public.nutrition_recognition_memory (last_chosen_at);

CREATE TABLE public.nutrition_recognition_correction_weeks (
    week_start date PRIMARY KEY CHECK (extract(isodow FROM week_start) = 1),
    salt uuid DEFAULT gen_random_uuid()
);

CREATE TABLE public.nutrition_recognition_correction_rates (
    week_start date NOT NULL REFERENCES public.nutrition_recognition_correction_weeks ON DELETE CASCADE,
    label text NOT NULL CHECK (label = 'other' OR label ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'),
    language text NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('kept', 'food_changed', 'amount_changed', 'removed', 'added')),
    count bigint NOT NULL CHECK (count > 0),
    PRIMARY KEY (week_start, label, language, outcome)
);

CREATE TABLE public.nutrition_recognition_correction_contributors (
    week_start date NOT NULL REFERENCES public.nutrition_recognition_correction_weeks ON DELETE CASCADE,
    label text NOT NULL,
    language text NOT NULL,
    outcome text NOT NULL,
    contributor_hash bytea NOT NULL CHECK (octet_length(contributor_hash) = 32),
    PRIMARY KEY (week_start, label, language, outcome, contributor_hash)
);

ALTER TABLE public.nutrition_recognition_memory ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_correction_weeks ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_correction_rates ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_correction_contributors ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON public.nutrition_recognition_memory, public.nutrition_recognition_correction_weeks,
    public.nutrition_recognition_correction_rates, public.nutrition_recognition_correction_contributors FROM PUBLIC;

CREATE FUNCTION public.redact_meal_photo_personal_candidates(items jsonb)
RETURNS jsonb LANGUAGE sql IMMUTABLE STRICT SET search_path = '' AS $$
    SELECT COALESCE(jsonb_agg(
        CASE WHEN jsonb_typeof(item->'candidates') = 'array' THEN
            jsonb_set(item, '{candidates}', (
                SELECT COALESCE(jsonb_agg(candidate ORDER BY candidate_position), '[]'::jsonb)
                FROM jsonb_array_elements(item->'candidates') WITH ORDINALITY AS choices(candidate, candidate_position)
                WHERE NOT COALESCE(candidate->'match_basis' ? 'personal', false)
            ))
        ELSE item END ORDER BY item_position), '[]'::jsonb)
    FROM jsonb_array_elements(items) WITH ORDINALITY AS lines(item, item_position);
$$;

CREATE FUNCTION public.erase_meal_photo_memory(account_id uuid)
RETURNS void LANGUAGE plpgsql SET search_path = '' AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(7419005, hashtext(account_id::text));
    UPDATE public.users SET recognition_memory_revision = recognition_memory_revision + 1 WHERE id = account_id;
    DELETE FROM public.nutrition_recognition_memory WHERE user_id = account_id;
    UPDATE public.nutrition_recognition_drafts
    SET items = public.redact_meal_photo_personal_candidates(items)
    WHERE user_id = account_id AND state = 'ready'
        AND items @? '$[*].candidates[*].match_basis[*] ? (@ == "personal")';
END;
$$;

CREATE OR REPLACE FUNCTION public.erase_meal_photo_recognition(account_id uuid)
RETURNS void LANGUAGE plpgsql SET search_path = '' AS $$
DECLARE unclaimed uuid[];
BEGIN
    PERFORM public.erase_meal_photo_memory(account_id);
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

-- The shared eraser now takes the account and user-row locks before it touches admissions.
CREATE OR REPLACE FUNCTION public.erase_meal_photo_on_health_withdrawal()
RETURNS trigger LANGUAGE plpgsql SET search_path = '' AS $$
BEGIN
    PERFORM public.erase_meal_photo_recognition(NEW.user_id);
    RETURN NULL;
END;
$$;

REVOKE EXECUTE ON FUNCTION public.redact_meal_photo_personal_candidates(jsonb),
    public.erase_meal_photo_memory(uuid) FROM PUBLIC;

DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE ALL ON public.nutrition_recognition_memory, public.nutrition_recognition_correction_weeks,
            public.nutrition_recognition_correction_rates, public.nutrition_recognition_correction_contributors FROM %I', role_name);
        EXECUTE format('REVOKE EXECUTE ON FUNCTION public.redact_meal_photo_personal_candidates(jsonb),
            public.erase_meal_photo_memory(uuid) FROM %I', role_name);
    END LOOP;
END $$;

CREATE POLICY nutrition_recognition_memory_api ON public.nutrition_recognition_memory
    TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_correction_weeks_api ON public.nutrition_recognition_correction_weeks
    TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_correction_rates_api ON public.nutrition_recognition_correction_rates
    TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_correction_contributors_api ON public.nutrition_recognition_correction_contributors
    TO ryft_api USING (true) WITH CHECK (true);

GRANT SELECT, INSERT, UPDATE, DELETE ON public.nutrition_recognition_memory,
    public.nutrition_recognition_correction_weeks TO ryft_api;
GRANT SELECT, INSERT, UPDATE ON public.nutrition_recognition_correction_rates TO ryft_api;
GRANT INSERT, SELECT, DELETE ON public.nutrition_recognition_correction_contributors TO ryft_api;
GRANT EXECUTE ON FUNCTION public.redact_meal_photo_personal_candidates(jsonb),
    public.erase_meal_photo_memory(uuid) TO ryft_api;

INSERT INTO public.feature_flags (key, enabled, rollout_pct) VALUES ('nutrition.recognition_memory', false, 0)
ON CONFLICT (key) DO NOTHING;
