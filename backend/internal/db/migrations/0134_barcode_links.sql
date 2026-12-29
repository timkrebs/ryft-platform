-- D477: private barcodes. An account links a GTIN (in one market) to one of its own custom foods, so a later scan
-- of that code finds the food for this account only. Additive: one new table, its indexes, grants and policies.
--
-- Private by construction. A link is the account's diary data, not catalog data: nothing public reads it. The
-- public catalog (search, the barcode lookup's public matches), nutrition.barcodes, the export view
-- (nutrition.public_catalog_export, 0129), the ETL conflict refresh (nutrition.etl_refresh_barcode_conflicts, 0129)
-- and the catalog gap capture never name this table, and no role but ryft_api has a privilege on it (not the ETL
-- role, not notify, not the Supabase API roles). A private link therefore never marks a public barcode as a
-- conflict and never reaches an export.
--
-- Ownership. The composite foreign key (food_id, user_id) reuses foods' UNIQUE (id, owner_user_id) (0043): a link
-- can point only at a food the same account owns. A public food has owner_user_id NULL and can never match, nor can
-- another account's food. The insert policy adds that the food is active; RLS scopes every row to
-- nutrition.account().
--
-- Lifecycle. Unlink is a DELETE of the row (the API has no UPDATE: a changed link is a delete and an insert).
-- Deleting the food cascades through the composite key; deleting the account cascades through user_id (and
-- through the account's foods), so DELETE /v1/me needs no statement of its own.
--
-- Locks: the two foreign keys take a SHARE ROW EXCLUSIVE lock on nutrition.foods and public.users for the
-- creation only; the table is new and empty, so its indexes cost nothing (no CONCURRENTLY needed, and the migrate
-- runner's transaction would not allow it).
CREATE TABLE IF NOT EXISTS nutrition.barcode_links (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    food_id uuid NOT NULL,
    gtin text NOT NULL CHECK (gtin ~ '^[0-9]{14}$'),
    market text NOT NULL CHECK (market ~ '^[A-Z]{2}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, gtin, market, food_id),
    FOREIGN KEY (food_id, user_id) REFERENCES nutrition.foods(id, owner_user_id) ON DELETE CASCADE
);
-- The lookup (user_id, gtin) and the account cascade (user_id) are prefixes of the UNIQUE index above: no extra
-- index. The food cascade looks up food_id (with user_id), which needs its own.
CREATE INDEX IF NOT EXISTS nutrition_barcode_links_food ON nutrition.barcode_links (food_id);

ALTER TABLE nutrition.barcode_links ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.barcode_links FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON nutrition.barcode_links TO ryft_api;
DROP POLICY IF EXISTS nutrition_barcode_link_read ON nutrition.barcode_links;
CREATE POLICY nutrition_barcode_link_read ON nutrition.barcode_links FOR SELECT TO ryft_api
    USING (user_id = nutrition.account());
DROP POLICY IF EXISTS nutrition_barcode_link_insert ON nutrition.barcode_links;
CREATE POLICY nutrition_barcode_link_insert ON nutrition.barcode_links FOR INSERT TO ryft_api
    WITH CHECK (user_id = nutrition.account() AND EXISTS
        (SELECT FROM nutrition.foods f WHERE f.id = barcode_links.food_id
                                         AND f.owner_user_id = nutrition.account() AND f.status = 'active'));
DROP POLICY IF EXISTS nutrition_barcode_link_delete ON nutrition.barcode_links;
CREATE POLICY nutrition_barcode_link_delete ON nutrition.barcode_links FOR DELETE TO ryft_api
    USING (user_id = nutrition.account());
