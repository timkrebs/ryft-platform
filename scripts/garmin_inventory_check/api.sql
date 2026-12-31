-- The owner's Garmin inventory check, part 2 (read only, as ryft_api: SELECT on daily_scores since 0009, no new
-- grant). One account (psql variable uid, from stdin), days 2026-12-24 .. 2026-12-30. Presence and closed labels
-- only: never hrv_ms's number. hrv_metric_db is the label as stored in the database; what the API returns as
-- coverage.hrv_metric is proven separately, after a release.
\set VERBOSITY terse
\set SHOW_CONTEXT never
\pset footer off
BEGIN TRANSACTION READ ONLY;
SELECT current_setting('transaction_read_only') AS read_only;

\echo '-- stored score per wake day (daily_scores; hrv_metric_db = read from the database)'
SELECT g.day::date AS wake_day,
       CASE WHEN s.user_id IS NULL THEN 'no' ELSE 'yes' END AS score_row,
       CASE WHEN s.user_id IS NULL THEN '-'
            WHEN s.model_version IS NULL THEN 'none'
            WHEN s.model_version ~ '^[0-9]{4}\.[0-9]{1,2}\.[0-9]{1,2}$' THEN s.model_version
            ELSE 'other' END AS model,
       CASE WHEN s.hrv_ms IS NOT NULL THEN 'yes' ELSE 'no' END AS hrv_ms,
       CASE WHEN s.user_id IS NULL THEN '-'
            WHEN s.hrv_metric IS NULL THEN 'none'
            WHEN s.hrv_metric IN ('rmssd', 'sdnn') THEN s.hrv_metric
            ELSE 'other' END AS hrv_metric_db,
       CASE WHEN s.recovery IS NOT NULL THEN 'yes' ELSE 'no' END AS recovery
FROM generate_series(date '2026-12-24', date '2026-12-30', interval '1 day') AS g(day)
LEFT JOIN public.daily_scores s ON s.user_id = :'uid'::uuid AND s.day = g.day::date
ORDER BY 1;

ROLLBACK;
