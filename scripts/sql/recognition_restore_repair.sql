-- D411: run as the migration owner in the transaction that loads the
-- temporary snapshot, after reimporting deleted_users and with writes closed.
DO $$
DECLARE
    no_snapshot boolean := NOT EXISTS (SELECT 1 FROM pg_temp.recognition_restore_snapshot);
    account record;
BEGIN
    FOR account IN
        SELECT u.id, s.recognition_memory_enabled, s.recognition_memory_revision
        FROM public.users u LEFT JOIN pg_temp.recognition_restore_snapshot s USING (id)
        WHERE no_snapshot OR (
            s.id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM public.deleted_users d WHERE d.id = u.id)
            AND (s.recognition_memory_revision > u.recognition_memory_revision
                OR s.recognition_memory_enabled IS DISTINCT FROM u.recognition_memory_enabled)
        )
        ORDER BY u.id
    LOOP
        IF NOT no_snapshot THEN
            UPDATE public.users SET
                recognition_memory_enabled = account.recognition_memory_enabled,
                recognition_memory_revision = greatest(recognition_memory_revision, account.recognition_memory_revision)
            WHERE id = account.id;
        END IF;
        -- The eraser advances the revision and removes memory and open contributions.
        PERFORM public.erase_meal_photo_memory(account.id);
    END LOOP;
END;
$$;
