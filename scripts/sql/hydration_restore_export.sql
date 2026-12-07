-- D396: one snapshot for the offline restore repair. Keep its CSV private.
SELECT 'tag' AS kind, user_id, tag_id AS id, revision, deleted_at, erased_revision, erased_at,
       CASE WHEN replacement THEN name END AS name,
       CASE WHEN replacement THEN volume_ml END AS volume_ml,
       CASE WHEN replacement THEN drink_type END AS drink_type,
       CASE WHEN replacement THEN default_mode END AS default_mode,
       CASE WHEN replacement THEN caffeine_mg END AS caffeine_mg,
       NULL::boolean AS unknown_delete, NULL::timestamptz AS eligible_at, NULL::int AS revision_floor
FROM (
    SELECT *, deleted_at IS NULL AND erased_revision IS NOT NULL AS replacement
    FROM public.hydration_tags
) tags
UNION ALL
SELECT 'log', user_id, client_log_id, revision, deleted_at, NULL, NULL,
       NULL, NULL, NULL, NULL, NULL, unknown_delete, NULL, NULL
FROM public.hydration_logs
UNION ALL
SELECT 'state', user_id, user_id, NULL, NULL, NULL, NULL,
       NULL, NULL, NULL, NULL, NULL, NULL, eligible_at, revision_floor
FROM public.hydration_sync_state;
