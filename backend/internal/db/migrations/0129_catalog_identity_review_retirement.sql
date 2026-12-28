-- D474: the food catalog for Germany, data and identity. Additive only: new columns, tables, functions and a view.
-- Rollback is a revert of the code; the objects stay and are ignored by older binaries (the merge of an older ETL
-- image names none of the new columns, the API reads none of them).
--
-- 1. Provenance per source row: the source revision (food_sources.revision) and our modifications of it
--    (food_sources.modifications, a closed vocabulary in scripts/etl/transform.py MODIFICATIONS). Licence and
--    attribution already exist (0043, 0055). The ETL backfills `revision` of older rows from their dataset version
--    as it meets them.
-- 2. What a product is: its pack as sold (package_quantity in g or ml) and its variant key (fat level, sugar-free).
-- 3. The review queue: rows the ETL rejects as contradictory or with an unclear basis. Catalog data only (provider,
--    external ID, revision, reason, the label's minimal fields): no account, no user, no meal. The ETL writes it;
--    ryft_api has no privilege on it.
-- 4. Market-scoped retirement. After a complete, validated OFF run for one market, an OFF food previously in that
--    market and not accepted by the run loses the market and its barcode rows there; with no market left it becomes
--    inactive. A product the run read but rejected (contradictory data) leaves the market too, recorded as
--    `rejected`, not `not_sold`. Nothing is deleted: meal items keep their stored copies (and their food_id), custom
--    foods and other providers are out of scope by the functions' own predicates. The ETL role still has no UPDATE
--    on foods.status: SECURITY DEFINER functions own every status change and record each retirement, so a product
--    that comes back (or a rerun) restores exactly what was retired. Only a retirement's record makes a food active
--    again: a food made inactive any other way stays inactive.
-- 5. Barcode conflicts: one GTIN on several active public foods in the same market marks their barcode rows there
--    `conflict` (0043's validation_status, never set before). Nothing is merged; the API's lookup returns every
--    match and conflicted=true as before. No backfill: each written or retired GTIN is refreshed as the ETL meets it.
-- 6. The public export path: nutrition.public_catalog_export, readable by the ETL role only.
--
-- Lock reasoning (as 0055): every ADD COLUMN is metadata-only (no default or a constant one). Each CHECK is added
-- NOT VALID and validated below, in the same transaction: VALIDATE CONSTRAINT itself needs only SHARE UPDATE
-- EXCLUSIVE, but the ACCESS EXCLUSIVE lock the ALTER TABLE ... ADD took is held until commit, so the scan runs
-- under it. It is one sequential scan each of nutrition.foods and nutrition.food_sources (about 10^5 rows today,
-- well under a second), and every existing row passes: the new columns are NULL or '{}' on it. The migrate job's
-- lock_timeout bounds the wait to acquire the lock, not the time it is held. New tables are empty.

ALTER TABLE nutrition.food_sources
    ADD COLUMN IF NOT EXISTS revision text,
    ADD COLUMN IF NOT EXISTS modifications text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT nutrition_sources_revision_length CHECK (length(revision) BETWEEN 1 AND 100) NOT VALID,
    ADD CONSTRAINT nutrition_sources_modifications_shape CHECK (cardinality(modifications) <= 16
        AND array_to_string(modifications, ',') ~ '^([a-z0-9_]{1,40}(,[a-z0-9_]{1,40})*)?$') NOT VALID;

ALTER TABLE nutrition.foods
    ADD COLUMN IF NOT EXISTS package_quantity numeric(16,6),
    ADD COLUMN IF NOT EXISTS package_unit text,
    ADD COLUMN IF NOT EXISTS variant text,
    ADD CONSTRAINT nutrition_foods_package_shape CHECK ((package_quantity IS NULL) = (package_unit IS NULL)
        AND package_unit IN ('g', 'ml') AND package_quantity > 0 AND package_quantity <= 1000000) NOT VALID,
    ADD CONSTRAINT nutrition_foods_variant_format CHECK (variant ~ '^[a-z0-9_.,]+$' AND length(variant) <= 120) NOT VALID;

ALTER TABLE nutrition.food_sources VALIDATE CONSTRAINT nutrition_sources_revision_length;
ALTER TABLE nutrition.food_sources VALIDATE CONSTRAINT nutrition_sources_modifications_shape;
ALTER TABLE nutrition.foods VALIDATE CONSTRAINT nutrition_foods_package_shape;
ALTER TABLE nutrition.foods VALIDATE CONSTRAINT nutrition_foods_variant_format;

GRANT UPDATE (package_quantity, package_unit, variant) ON nutrition.foods TO ryft_nutrition_etl;
GRANT UPDATE (revision, modifications) ON nutrition.food_sources TO ryft_nutrition_etl;

-- 3. The review queue. One row per (provider, external ID, reason): a later revision with the same reason updates it
-- (revision, fields, run, last_seen_at), so the queue does not grow with every release; last_seen_at shows whether
-- the reason still holds.
CREATE TABLE IF NOT EXISTS nutrition.import_review (
    provider text NOT NULL CHECK (provider IN ('off', 'usda', 'bls')),
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 200),
    reason text NOT NULL CHECK (reason ~ '^[a-z0-9_]{1,64}$'),
    revision text NOT NULL CHECK (length(revision) BETWEEN 1 AND 100),
    fields jsonb NOT NULL CHECK (jsonb_typeof(fields) = 'object' AND pg_column_size(fields) <= 8192),
    run_id uuid NOT NULL,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, external_id, reason)
);
CREATE INDEX IF NOT EXISTS nutrition_import_review_reason ON nutrition.import_review (provider, reason, last_seen_at DESC);
ALTER TABLE nutrition.import_review ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.import_review FROM PUBLIC;
GRANT SELECT, INSERT ON nutrition.import_review TO ryft_nutrition_etl;
GRANT UPDATE (revision, fields, run_id, last_seen_at) ON nutrition.import_review TO ryft_nutrition_etl;
DROP POLICY IF EXISTS etl_review ON nutrition.import_review;
CREATE POLICY etl_review ON nutrition.import_review FOR ALL TO ryft_nutrition_etl USING (true) WITH CHECK (true);

