-- Model 2026.12.5: the every-account check after the 455-day recompute (D479, docs/OPERATIONS.md → Rescoring →
-- Checking 2026.12.5). One read-only SELECT for the Supabase SQL editor of production. Counts only: no account,
-- no value leaves it.
--
-- Replace JOB_START (twice: both lines below) with the start time of the rescore execution in UTC, for example
-- 2026-12-31 10:30:00+00. Left as is, the query fails instead of guessing.
--
-- The window is the job's own (cmd/scoring rescoreChunks): per account, 455 local dates up to and including its
-- cutoff, the account's local date at JOB_START in its current zone, so from cutoff - 454 to cutoff. A day after
-- the cutoff was scored by the deployed service (after_cutoff); a day before the window is not the job's
-- (before_window). The job skipped accounts without a health processing consent in force (consent none); they are
-- counted apart and keep their model.
WITH acct AS (
    SELECT u.id,
           (timestamptz 'JOB_START' AT TIME ZONE u.tz)::date AS cutoff,
           EXISTS (SELECT 1 FROM public.consents c
                   WHERE c.user_id = u.id AND c.kind = 'health_processing' AND c.revoked_at IS NULL) AS consent
    FROM public.users u
    WHERE timestamptz 'JOB_START' IS NOT NULL
)
SELECT CASE WHEN a.consent THEN 'in_force' ELSE 'none' END AS consent,
       CASE WHEN s.day > a.cutoff THEN 'after_cutoff'
            WHEN s.day >= a.cutoff - 454 THEN 'window'
            ELSE 'before_window' END AS part,
       s.model_version AS model,
       coalesce(s.hrv_metric, 'none') AS label,
       (s.hrv_ms IS NOT NULL) AS has_hrv,
       count(*) AS days,
       count(DISTINCT s.user_id) AS accounts
FROM public.daily_scores s
JOIN acct a ON a.id = s.user_id
GROUP BY 1, 2, 3, 4, 5
ORDER BY 1, 2, 3, 4, 5;
