-- D474 (RB5): the catalog-only dump taken just before a market's FIRST promotion, its way back of last resort
-- (docs/OPERATIONS.md -> GCP -> Nutrition catalog: import, release, rollback -> The first release).
--
-- Public catalog rows only, one CSV per table, from one consistent snapshot (REPEATABLE READ, READ ONLY): nothing is
-- written. Custom and recipe foods share nutrition.foods (owner_user_id), so every table is filtered to the rows of
-- public foods (owner_user_id IS NULL) and of their non-user sources; a whole-table pg_dump would carry users' private
-- foods and is not used. Never dumped: nutrition.meals, meal_items, food_favorites, meal_requests (photo
-- recognition), submissions, the wearable and goal tables, or any custom food's rows.
--
-- Run from an empty directory (the CSVs are written to the current one), as the ETL login:
--   psql "$DSN" -X -v ON_ERROR_STOP=1 -f <repo>/scripts/etl/catalog_dump.sql
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;

\copy (SELECT f.* FROM nutrition.foods f WHERE f.owner_user_id IS NULL ORDER BY f.id) TO 'foods.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT s.* FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user' ORDER BY s.id) TO 'food_sources.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.food_names x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user') TO 'food_names.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.nutrient_values x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user') TO 'nutrient_values.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.portions x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user' ORDER BY x.id) TO 'portions.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.barcodes x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user') TO 'barcodes.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.classifications x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user') TO 'classifications.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.market_retirements x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user') TO 'market_retirements.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT x.* FROM nutrition.etl_seen x JOIN nutrition.food_sources s ON s.id = x.source_id JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user') TO 'etl_seen.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT * FROM nutrition.import_review) TO 'import_review.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT * FROM nutrition.catalog_releases ORDER BY created_at) TO 'catalog_releases.csv' WITH (FORMAT csv, HEADER)
\copy (SELECT * FROM nutrition.nutrients ORDER BY code) TO 'nutrients.csv' WITH (FORMAT csv, HEADER)
-- The counts the restore and the comparison check against (one row per table).
\copy (SELECT 'foods' AS t, count(*) FROM nutrition.foods WHERE owner_user_id IS NULL UNION ALL SELECT 'food_sources', count(*) FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id WHERE f.owner_user_id IS NULL AND s.provider <> 'user' UNION ALL SELECT 'snapshot_at', extract(epoch FROM now())::bigint) TO 'counts.csv' WITH (FORMAT csv, HEADER)

COMMIT;