-- 4. The rows a complete market run read (one transaction per batch writes them through etl_mark_seen, accepted, and
-- etl_mark_rejected, read but rejected), and what a retirement removed and why (so a product that comes back gets
-- exactly that back). `inactivated` is true while that retirement is the reason the food is inactive; it is the
-- only thing that lets a restore make a food active again. No role has a privilege on either table: only the
-- SECURITY DEFINER functions below read and write them.
CREATE TABLE IF NOT EXISTS nutrition.etl_seen (
    run_id uuid NOT NULL,
    source_id uuid NOT NULL REFERENCES nutrition.food_sources(id) ON DELETE CASCADE,
    rejected boolean NOT NULL DEFAULT false,
    seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, source_id)
);
CREATE INDEX IF NOT EXISTS nutrition_etl_seen_at ON nutrition.etl_seen (seen_at);
CREATE TABLE IF NOT EXISTS nutrition.market_retirements (
    source_id uuid NOT NULL REFERENCES nutrition.food_sources(id) ON DELETE CASCADE,
    market text NOT NULL CHECK (market ~ '^[A-Z]{2}$'),
    food_id uuid NOT NULL,
    barcodes jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(barcodes) = 'array'),
    reason text NOT NULL CHECK (reason IN ('not_sold', 'rejected')),
    inactivated boolean NOT NULL,
    run_id uuid NOT NULL,
    retired_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (source_id, market)
);
ALTER TABLE nutrition.etl_seen ENABLE ROW LEVEL SECURITY;
ALTER TABLE nutrition.market_retirements ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.etl_seen, nutrition.market_retirements FROM PUBLIC;

-- Facts about every source of a food, whatever the caller's row-level security shows: the ETL role sees only
-- OFF, USDA and BLS sources (0055), so its own NOT EXISTS over food_sources cannot see a user or operator source.
-- A food is OFF-only when it has an OFF source and no other; exportable when every source has a redistributable
-- provider and licence.
CREATE OR REPLACE FUNCTION nutrition.etl_food_off_only(p_food uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = p_food AND s.provider = 'off')
       AND NOT EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = p_food AND s.provider <> 'off')
$$;

