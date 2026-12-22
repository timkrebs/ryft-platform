-- D459. CREATE POLICY takes ACCESS EXCLUSIVE on feature_flags until commit.
-- Metadata only, no row rewrite. Roll back after retiring the preview readers:
-- DROP POLICY ingest_connect_garmin ON public.feature_flags;
-- REVOKE SELECT (key, enabled, rollout_pct, allow_user_ids) ON public.feature_flags FROM ryft_ingest;
SET LOCAL lock_timeout = '5s';
GRANT SELECT (key, enabled, rollout_pct, allow_user_ids) ON public.feature_flags TO ryft_ingest;
CREATE POLICY ingest_connect_garmin ON public.feature_flags
    FOR SELECT TO ryft_ingest USING (key = 'connect.garmin');
