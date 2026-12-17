-- The operator's erasure of an account's health data after a consent withdrawal (DELETE /v1/admin/users/{id}/health-data)
-- removes the account's workout folds with its workouts. The api could read them and move them in a merge (0108) but
-- not delete them: the account deletion reaches them through the users foreign key, which runs as the owner.
-- Additive: one table privilege. The row policy workout_folds_services (0108) already covers every command for the api.
-- Rollback re-pins the old images; the privilege stays unused.
SET LOCAL lock_timeout = '5s';

GRANT DELETE ON public.workout_folds TO ryft_api;