CREATE OR REPLACE FUNCTION nutrition.etl_food_exportable(p_food uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT NOT EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = p_food
                       AND (s.provider NOT IN ('off', 'usda', 'bls')
                            OR s.license_identifier NOT IN ('ODbL-1.0', 'CC0-1.0', 'CC-BY-4.0')))
$$;

-- 5. One GTIN on two or more active public foods in one market: every public barcode row of it in that market is
-- `conflict`, otherwise `valid`. The same GTIN on one product in DE and another in AT is no conflict. Private
-- (custom) foods neither count nor change: a user's own barcode never flags the public catalog.
CREATE OR REPLACE FUNCTION nutrition.etl_refresh_barcode_conflicts(p_gtins text[]) RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_changed integer;
BEGIN
    WITH counts AS (
        SELECT b.gtin, b.market, count(DISTINCT b.food_id) FILTER (WHERE f.status = 'active') AS foods
        FROM nutrition.barcodes b JOIN nutrition.foods f ON f.id = b.food_id
        WHERE b.gtin = ANY(coalesce(p_gtins, '{}')) AND f.owner_user_id IS NULL
        GROUP BY b.gtin, b.market
    )
    UPDATE nutrition.barcodes b
    SET validation_status = CASE WHEN c.foods > 1 THEN 'conflict' ELSE 'valid' END
    FROM counts c, nutrition.foods f
    WHERE b.gtin = c.gtin AND b.market = c.market AND f.id = b.food_id AND f.owner_user_id IS NULL
      AND b.validation_status <> CASE WHEN c.foods > 1 THEN 'conflict' ELSE 'valid' END;
    GET DIAGNOSTICS v_changed = ROW_COUNT;
    RETURN v_changed;
END
$$;

-- Accepted OFF rows of one batch, in one market. With a run (a complete market run) they are recorded as seen
-- (accepted wins over an earlier `rejected` of the same row). Always: a row an earlier run retired from this market
-- gets the market and its barcode rows there back. Its food becomes active again only when it is inactive, now has
-- a market, is OFF-only, and a retirement (of any market) made it inactive; a food made inactive any other way
-- stays inactive. Returns the rows restored.
CREATE OR REPLACE FUNCTION nutrition.etl_mark_seen(p_run uuid, p_provider text, p_market text, p_external_ids text[])
    RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_sources uuid[];
    v_foods uuid[];
    v_gtins text[];
BEGIN
    IF p_provider IS DISTINCT FROM 'off' THEN
        RAISE EXCEPTION 'market scope is for OFF rows only, not %', p_provider USING ERRCODE = '22023';
    END IF;
    IF p_market IS NULL OR p_market !~ '^[A-Z]{2}$' THEN
        RAISE EXCEPTION 'market must be two capital letters' USING ERRCODE = '22023';
    END IF;
    IF p_run IS NOT NULL THEN
        INSERT INTO nutrition.etl_seen (run_id, source_id, rejected)
        SELECT p_run, s.id, false
        FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
        WHERE s.provider = p_provider AND s.external_id = ANY(coalesce(p_external_ids, '{}'))
          AND f.owner_user_id IS NULL
        ON CONFLICT (run_id, source_id) DO UPDATE SET rejected = false;
    END IF;
    v_sources := ARRAY(
        SELECT r.source_id
        FROM nutrition.market_retirements r JOIN nutrition.food_sources s ON s.id = r.source_id
        WHERE r.market = p_market AND s.provider = p_provider
          AND s.external_id = ANY(coalesce(p_external_ids, '{}')));
    IF cardinality(v_sources) = 0 THEN
        RETURN 0;
    END IF;
    v_foods := ARRAY(
        SELECT DISTINCT s.food_id
        FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
        WHERE s.id = ANY(v_sources) AND f.owner_user_id IS NULL);
    UPDATE nutrition.foods f
    SET markets = ARRAY(SELECT DISTINCT m FROM unnest(f.markets || p_market) m ORDER BY m), updated_at = now()
    WHERE f.id = ANY(v_foods);
    UPDATE nutrition.foods f
    SET status = 'active', updated_at = now()
    WHERE f.id = ANY(v_foods) AND f.status = 'inactive' AND cardinality(f.markets) > 0
      AND nutrition.etl_food_off_only(f.id)
      AND EXISTS (SELECT FROM nutrition.market_retirements r JOIN nutrition.food_sources s ON s.id = r.source_id
                  WHERE s.food_id = f.id AND r.inactivated);
    -- An active food has no retirement that is the reason it is inactive: a later restore of another market must
    -- not undo a deactivation made after today.
    UPDATE nutrition.market_retirements r
    SET inactivated = false
    FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
    WHERE s.id = r.source_id AND f.id = ANY(v_foods) AND f.status = 'active' AND r.inactivated;
    INSERT INTO nutrition.barcodes (food_id, source_id, original_barcode, gtin, market)
    SELECT s.food_id, s.id, b.original, b.gtin, p_market
    FROM nutrition.market_retirements r JOIN nutrition.food_sources s ON s.id = r.source_id
    CROSS JOIN LATERAL jsonb_to_recordset(r.barcodes) b(original text, gtin text)
    WHERE r.source_id = ANY(v_sources) AND r.market = p_market
    ON CONFLICT DO NOTHING;
    v_gtins := ARRAY(
        SELECT DISTINCT b.gtin
        FROM nutrition.market_retirements r CROSS JOIN LATERAL jsonb_to_recordset(r.barcodes) b(original text, gtin text)
        WHERE r.source_id = ANY(v_sources) AND r.market = p_market);
    DELETE FROM nutrition.market_retirements WHERE source_id = ANY(v_sources) AND market = p_market;
    PERFORM nutrition.etl_refresh_barcode_conflicts(v_gtins);
    RETURN cardinality(v_sources);
