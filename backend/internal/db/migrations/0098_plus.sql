-- D377. Allowed purchase facts only. The API owns all reads and writes.
SET LOCAL lock_timeout = '5s';

CREATE TABLE plus_tokens (
    token uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    own boolean NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX plus_tokens_one_own ON plus_tokens (user_id) WHERE own;
CREATE INDEX plus_tokens_user ON plus_tokens (user_id);

CREATE TABLE plus_purchases (
    original_id text PRIMARY KEY,
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    unbound_since timestamptz,
    bound_purchase_at timestamptz,
    bound_transaction_id text,
    reconciled_at timestamptz, -- the reconcile's last call to Apple for it (D378): each bound purchase once a day
    apple_answered_at timestamptz, -- Apple's last successful status answer for it: the reconcile asks until one follows the period's end
    CHECK ((user_id IS NULL) = (unbound_since IS NOT NULL))
);
CREATE INDEX plus_purchases_user ON plus_purchases (user_id);
CREATE INDEX plus_purchases_reconcile ON plus_purchases (reconciled_at NULLS FIRST) WHERE user_id IS NOT NULL;
CREATE INDEX plus_purchases_retention ON plus_purchases (unbound_since) WHERE user_id IS NULL;

CREATE TABLE plus_transactions (
    transaction_id text PRIMARY KEY,
    original_id text NOT NULL REFERENCES plus_purchases(original_id) ON DELETE CASCADE,
    product text NOT NULL,
    environment text NOT NULL CHECK (environment IN ('production','sandbox')),
    ownership text NOT NULL,
    app_account_token uuid,
    purchase_at timestamptz NOT NULL,
    signed_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL,
    expires_at timestamptz,
    revoked_at timestamptz,
    refund_reversed_at timestamptz,
    confirmed boolean NOT NULL,
    renewal_confirmed boolean NOT NULL,
    apple_status smallint NOT NULL DEFAULT 0 CHECK (apple_status BETWEEN 0 AND 5),
    evidence_at timestamptz
);
CREATE INDEX plus_transactions_purchase ON plus_transactions (original_id, purchase_at DESC, transaction_id DESC);

CREATE TABLE plus_renewals (
    original_id text PRIMARY KEY REFERENCES plus_purchases(original_id) ON DELETE CASCADE,
    signed_at timestamptz NOT NULL,
    will_renew boolean NOT NULL,
    billing_retry boolean NOT NULL,
    grace_end timestamptz
);

CREATE TABLE plus_grants (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    until_at timestamptz NOT NULL,
    reason text NOT NULL CHECK (reason IN ('founder','tester','support','press','other')),
    note text CHECK (char_length(note) <= 200),
    created_at timestamptz NOT NULL,
    created_kind text NOT NULL CHECK (created_kind IN ('key','user')),
    created_actor_user uuid REFERENCES users(id) ON DELETE SET NULL,
    created_actor_key text,
    ended_at timestamptz,
    ended_kind text CHECK (ended_kind IN ('key','user')),
    ended_actor_user uuid REFERENCES users(id) ON DELETE SET NULL,
    ended_actor_key text,
    ended_reason text CHECK (ended_reason IN ('replaced','revoked','expired','merged'))
);
CREATE UNIQUE INDEX plus_grants_current ON plus_grants (user_id) WHERE ended_at IS NULL;
CREATE INDEX plus_grants_user ON plus_grants (user_id,created_at DESC);

CREATE TABLE plus_notifications (
    id uuid PRIMARY KEY,
    notification_uuid uuid NOT NULL UNIQUE,
    type text NOT NULL,
    subtype text NOT NULL,
    environment text NOT NULL CHECK (environment IN ('production','sandbox')),
    signed_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('applied','ignored','unbound','invalid')),
    original_id text REFERENCES plus_purchases(original_id) ON DELETE CASCADE,
    processed_at timestamptz,
    previous_active boolean NOT NULL DEFAULT false
);
CREATE INDEX plus_notifications_retention ON plus_notifications (received_at);
CREATE INDEX plus_notifications_purchase ON plus_notifications (original_id,received_at DESC);

CREATE TABLE plus_links (
    original_id text PRIMARY KEY REFERENCES plus_purchases(original_id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state text NOT NULL CHECK (state IN ('pending','done','failed')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX plus_links_user ON plus_links (user_id);
CREATE INDEX plus_links_pending ON plus_links (created_at) WHERE state='pending';

-- D362: the keyed hash (HMAC-SHA256 under PLUS_ERASURE_KEY) of an erased purchase's original transaction ID, and
-- nothing else: no account, no date (a time next to the hash would name the account through deleted_users).
-- While a hash is here no token binds the purchase; support's link removes it.
CREATE TABLE plus_erased (
    hash bytea PRIMARY KEY CHECK (octet_length(hash) = 32)
);

DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['plus_tokens','plus_purchases','plus_transactions','plus_renewals',
                             'plus_grants','plus_notifications','plus_links','plus_erased'] LOOP
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO ryft_api', t);
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY plus_api ON %I TO ryft_api USING (true) WITH CHECK (true)', t);
        IF to_regprocedure('auth.uid()') IS NOT NULL
           AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
            EXECUTE format('REVOKE ALL ON %I FROM anon, authenticated, service_role', t);
        END IF;
    END LOOP;
END $$;
