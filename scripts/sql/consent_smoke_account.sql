-- Record the production smoke account's consent for a privacy policy version (D286, D319).
--
-- WHO RUNS IT: the operator, in the Supabase SQL editor of the production project as `postgres` (the owner).
--   The smoke bearer cannot write consent (POST/DELETE /v1/me/consent are not on its allowlist), so this
--   file is the only way the smoke account consents to a new version.
-- BEFORE: the smoke account is bound (scripts/sql/bind_smoke_account.sql). The consent gate is an exact match:
--   the account's current consent (its newest unrevoked one) must equal the serving revision's
--   PRIVACY_POLICY_VERSION, or the smoke sync gets 403 consent_required. This file makes the version you give
--   the account's ONLY unrevoked consent. Run it
--   - with the NEW version right before the merge that moves PRIVACY_POLICY_VERSION (deploy/run/config.env),
--     with nothing else merged in between: until the new revision serves, the old one refuses the smoke
--     sync (the account's consent is for a version it does not serve);
--   - with the OLD version again after a rollback or a revert of that merge (it becomes current again, as a
--     new row, also when the account consented to it before);
--   - once after the bind, if the account has no consent yet.
-- HOW: replace the one marked literal (<PRIVACY_POLICY_VERSION>) with that version (YYYY-MM-DD, the
--   value of PRIVACY_POLICY_VERSION), paste the WHOLE file, run it. The editor sends the file as one
--   query, which Postgres runs as one transaction: all or nothing. In psql use
--   `psql --single-transaction -f` (plain `-f` would run each statement on its own). A rerun changes nothing.
-- EXPECT: the last statement returns exactly `1 row`: the account's current consent, with policy_version
--   equal to the version you pasted and revoked_at empty; no other unrevoked row remains. Any refusal raises
--   an error that says why, and nothing is changed; so does a run that would not leave the version current.
--
-- The consent is changed only when ALL of these hold:
--   1. the version is a real date written YYYY-MM-DD (the placeholder left in is refused);
--   2. public.smoke_account holds a row (an unbound smoke is refused; this file never picks an account);
--   3. that account is in auth.users and its email is smoke@ryftapp.de (v_email below; compared without
--      regard to case): a wrong binding never receives a consent.
-- It acts only on the account in public.smoke_account, under the same per-user lock as the app's own grant
-- and withdrawal (backend/internal/store/beta.go), and writes them as those do:
--   - the version already is the current consent: it stays (its granted_at too); other unrevoked rows are
--     revoked; nothing else changes, so a rerun changes nothing;
--   - otherwise every unrevoked row is revoked and one row for the version is added, which is current.
-- Its times are consent event times (store.consentEventAtSQL): the database clock after the lock, but after
-- every grant and withdrawal the account has, so the rows keep the lock's order even after a clock step; the
-- added row is dated after the withdrawals. Any change moves the account's consent revision (users.consent_rev),
-- as the app's writes do, so an app grant read before this run is refused (409 consent_changed). Replacing the
-- current consent is a withdrawal and a grant, so it also erases the account's coach decision log, pending
-- work, COACH_GUARDRAIL claims and guardrail period, as store.RevokeConsent does (D361, D380); the due markers stay.
-- Revoking the other rows is fine here: this is the synthetic smoke account (D286), not a person; a person's
-- consents are never touched by it.

DO $consent$
DECLARE
    -- >>> REPLACE the text between the quotes with the new PRIVACY_POLICY_VERSION (YYYY-MM-DD). <<<
    v_version text := '<PRIVACY_POLICY_VERSION>';
    -- The same value as v_email in bind_smoke_account.sql and smokeEmail in backend/internal/db/migrate_smoke_test.go.
    v_email   constant text := 'smoke@ryftapp.de';
    v_id      uuid;
    v_mail    text;
    v_n       integer;
    v_keep    bigint;      -- the current row, kept when it is the version's
    v_new     bigint;      -- the row added for the version
    v_current text;
    v_at      timestamptz;
BEGIN
    IF v_version !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' THEN
        RAISE EXCEPTION 'smoke consent refused: the version % is not YYYY-MM-DD', v_version;
    END IF;
    BEGIN
        IF to_char(v_version::date, 'YYYY-MM-DD') <> v_version THEN
            RAISE EXCEPTION 'smoke consent refused: the version % is not a real date', v_version;
        END IF;
    EXCEPTION WHEN datetime_field_overflow OR invalid_datetime_format THEN
        RAISE EXCEPTION 'smoke consent refused: the version % is not a real date', v_version;
    END;

    SELECT user_id INTO v_id FROM public.smoke_account;
    IF v_id IS NULL THEN
        RAISE EXCEPTION 'smoke consent refused: public.smoke_account is empty, no smoke account is bound (run bind_smoke_account.sql first)';
    END IF;
    SELECT count(*), min(email) INTO v_n, v_mail FROM auth.users WHERE id = v_id;
    IF v_n = 0 THEN
        RAISE EXCEPTION 'smoke consent refused: the bound account % is not in auth.users', v_id;
    END IF;
    IF v_mail IS NULL OR lower(v_mail) <> lower(v_email) THEN
        RAISE EXCEPTION 'smoke consent refused: the bound account % does not have the email % in auth.users', v_id, v_email;
    END IF;

    -- The lock of the app's own grant and withdrawal (store.lockApply): they wait for this run, and it for them.
    PERFORM pg_advisory_xact_lock(7419005, hashtext(v_id::text));
    -- The current consent, selected as the app selects it (store.currentConsentSQL).
    SELECT id, policy_version INTO v_keep, v_current FROM public.consents
     WHERE user_id = v_id AND kind = 'health_processing' AND revoked_at IS NULL
     ORDER BY granted_at DESC, id DESC LIMIT 1;
    IF v_current IS DISTINCT FROM v_version THEN
        v_keep := NULL; -- not the version's: revoke it with the rest and add a row
    END IF;
    IF v_keep IS NULL OR EXISTS (SELECT 1 FROM public.consents WHERE user_id = v_id AND kind = 'health_processing'
                                   AND revoked_at IS NULL AND id <> v_keep) THEN
        -- A consent event time (store.consentEventAtSQL), after the lock and after every recorded event.
        v_at := GREATEST(clock_timestamp(),
                  (SELECT max(GREATEST(granted_at, COALESCE(revoked_at, granted_at))) FROM public.consents
                    WHERE user_id = v_id AND kind = 'health_processing') + interval '1 microsecond');
        UPDATE public.consents SET revoked_at = v_at
         WHERE user_id = v_id AND kind = 'health_processing' AND revoked_at IS NULL AND id IS DISTINCT FROM v_keep;
        IF v_keep IS NULL THEN
            -- The current consent is withdrawn, so the coach's side effects of a withdrawal follow, exactly the
            -- deletes of store.RevokeConsent (D361): the logged decisions, the pending work and the account's
            -- COACH_GUARDRAIL claims and its guardrail period. The due markers and every other claim stay, as they do there.
            DELETE FROM public.coach_decisions WHERE user_id = v_id;
            DELETE FROM public.coach_decision_pending WHERE user_id = v_id;
            DELETE FROM public.notifications_sent WHERE user_id = v_id AND category = 'COACH_GUARDRAIL';
            DELETE FROM public.coach_guardrail_periods WHERE user_id = v_id;
            INSERT INTO public.consents (user_id, kind, policy_version, app_version, granted_at)
            VALUES (v_id, 'health_processing', v_version, 'operator-sql', v_at + interval '1 microsecond')
            RETURNING id INTO v_new;
            -- The grant's own side effect, as store.grantConsent does it (rebindCoachPending): pending work moves
            -- to the new grant. This file always withdraws first, so there is none left and the statement moves
            -- nothing; it stays so the file mirrors grantConsent if the order ever changes.
            UPDATE public.coach_decision_pending SET grant_id = v_new WHERE user_id = v_id;
        END IF;
        -- The account's consent revision moves, as on the app's grant and withdrawal (store.bumpConsentRev).
        UPDATE public.users SET consent_rev = consent_rev + 1 WHERE id = v_id;
    END IF;

    -- The run must leave exactly one unrevoked consent, for the version; otherwise nothing is changed.
    SELECT count(*), min(policy_version) INTO v_n, v_current FROM public.consents
     WHERE user_id = v_id AND kind = 'health_processing' AND revoked_at IS NULL;
    IF v_n <> 1 OR v_current IS DISTINCT FROM v_version THEN
        RAISE EXCEPTION 'smoke consent refused: the run would leave % unrevoked consents (current %), not one for %; nothing is changed',
            v_n, coalesce(v_current, 'none'), v_version;
    END IF;
END
$consent$;

-- The smoke account's current consent: one row.
SELECT c.user_id, c.policy_version, c.granted_at, c.revoked_at, c.app_version
  FROM public.consents c
 WHERE c.user_id = (SELECT user_id FROM public.smoke_account)
   AND c.kind = 'health_processing' AND c.revoked_at IS NULL
 ORDER BY c.granted_at DESC, c.id DESC
 LIMIT 1;
