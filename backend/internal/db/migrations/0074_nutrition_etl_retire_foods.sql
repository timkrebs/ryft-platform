-- D318: the nutrition ETL retires Foundation foods that USDA superseded, by setting status = 'inactive' (and
-- updated_at, already granted in 0045). It needs UPDATE on that one column and nothing else.
-- RLS needs no change: etl_foods (0045) is FOR ALL TO ryft_nutrition_etl with USING and WITH CHECK
-- owner_user_id IS NULL, so the UPDATE reaches catalog rows only and never a user's private food.
-- Additive and idempotent: a column grant can be repeated. Rollback = revert the ETL code; the grant may stay.
GRANT UPDATE (status) ON nutrition.foods TO ryft_nutrition_etl;