END
$$;

-- OFF rows of one batch that a complete market run read but rejected (a contradictory label, a missing macro). They
-- are recorded so the retirement after the run tells them apart from products no longer sold: they still leave the
-- market (contradictory data never stays in the catalog), with the reason `rejected`. Nothing is restored. An
-- accepted record of the same row in the same run wins. Returns the rows recorded.
CREATE OR REPLACE FUNCTION nutrition.etl_mark_rejected(p_run uuid, p_provider text, p_market text, p_external_ids text[])
    RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_recorded integer;
BEGIN
    IF p_provider IS DISTINCT FROM 'off' THEN
        RAISE EXCEPTION 'market scope is for OFF rows only, not %', p_provider USING ERRCODE = '22023';
    END IF;
    IF p_market IS NULL OR p_market !~ '^[A-Z]{2}$' THEN
        RAISE EXCEPTION 'market must be two capital letters' USING ERRCODE = '22023';
    END IF;
    IF p_run IS NULL THEN
        RAISE EXCEPTION 'a run is required' USING ERRCODE = '22023';
    END IF;
    INSERT INTO nutrition.etl_seen (run_id, source_id, rejected)
    SELECT p_run, s.id, true
    FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
    WHERE s.provider = p_provider AND s.external_id = ANY(coalesce(p_external_ids, '{}'))
      AND f.owner_user_id IS NULL
    ON CONFLICT (run_id, source_id) DO NOTHING;
    GET DIAGNOSTICS v_recorded = ROW_COUNT;
    RETURN v_recorded;
END
$$;

-- After a complete, validated OFF run for one market. In scope: public, active foods in the market whose every
-- source is an OFF source (a food that also has a BLS, USDA, user or operator source is never touched). Out of the
-- scope's foods, those none of whose sources the run accepted lose the market and their barcode rows there; with no
-- market left a food becomes inactive. Each is recorded as `rejected` (the run read it but rejected it) or
-- `not_sold` (the run did not read it). Refused, with nothing changed, when the run accepted nothing or when more
-- than p_max_share of the scope would go, rejected and not sold together: a broken or truncated source must not
-- empty the market. p_max_share is capped at 0.5 here, whatever the caller asks. The run's seen rows (and any older
-- than seven days, from a run that never finished) are cleared.
CREATE OR REPLACE FUNCTION nutrition.etl_retire_unseen(p_run uuid, p_provider text, p_market text,
                                                       p_max_share double precision)
    RETURNS TABLE (active_foods integer, unseen_foods integer, rejected_foods integer, not_sold_foods integer,
                   markets_removed integer, barcodes_removed integer, foods_inactivated integer)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_seen integer;
    v_active integer;
    v_foods uuid[];
    v_rejected uuid[];
    v_gtins text[];
    v_markets integer;
    v_barcodes integer;
    v_inactive integer;
