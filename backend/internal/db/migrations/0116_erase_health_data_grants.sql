-- The operator's erasure of an account's health data after a consent withdrawal (DELETE /v1/admin/users/{id}/health-data)
-- needs four things the api could not do until now. Additive: privileges and two row policies, nothing renamed or
-- dropped. Rollback re-pins the old images; the privileges stay unused.
SET LOCAL lock_timeout = '5s';

-- The account's workout folds go with its workouts. The api could read them and move them in a merge (0108) but not
-- delete them: the account deletion reaches them through the users foreign key, which runs as the owner. The row policy
-- workout_folds_services (0108) already covers every command for the api.
GRANT DELETE ON public.workout_folds TO ryft_api;

-- What the last sync of a device carried (counts per kind). ingest writes it; the erasure clears it.
GRANT UPDATE (last_sync_summary) ON public.devices TO ryft_api;

-- Nutrition targets and the user's own foods are accepted only under the health consent, as the meals are, so the
-- erasure removes them. The api may delete only its own account's rows (nutrition.account() is the transaction's
-- account), and of foods only the private ones; their sources, names, nutrients, portions, classifications and
-- submissions cascade as the owner.
GRANT DELETE ON nutrition.goal_revisions, nutrition.foods TO ryft_api;
CREATE POLICY owner_erase ON nutrition.goal_revisions FOR DELETE TO ryft_api
    USING (user_id = nutrition.account());
CREATE POLICY owner_erase_private_food ON nutrition.foods FOR DELETE TO ryft_api
    USING (owner_user_id = nutrition.account() AND food_type IN ('custom', 'recipe'));
