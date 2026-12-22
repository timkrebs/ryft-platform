-- RL D.2. Run this read-only SELECT in the Supabase SQL editor. Only counts
-- by local date leave the query. daily_scores.day is already account-local.
WITH days AS (
    SELECT current_date - n AS day FROM generate_series(0, 27) AS n
), scored AS NOT MATERIALIZED (
    SELECT s.user_id, s.day, s.recovery,
           NOT s.calibrating OR s.calibrating_reason IN ('no_hrv', 'no_rhr') AS calibrated
    FROM public.daily_scores s
    WHERE s.day <= current_date AND s.recovery >= 1
      AND NOT EXISTS (SELECT 1 FROM public.deleted_users d WHERE d.id = s.user_id)
      AND NOT EXISTS (SELECT 1 FROM public.smoke_account a WHERE a.user_id = s.user_id)
), weeks AS (
    -- Include the six days before the report. A gap today need not end a low week.
    SELECT d.day, s.user_id, bool_or(s.day = d.day) AS scored_today,
           count(*) FILTER (WHERE s.recovery BETWEEN 1 AND 33) AS low_days
    FROM days d
    LEFT JOIN scored s ON s.day BETWEEN d.day - 6 AND d.day AND s.day >= current_date - 33
    GROUP BY d.day, s.user_id
), calibrated_days AS (
    SELECT user_id, day, recovery, row_number() OVER (PARTITION BY user_id ORDER BY day) AS n
    FROM scored
    WHERE calibrated
), history AS MATERIALIZED (
    -- Over the entire history, an account qualifies from its seventh scored
    -- calibrated day until (but excluding) its first calibrated score of 34 or more.
    SELECT user_id, min(day) FILTER (WHERE n = 7) AS seventh,
           min(day) FILTER (WHERE recovery >= 34) AS first_exit
    FROM calibrated_days
    GROUP BY user_id
)
SELECT w.day,
       count(*) FILTER (WHERE w.scored_today) AS scored,
       count(*) FILTER (WHERE w.low_days >= 5) AS low_5_of_7,
       count(*) FILTER (WHERE h.seventh <= w.day
                         AND (h.first_exit IS NULL OR h.first_exit > w.day)) AS never_left_low
FROM weeks w
-- Only accounts with a score in the trailing week can match their lifetime history.
LEFT JOIN history h ON h.user_id = w.user_id
GROUP BY w.day
ORDER BY w.day;
