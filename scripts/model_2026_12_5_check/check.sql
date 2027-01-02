-- Model 2026.12.5: the every-account check after the 455-day recompute (D479, docs/OPERATIONS.md → Rescoring →
-- Checking 2026.12.5). Read only, as ryft_api. check.sh sends the psql variable run on stdin: each account's
-- decision in the checked execution, from the job's own log lines (run.jq). The mapping stays inside this session;
-- the output is counts and closed labels only, never an account or a value.
--
-- Per account: rescored, with the first day the job logged (from), is checked against its own window, first day to
-- first day + 454 local dates; skipped (no consent at the time the job reached it) and failed are counted apart;
-- an account the run has no single decision for is unclear. The consent in force now is a separate column: it does
-- not prove what the job decided. Nothing here reruns anything; an unclear or edge day is reported, not repaired.
\set VERBOSITY terse
\set SHOW_CONTEXT never
\pset footer off
BEGIN TRANSACTION READ ONLY;
SELECT current_setting('transaction_read_only') AS read_only;

\echo '-- the run reference'
SELECT CASE WHEN (:'run'::jsonb ->> 'done')::boolean THEN 'yes' ELSE 'no' END AS run_done,
       (:'run'::jsonb ->> 'users')::int AS users_logged,
       jsonb_array_length(:'run'::jsonb -> 'decisions') AS decisions_logged;

\echo '-- days per run decision, consent now, part of the account''s own window'
WITH logged AS (
    SELECT r.user_id, r.outcome, r.first_day
    FROM jsonb_to_recordset(:'run'::jsonb -> 'decisions') AS r(user_id uuid, outcome text, first_day date)
), run AS (
    -- One decision per account; two different ones in the same run are unclear.
    SELECT user_id,
           CASE WHEN count(DISTINCT outcome || '/' || coalesce(first_day::text, '-')) = 1 THEN min(outcome)
                ELSE 'unclear' END AS outcome,
           CASE WHEN count(DISTINCT outcome || '/' || coalesce(first_day::text, '-')) = 1 THEN min(first_day) END AS first_day
    FROM logged GROUP BY user_id
), acct AS (
    SELECT u.id,
           CASE WHEN r.user_id IS NULL THEN 'unclear'
                WHEN r.outcome = 'rescored' AND r.first_day IS NULL THEN 'unclear'
                ELSE r.outcome END AS run,
           r.first_day,
           EXISTS (SELECT 1 FROM public.consents c
                   WHERE c.user_id = u.id AND c.kind = 'health_processing' AND c.revoked_at IS NULL) AS consent_now
    FROM public.users u
    LEFT JOIN run r ON r.user_id = u.id
)
SELECT a.run,
       CASE WHEN a.consent_now THEN 'in_force' ELSE 'none' END AS consent_now,
       CASE WHEN a.run <> 'rescored' THEN '-'
            WHEN s.day < a.first_day THEN 'before_window'
            WHEN s.day <= a.first_day + 454 THEN 'window'
            ELSE 'after_window' END AS part,
       s.model_version AS model,
       coalesce(s.hrv_metric, 'none') AS label,
       CASE WHEN s.hrv_ms IS NOT NULL THEN 'yes' ELSE 'no' END AS has_hrv,
       count(*) AS days,
       count(DISTINCT s.user_id) AS accounts
FROM public.daily_scores s
JOIN acct a ON a.id = s.user_id
GROUP BY 1, 2, 3, 4, 5, 6
ORDER BY 1, 2, 3, 4, 5, 6;

\echo '-- accounts per run decision and consent now (with or without days)'
WITH logged AS (
    SELECT r.user_id, r.outcome, r.first_day
    FROM jsonb_to_recordset(:'run'::jsonb -> 'decisions') AS r(user_id uuid, outcome text, first_day date)
), run AS (
    SELECT user_id,
           CASE WHEN count(DISTINCT outcome || '/' || coalesce(first_day::text, '-')) = 1 THEN min(outcome)
                ELSE 'unclear' END AS outcome,
           CASE WHEN count(DISTINCT outcome || '/' || coalesce(first_day::text, '-')) = 1 THEN min(first_day) END AS first_day
    FROM logged GROUP BY user_id
)
SELECT CASE WHEN r.user_id IS NULL THEN 'unclear'
            WHEN r.outcome = 'rescored' AND r.first_day IS NULL THEN 'unclear'
            ELSE r.outcome END AS run,
       CASE WHEN EXISTS (SELECT 1 FROM public.consents c
                         WHERE c.user_id = u.id AND c.kind = 'health_processing' AND c.revoked_at IS NULL)
            THEN 'in_force' ELSE 'none' END AS consent_now,
       count(*) AS accounts
FROM public.users u
LEFT JOIN run r ON r.user_id = u.id
GROUP BY 1, 2
ORDER BY 1, 2;

ROLLBACK;
