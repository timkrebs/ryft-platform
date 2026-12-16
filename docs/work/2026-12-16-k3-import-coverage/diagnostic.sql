-- Run in psql with -v user_id=<uuid> -v tz=Europe/Berlin -v today=YYYY-MM-DD.
-- The defaults match the checked-in settings for this change. Pass consent_mode and
-- policy_version for the API revision being compared. Pass listed_providers as a
-- comma-separated list of provider source IDs from that account's response, omitting
-- healthkit. This supplies the revision's provider registry and per-account flag decisions.
-- Compare after the route's 10-second cache has expired. No row means import_coverage is null.
\if :{?consent_mode}
\else
\set consent_mode on
\endif
\if :{?policy_version}
\else
\set policy_version 2026-12-08
\endif
\if :{?listed_providers}
\else
\set listed_providers ''
\endif

WITH params AS (
    SELECT :'user_id'::uuid AS user_id, :'tz'::text AS tz, :'today'::date AS today,
           :'consent_mode'::text AS consent_mode, :'policy_version'::text AS policy_version,
           string_to_array(:'listed_providers'::text, ',') AS listed_providers
), nights AS (
    SELECT count(DISTINCT ds.day) AS total, min(ds.day) AS first_day, max(ds.day) AS last_day
    FROM daily_scores ds, params p
    WHERE ds.user_id = p.user_id AND ds.day BETWEEN p.today - 399 AND p.today
      AND ds.sleep_actual_min > 0
), training AS (
    SELECT count(*) AS total, min((w.start_at AT TIME ZONE p.tz)::date) AS first_day,
           max((w.start_at AT TIME ZONE p.tz)::date) AS last_day
    FROM workouts w, params p
    WHERE w.user_id = p.user_id AND w.duplicate_of IS NULL
      AND (w.start_at AT TIME ZONE p.tz)::date BETWEEN p.today - 399 AND p.today
), heart_rate AS (
    SELECT count(DISTINCT (s.start_at AT TIME ZONE p.tz)::date) AS total,
           min((s.start_at AT TIME ZONE p.tz)::date) AS first_day,
           max((s.start_at AT TIME ZONE p.tz)::date) AS last_day
    FROM samples s, params p
    WHERE s.user_id = p.user_id AND s.type = 'heart_rate' AND s.value BETWEEN 25 AND 250
      AND (s.start_at AT TIME ZONE p.tz)::date BETWEEN p.today - 399 AND p.today
)
SELECT to_char(least(n.first_day, w.first_day, h.first_day), 'YYYY-MM-DD') AS "from",
       to_char(greatest(n.last_day, w.last_day, h.last_day), 'YYYY-MM-DD') AS "to",
       n.total AS sleep_nights, w.total AS workouts, h.total AS heart_rate_days,
       NOT EXISTS (SELECT 1 FROM score_queue q WHERE q.user_id = p.user_id AND q.scored_at IS NULL)
       AND NOT EXISTS (
           SELECT 1 FROM connections c JOIN provider_inbox i USING (user_id, provider)
           WHERE c.user_id = p.user_id AND c.provider = ANY(p.listed_providers)
             AND c.status IN ('connected', 'needs_reauth') AND i.state = 'pending'
       )
       AND (p.consent_mode <> 'on' OR p.policy_version IS NOT DISTINCT FROM (
           SELECT c.policy_version FROM consents c
           WHERE c.user_id = p.user_id AND c.kind = 'health_processing' AND c.revoked_at IS NULL
           ORDER BY c.granted_at DESC, c.id DESC LIMIT 1
       )) AS complete
FROM params p, nights n, training w, heart_rate h
WHERE EXISTS (SELECT 1 FROM devices d WHERE d.user_id = p.user_id AND d.last_sync_at IS NOT NULL);
