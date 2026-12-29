-- D476: the Recent food list (GET /v1/nutrition/food-lists/recent) reads the account's
-- items saved in the last 90 days, newest first, with their food and meal. This index
-- covers that window as an index-only range per account; nutrition_items_food_recent
-- (0058, user_id then food_id) serves the per-food last-used lookup instead.
-- The migrator runs each file in a transaction, so CREATE INDEX CONCURRENTLY is not
-- available (see 0058): plain CREATE INDEX holds a SHARE lock on meal_items for the
-- build (blocks diary writes, not reads). The lock timeout (2 s like 0126/0127, under
-- the migrator's 5 s, D116) fails the migration instead of queueing diary writes behind
-- a long-running transaction; nothing is left behind and the next run applies it.
-- No data change, no grant: ryft_api already reads meal_items (0043) and an index needs
-- none. Rollback: revert the code; the index may stay or go with DROP INDEX.
SET LOCAL lock_timeout = '2s';
CREATE INDEX IF NOT EXISTS nutrition_items_user_recent
    ON nutrition.meal_items(user_id, created_at DESC) INCLUDE (food_id, meal_id)
    WHERE food_id IS NOT NULL;