BEGIN
    IF p_provider IS DISTINCT FROM 'off' THEN
        RAISE EXCEPTION 'only OFF foods are retired by market, not %', p_provider USING ERRCODE = '22023';
    END IF;
    IF p_market IS NULL OR p_market !~ '^[A-Z]{2}$' THEN
        RAISE EXCEPTION 'market must be two capital letters' USING ERRCODE = '22023';
    END IF;
    IF p_run IS NULL OR p_max_share IS NULL OR NOT (p_max_share BETWEEN 0 AND 0.5) THEN
        RAISE EXCEPTION 'a run and a share from 0 to 0.5 are required' USING ERRCODE = '22023';
    END IF;
    SELECT count(*) INTO v_seen FROM nutrition.etl_seen WHERE run_id = p_run AND NOT rejected;
    IF v_seen = 0 THEN
        RAISE EXCEPTION 'run % accepted no row: nothing is retired', p_run USING ERRCODE = '22023';
    END IF;
    SELECT count(*) INTO v_active
    FROM nutrition.foods f
    WHERE f.owner_user_id IS NULL AND f.status = 'active' AND p_market = ANY(f.markets)
      AND EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = f.id AND s.provider = p_provider)
      AND NOT EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = f.id AND s.provider <> p_provider);
    v_foods := ARRAY(
        SELECT f.id
        FROM nutrition.foods f
        WHERE f.owner_user_id IS NULL AND f.status = 'active' AND p_market = ANY(f.markets)
          AND EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = f.id AND s.provider = p_provider)
          AND NOT EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id = f.id AND s.provider <> p_provider)
          AND NOT EXISTS (SELECT FROM nutrition.food_sources s JOIN nutrition.etl_seen x ON x.source_id = s.id
                          WHERE s.food_id = f.id AND x.run_id = p_run AND NOT x.rejected));
    v_rejected := ARRAY(
        SELECT DISTINCT s.food_id
        FROM nutrition.food_sources s JOIN nutrition.etl_seen x ON x.source_id = s.id
        WHERE s.food_id = ANY(v_foods) AND x.run_id = p_run AND x.rejected);
    IF cardinality(v_foods) > p_max_share * v_active THEN
        RAISE EXCEPTION 'retiring % of % active % foods in % (% rejected by this run, % not sold) is over the share of %; nothing is retired',
            cardinality(v_foods), v_active, p_provider, p_market, cardinality(v_rejected),
            cardinality(v_foods) - cardinality(v_rejected), p_max_share USING ERRCODE = '22023';
    END IF;
    INSERT INTO nutrition.market_retirements (source_id, market, food_id, barcodes, reason, inactivated, run_id)
    SELECT s.id, p_market, s.food_id,
           coalesce((SELECT jsonb_agg(jsonb_build_object('original', b.original_barcode, 'gtin', b.gtin)
                                      ORDER BY b.original_barcode)
                     FROM nutrition.barcodes b
                     WHERE b.source_id = s.id AND b.food_id = s.food_id AND b.market = p_market), '[]'),
           CASE WHEN s.food_id = ANY(v_rejected) THEN 'rejected' ELSE 'not_sold' END,
           cardinality(array_remove(f.markets, p_market)) = 0, p_run
    FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
    WHERE s.food_id = ANY(v_foods)
    ON CONFLICT (source_id, market) DO UPDATE SET food_id = excluded.food_id, barcodes = excluded.barcodes,
        reason = excluded.reason, inactivated = excluded.inactivated, run_id = excluded.run_id, retired_at = now();
    WITH gone AS (
        DELETE FROM nutrition.barcodes b WHERE b.food_id = ANY(v_foods) AND b.market = p_market RETURNING b.gtin
    )
    SELECT count(*), ARRAY(SELECT DISTINCT g.gtin FROM gone g) INTO v_barcodes, v_gtins FROM gone;
    UPDATE nutrition.foods SET markets = array_remove(markets, p_market), updated_at = now() WHERE id = ANY(v_foods);
    GET DIAGNOSTICS v_markets = ROW_COUNT;
    UPDATE nutrition.foods SET status = 'inactive', updated_at = now()
    WHERE id = ANY(v_foods) AND cardinality(markets) = 0;
    GET DIAGNOSTICS v_inactive = ROW_COUNT;
    PERFORM nutrition.etl_refresh_barcode_conflicts(v_gtins);
    DELETE FROM nutrition.etl_seen WHERE run_id = p_run OR seen_at < now() - interval '7 days';
    RETURN QUERY SELECT v_active, cardinality(v_foods), cardinality(v_rejected),
                        cardinality(v_foods) - cardinality(v_rejected), v_markets, v_barcodes, v_inactive;
