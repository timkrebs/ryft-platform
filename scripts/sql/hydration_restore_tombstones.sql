-- Run in the transaction and session that loaded pg_temp.hydration_restore_tombstones.
-- Keep traffic closed until this transaction commits (OPERATIONS.md → Backups).
DO $$
DECLARE
    tombstone record;
    seq bigint;
BEGIN
    UPDATE public.hydration_sync_generation SET generation = gen_random_uuid() WHERE singleton;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'hydration sync generation is missing';
    END IF;

    FOR tombstone IN
        SELECT saved.kind, saved.user_id, saved.id, saved.deleted_at,
               greatest(coalesce(tag.revision, log.revision, 0) + 1, saved.revision) AS revision
        FROM pg_temp.hydration_restore_tombstones saved
        JOIN public.users u ON u.id = saved.user_id
        LEFT JOIN public.deleted_users erased ON erased.id = saved.user_id
        LEFT JOIN public.hydration_tags tag ON saved.kind = 'tag'
            AND (tag.user_id, tag.tag_id) = (saved.user_id, saved.id)
        LEFT JOIN public.hydration_logs log ON saved.kind = 'log'
            AND (log.user_id, log.client_log_id) = (saved.user_id, saved.id)
        WHERE erased.id IS NULL AND (
            coalesce(tag.deleted_at, log.deleted_at) IS NULL
            OR coalesce(tag.revision, log.revision) < saved.revision
        )
        ORDER BY saved.user_id, saved.kind, saved.id
    LOOP
        INSERT INTO public.hydration_sync_state AS state (user_id, last_seq)
        VALUES (tombstone.user_id, 1)
        ON CONFLICT (user_id) DO UPDATE SET last_seq = state.last_seq + 1
        RETURNING last_seq INTO seq;

        IF tombstone.kind = 'tag' THEN
            INSERT INTO public.hydration_tags (user_id, tag_id, revision, deleted_at, change_seq)
            VALUES (tombstone.user_id, tombstone.id, tombstone.revision, tombstone.deleted_at, seq)
            ON CONFLICT (user_id, tag_id) DO UPDATE SET name = NULL, volume_ml = NULL, drink_type = NULL,
                default_mode = NULL, caffeine_mg = NULL, created_at = NULL, updated_at = NULL,
                revision = excluded.revision, deleted_at = excluded.deleted_at, change_seq = excluded.change_seq;
        ELSE
            INSERT INTO public.hydration_logs (user_id, client_log_id, revision, deleted_at, change_seq)
            VALUES (tombstone.user_id, tombstone.id, tombstone.revision, tombstone.deleted_at, seq)
            ON CONFLICT (user_id, client_log_id) DO UPDATE SET tag_id = NULL, volume_ml = NULL, drink_type = NULL,
                caffeine_mg = NULL, effective_hydration_ml = NULL, factor_version = NULL, logged_at = NULL,
                logged_at_offset_minutes = NULL, timezone = NULL, local_date = NULL, source = NULL,
                healthkit_sample_uuid = NULL, create_fingerprint = NULL, created_at = NULL, updated_at = NULL,
                revision = excluded.revision, deleted_at = excluded.deleted_at, change_seq = excluded.change_seq;
        END IF;
    END LOOP;
END $$;
