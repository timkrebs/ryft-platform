-- D396: run in the transaction and session that loaded pg_temp.hydration_restore_snapshot.
-- Keep traffic closed until this transaction commits (OPERATIONS.md → Backups).
DO $$
DECLARE
    saved_row record;
    seq bigint;
    legacy boolean := to_regclass('pg_temp.hydration_restore_snapshot') IS NULL;
    replacement boolean;
    erased_time timestamptz;
BEGIN
    UPDATE public.hydration_sync_generation SET generation = gen_random_uuid() WHERE singleton;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'hydration sync generation is missing';
    END IF;

    -- The prior tombstone-only format keeps its original repair and retry semantics.
    IF legacy THEN
        CREATE TEMP TABLE hydration_restore_snapshot ON COMMIT DROP AS
        SELECT kind, user_id, id, revision, deleted_at,
               CASE WHEN kind = 'tag' THEN revision END AS erased_revision,
               CASE WHEN kind = 'tag' THEN deleted_at END AS erased_at,
               NULL::text AS name, NULL::int AS volume_ml, NULL::text AS drink_type,
               NULL::text AS default_mode, NULL::numeric AS caffeine_mg, NULL::boolean AS unknown_delete,
               NULL::timestamptz AS eligible_at, NULL::int AS revision_floor
        FROM pg_temp.hydration_restore_tombstones;
    END IF;

    INSERT INTO public.hydration_sync_state AS state (user_id, last_seq, eligible_at, revision_floor)
    SELECT saved.user_id, 1, saved.eligible_at, saved.revision_floor
    FROM pg_temp.hydration_restore_snapshot saved
    JOIN public.users u ON u.id = saved.user_id
    WHERE saved.kind = 'state' AND NOT EXISTS (SELECT FROM public.deleted_users WHERE id = saved.user_id)
    ON CONFLICT (user_id) DO UPDATE SET
        eligible_at = greatest(state.eligible_at, excluded.eligible_at),
        revision_floor = greatest(state.revision_floor, excluded.revision_floor);

    FOR saved_row IN
        WITH exported AS (
            SELECT * FROM pg_temp.hydration_restore_snapshot WHERE kind IN ('tag', 'log')
        ), restored AS (
            SELECT 'tag' AS kind, user_id, tag_id AS id, revision, deleted_at, NULL::boolean AS unknown_delete
            FROM public.hydration_tags
            UNION ALL
            SELECT 'log', user_id, client_log_id, revision, deleted_at, unknown_delete
            FROM public.hydration_logs
        )
        SELECT records.kind, records.user_id, records.id, saved.deleted_at, saved.erased_at, saved.erased_revision,
               saved.name, saved.volume_ml, saved.drink_type, saved.default_mode, saved.caffeine_mg,
               coalesce(saved.unknown_delete, restored.unknown_delete, false) AS unknown_delete,
               CASE
                   WHEN legacy THEN greatest(coalesce(restored.revision, 0) + 1, saved.revision)
                   ELSE greatest(restored.revision, saved.revision,
                       CASE WHEN saved.revision IS NULL THEN snapshot_state.revision_floor END) + 1
               END AS next_revision,
               CASE
                   WHEN legacy OR restored.revision IS NULL THEN true
                   WHEN records.kind = 'tag' THEN coalesce(restored.revision < saved.erased_revision, false)
                   ELSE saved.deleted_at IS NOT NULL
                       AND (restored.deleted_at IS NULL OR restored.revision < saved.revision)
               END AS replace_row
        FROM exported saved FULL JOIN restored USING (kind, user_id, id) AS records
        LEFT JOIN pg_temp.hydration_restore_snapshot snapshot_state
            ON snapshot_state.kind = 'state' AND snapshot_state.user_id = records.user_id
        WHERE EXISTS (SELECT FROM public.users u WHERE u.id = records.user_id)
          AND NOT EXISTS (SELECT FROM public.deleted_users erased WHERE erased.id = records.user_id)
          AND CASE WHEN legacy THEN saved.revision IS NOT NULL
                    AND (restored.deleted_at IS NULL OR restored.revision < saved.revision)
                   ELSE saved.revision IS NOT NULL OR snapshot_state.user_id IS NOT NULL END
        ORDER BY records.user_id, records.kind, records.id
    LOOP
        INSERT INTO public.hydration_sync_state AS state (user_id, last_seq)
        VALUES (saved_row.user_id, 1)
        ON CONFLICT (user_id) DO UPDATE SET last_seq = state.last_seq + 1
        RETURNING last_seq INTO seq;

        IF saved_row.kind = 'tag' AND saved_row.replace_row THEN
            replacement := saved_row.name IS NOT NULL AND saved_row.deleted_at IS NULL;
            erased_time := coalesce(saved_row.erased_at, saved_row.deleted_at, statement_timestamp());
            INSERT INTO public.hydration_tags
                (user_id, tag_id, revision, change_seq, deleted_at, erased_at, erased_revision,
                 name, volume_ml, drink_type, default_mode, caffeine_mg, created_at, updated_at)
            VALUES (saved_row.user_id, saved_row.id, saved_row.next_revision, seq,
                CASE WHEN NOT replacement THEN coalesce(saved_row.deleted_at, erased_time) END,
                erased_time, coalesce(saved_row.erased_revision, saved_row.next_revision),
                saved_row.name, saved_row.volume_ml, saved_row.drink_type, saved_row.default_mode, saved_row.caffeine_mg,
                CASE WHEN replacement THEN statement_timestamp() END,
                CASE WHEN replacement THEN statement_timestamp() END)
            ON CONFLICT (user_id, tag_id) DO UPDATE SET
                name = excluded.name, volume_ml = excluded.volume_ml, drink_type = excluded.drink_type,
                default_mode = excluded.default_mode, caffeine_mg = excluded.caffeine_mg,
                created_at = excluded.created_at, updated_at = excluded.updated_at,
                revision = excluded.revision, deleted_at = excluded.deleted_at, change_seq = excluded.change_seq,
                erased_at = excluded.erased_at, erased_revision = excluded.erased_revision;
        ELSIF saved_row.kind = 'tag' THEN
            UPDATE public.hydration_tags SET revision = saved_row.next_revision, change_seq = seq
            WHERE (user_id, tag_id) = (saved_row.user_id, saved_row.id);
        ELSIF saved_row.replace_row THEN
            INSERT INTO public.hydration_logs (user_id, client_log_id, revision, deleted_at, change_seq, unknown_delete)
            VALUES (saved_row.user_id, saved_row.id, saved_row.next_revision,
                coalesce(saved_row.deleted_at, statement_timestamp()), seq, saved_row.unknown_delete)
            ON CONFLICT (user_id, client_log_id) DO UPDATE SET tag_id = NULL, volume_ml = NULL, drink_type = NULL,
                caffeine_mg = NULL, effective_hydration_ml = NULL, factor_version = NULL, logged_at = NULL,
                logged_at_offset_minutes = NULL, timezone = NULL, local_date = NULL, source = NULL,
                healthkit_sample_uuid = NULL, create_fingerprint = NULL, created_at = NULL, updated_at = NULL,
                revision = excluded.revision, deleted_at = excluded.deleted_at, change_seq = excluded.change_seq,
                unknown_delete = excluded.unknown_delete;
        ELSE
            UPDATE public.hydration_logs SET revision = saved_row.next_revision, change_seq = seq
            WHERE (user_id, client_log_id) = (saved_row.user_id, saved_row.id);
        END IF;
    END LOOP;
END $$;
