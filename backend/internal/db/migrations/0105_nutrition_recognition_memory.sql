ALTER TABLE public.users ADD COLUMN recognition_memory_enabled boolean;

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

CREATE TABLE public.nutrition_recognition_correction_rates (
    day date NOT NULL,
    label text NOT NULL,
    language text NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('kept', 'food_changed', 'amount_changed', 'removed', 'added')),
    count bigint NOT NULL CHECK (count > 0),
    PRIMARY KEY (day, label, language, outcome)
);

ALTER TABLE public.nutrition_recognition_memory ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.nutrition_recognition_correction_rates ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON public.nutrition_recognition_memory, public.nutrition_recognition_correction_rates FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
    FOR role_name IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated', 'service_role') LOOP
        EXECUTE format('REVOKE ALL ON public.nutrition_recognition_memory,
            public.nutrition_recognition_correction_rates FROM %I', role_name);
    END LOOP;
END $$;

CREATE POLICY nutrition_recognition_memory_api ON public.nutrition_recognition_memory
    TO ryft_api USING (true) WITH CHECK (true);
CREATE POLICY nutrition_recognition_correction_rates_api ON public.nutrition_recognition_correction_rates
    TO ryft_api USING (true) WITH CHECK (true);

GRANT SELECT, INSERT, UPDATE, DELETE ON public.nutrition_recognition_memory,
    public.nutrition_recognition_correction_rates TO ryft_api;

INSERT INTO public.feature_flags (key, enabled, rollout_pct) VALUES ('nutrition.recognition_memory', false, 0)
ON CONFLICT (key) DO NOTHING;
