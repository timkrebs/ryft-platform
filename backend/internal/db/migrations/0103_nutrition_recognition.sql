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
    cost_micro_usd bigint CHECK (cost_micro_usd >= 0)
);
CREATE INDEX model_spend_attempts_armed_at ON public.model_spend_attempts(armed_at) WHERE state = 'armed';
CREATE INDEX model_spend_attempts_created_at ON public.model_spend_attempts(created_at) WHERE state = 'reserved';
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
