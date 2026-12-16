-- D435: notify reads the fold chain, so a copy that replaced an announced workout is not announced again.
-- Additive: one column grant and one read policy. Rollback re-pins the old images; the grant stays unused.
SET LOCAL lock_timeout = '5s';

GRANT SELECT (user_id, id, kept_id) ON public.workout_folds TO ryft_notify;
CREATE POLICY workout_folds_notify ON public.workout_folds FOR SELECT TO ryft_notify USING (true);