END
$$;

REVOKE ALL ON FUNCTION nutrition.etl_food_off_only(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_food_exportable(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_refresh_barcode_conflicts(text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_mark_seen(uuid, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_mark_rejected(uuid, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_retire_unseen(uuid, text, text, double precision) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.etl_food_off_only(uuid) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_food_exportable(uuid) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_refresh_barcode_conflicts(text[]) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_mark_seen(uuid, text, text, text[]) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_mark_rejected(uuid, text, text, text[]) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_retire_unseen(uuid, text, text, double precision) TO ryft_nutrition_etl;

-- 6. The public export path: one row per public food and source, with names, nutrients, GTINs and the provenance.
-- Out by construction: private and recipe foods (owner_user_id, food_type), user and operator sources (provider),
-- inactive foods, rows without an attribution, sources without a redistribution licence (only ODbL-1.0, CC0-1.0 and
-- CC-BY-4.0 pass), any food that also has a source which is not exportable (its food-level fields are not only the
-- exported source's), and every table the view does not name (submissions, meals, favorites, accounts, the review
-- queue). It runs with the caller's rights (security_invoker): the ETL role's own row-level security applies to
-- every table it reads (public foods, OFF/USDA/BLS sources and their children), and security_barrier keeps a
-- caller's predicate from running before the view's. etl_food_exportable sees every source, also those that
-- row-level security hides from the ETL role. Only the ETL role may read it. An OFF export is under ODbL
-- (share-alike, attribution) and a BLS one needs the citation: both are in the rows.
CREATE OR REPLACE VIEW nutrition.public_catalog_export WITH (security_invoker = true, security_barrier = true) AS
SELECT f.id AS food_id, s.id AS source_id, f.canonical_name, f.brand, f.food_type, f.food_form, f.markets,
       f.package_quantity, f.package_unit, f.variant, f.density_g_ml,
       s.provider, s.external_id, s.dataset_version, s.revision, s.license_identifier, s.attribution,
       s.modifications, s.source_url, s.source_updated_at, s.imported_at,
       (SELECT jsonb_agg(jsonb_build_object('language', n.language, 'label', n.label, 'alias', n.alias)
                         ORDER BY n.language, n.label)
        FROM nutrition.food_names n WHERE n.food_id = f.id AND n.source_id = s.id) AS names,
       (SELECT jsonb_agg(jsonb_build_object('code', v.code, 'amount', v.amount, 'reference_amount', v.reference_amount,
                                            'reference_unit', v.reference_unit, 'method', v.method)
                         ORDER BY v.code, v.reference_unit, v.reference_amount)
        FROM nutrition.nutrient_values v WHERE v.food_id = f.id AND v.source_id = s.id) AS nutrients,
       ARRAY(SELECT DISTINCT b.gtin FROM nutrition.barcodes b
             WHERE b.food_id = f.id AND b.source_id = s.id ORDER BY b.gtin) AS gtins
FROM nutrition.foods f JOIN nutrition.food_sources s ON s.food_id = f.id
WHERE f.owner_user_id IS NULL AND f.food_type IN ('generic', 'branded') AND f.status = 'active'
  AND s.provider IN ('off', 'usda', 'bls')
  AND s.license_identifier IN ('ODbL-1.0', 'CC0-1.0', 'CC-BY-4.0')
  AND s.attribution IS NOT NULL
  AND nutrition.etl_food_exportable(f.id);
REVOKE ALL ON nutrition.public_catalog_export FROM PUBLIC;
GRANT SELECT ON nutrition.public_catalog_export TO ryft_nutrition_etl;
