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
--    again: a food made inactive any other way stays inactive. Only a run of the market restores it: the merge of
--    any other run (another market, or none) leaves a retired market out of the food and its barcode rows.
-- 5. Barcode conflicts: one GTIN on several active public foods in the same market marks their barcode rows there
--    `conflict` (0043's validation_status, never set before). Nothing is merged; the API's lookup returns every
--    match and conflicted=true as before. No backfill: each written or retired GTIN is refreshed as the ETL meets it.
-- 6. The public export path: nutrition.public_catalog_export, readable by the ETL role only.
-- 7. The change history: nutrition.food_changes, one row per updated source and dataset version (the parts that
--    changed from a closed vocabulary, old and new pack size, variant and kcal), written by the merge. Catalog data
--    only, ETL role only.
-- 8. The review process: nutrition.review_decisions (accept, reject or hold per kind and product, a note, when it
--    was decided and released; no account, no user, no operator identity), written only through
--    nutrition.etl_review_decide, applied only through nutrition.etl_review_release (one transaction, the import
--    lock). A released reject takes an ETL-only public food out (inactive) and keeps it out; accept and hold change
--    no catalog row.
-- 9. Verified only without an open issue: a food (or a nutrient value) can be set `verified` only while it has no
--    barcode row in `conflict`, no review row without a released decision for its revision, and no held or
--    unreleased decision (a trigger refuses it); a conflict or review that opens later sets it back to
--    `source_reported` (triggers on barcodes and import_review, and the decide function).
--
-- Lock reasoning (as 0055): every ADD COLUMN is metadata-only (no default or a constant one). Each CHECK is added
-- NOT VALID and validated below, in the same transaction: VALIDATE CONSTRAINT itself needs only SHARE UPDATE
-- EXCLUSIVE, but the ACCESS EXCLUSIVE lock the ALTER TABLE ... ADD took is held until commit, so the scan runs
-- under it. It is one sequential scan each of nutrition.foods and nutrition.food_sources (about 10^5 rows today,
-- well under a second), and every existing row passes: the new columns are NULL or '{}' on it. The migrate job's
-- lock_timeout bounds the wait to acquire the lock, not the time it is held. New tables are empty. The triggers of
-- 9 take a SHARE ROW EXCLUSIVE lock on foods, nutrient_values, barcodes and import_review for the catalog update
-- only; each fires only on a `verified` value or a `conflict` barcode (WHEN clauses), so an import's rows pay nothing.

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

-- The markets a source was retired from and has not got back, sorted. An update keeps a food's stored markets and
-- barcode rows; a run without a market adds the tagged ones except these, and a market run adds only its own (its
-- etl_mark_seen restores that one right after), so no other run writes back a market a market's run took away. The
-- comparison reads it for the same `markets` part. The ETL role has no privilege on market_retirements itself.
CREATE OR REPLACE FUNCTION nutrition.etl_retired_markets(p_source uuid) RETURNS text[]
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT ARRAY(SELECT r.market FROM nutrition.market_retirements r WHERE r.source_id = p_source ORDER BY r.market)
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
    -- A released `reject` review decision (section 8) keeps a food out: a returning product never undoes it.
    UPDATE nutrition.foods f
    SET status = 'active', updated_at = now()
    WHERE f.id = ANY(v_foods) AND f.status = 'inactive' AND cardinality(f.markets) > 0
      AND nutrition.etl_food_off_only(f.id)
      AND EXISTS (SELECT FROM nutrition.market_retirements r JOIN nutrition.food_sources s ON s.id = r.source_id
                  WHERE s.food_id = f.id AND r.inactivated)
      AND NOT EXISTS (SELECT FROM nutrition.review_decisions d JOIN nutrition.food_sources s
                          ON s.provider = d.provider AND s.external_id = d.external_id
                      WHERE s.food_id = f.id AND d.decision = 'reject' AND d.released_at IS NOT NULL);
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
REVOKE ALL ON FUNCTION nutrition.etl_retired_markets(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_refresh_barcode_conflicts(text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_mark_seen(uuid, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_mark_rejected(uuid, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_retire_unseen(uuid, text, text, double precision) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.etl_food_off_only(uuid) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_food_exportable(uuid) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_retired_markets(uuid) TO ryft_nutrition_etl;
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

-- 7. The change history. The merge writes one row per updated source and dataset version (an update always brings
-- a new dataset version: the same version with other content is a `conflict` and writes nothing), so a rerun adds
-- nothing. `parts` is the closed vocabulary of scripts/etl/comparison.PARTS (`formulation` is reserved: no source
-- projects ingredients). Old and new values are kept for the pack size, the variant and kcal per 100 only, and only
-- when that part changed. Catalog data only: no account, no meal, no user.
CREATE TABLE IF NOT EXISTS nutrition.food_changes (
    source_id uuid NOT NULL REFERENCES nutrition.food_sources(id) ON DELETE CASCADE,
    dataset_version text NOT NULL CHECK (length(dataset_version) BETWEEN 1 AND 100),
    food_id uuid NOT NULL,
    provider text NOT NULL CHECK (provider IN ('off', 'usda', 'bls')),
    market text CHECK (market ~ '^[A-Z]{2}$'),
    from_revision text CHECK (length(from_revision) BETWEEN 1 AND 100),
    to_revision text NOT NULL CHECK (length(to_revision) BETWEEN 1 AND 100),
    parts text[] NOT NULL CHECK (cardinality(parts) BETWEEN 1 AND 9 AND parts <@ ARRAY['nutrients', 'formulation',
        'pack_size', 'variant', 'form', 'name', 'brand', 'markets', 'other']::text[]),
    old_package_quantity numeric(16,6),
    old_package_unit text CHECK (old_package_unit IN ('g', 'ml')),
    new_package_quantity numeric(16,6),
    new_package_unit text CHECK (new_package_unit IN ('g', 'ml')),
    old_variant text CHECK (length(old_variant) <= 120),
    new_variant text CHECK (length(new_variant) <= 120),
    old_kcal numeric(20,9),
    new_kcal numeric(20,9),
    changed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (source_id, dataset_version)
);
CREATE INDEX IF NOT EXISTS nutrition_food_changes_food ON nutrition.food_changes (food_id, changed_at DESC);
ALTER TABLE nutrition.food_changes ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.food_changes FROM PUBLIC;
GRANT SELECT, INSERT ON nutrition.food_changes TO ryft_nutrition_etl;
DROP POLICY IF EXISTS etl_food_changes ON nutrition.food_changes;
CREATE POLICY etl_food_changes ON nutrition.food_changes FOR ALL TO ryft_nutrition_etl USING (true) WITH CHECK (true);

-- 8. The review process (scripts/etl/review.py). One decision per (kind, provider, external ID): accept, reject or
-- hold, a free-text note (1 to 500 characters; no personal data: the CLI says so and an `@` is refused), the
-- revision it was made for (the review row's, else the source row's) and when it was decided and released. No
-- account, user or operator identity is stored. The ETL role reads it; only the two functions below write it.
-- A new decision on the same item replaces the old one and is unreleased again.
CREATE TABLE IF NOT EXISTS nutrition.review_decisions (
    kind text NOT NULL CHECK (kind IN ('contradictory', 'gtin_conflict', 'implausible_kcal', 'reference_amount',
                                       'changed_product', 'outdated', 'missing_variant', 'duplicate')),
    provider text NOT NULL CHECK (provider IN ('off', 'usda', 'bls')),
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 200),
    revision text CHECK (length(revision) BETWEEN 1 AND 100),
    decision text NOT NULL CHECK (decision IN ('accept', 'reject', 'hold')),
    note text NOT NULL CHECK (length(btrim(note)) BETWEEN 1 AND 500 AND note !~ '@'),
    decided_at timestamptz NOT NULL DEFAULT now(),
    released_at timestamptz,
    effect text CHECK (effect IN ('kept', 'inactivated', 'kept_out', 'change_accepted')),
    CHECK ((released_at IS NULL) = (effect IS NULL)),
    CHECK (decision <> 'hold' OR released_at IS NULL),
    PRIMARY KEY (kind, provider, external_id)
);
CREATE INDEX IF NOT EXISTS nutrition_review_decisions_item ON nutrition.review_decisions (provider, external_id);
ALTER TABLE nutrition.review_decisions ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.review_decisions FROM PUBLIC;
GRANT SELECT ON nutrition.review_decisions TO ryft_nutrition_etl;
DROP POLICY IF EXISTS etl_review_decisions ON nutrition.review_decisions;
CREATE POLICY etl_review_decisions ON nutrition.review_decisions FOR SELECT TO ryft_nutrition_etl USING (true);

-- The kind of a review row's reason (scripts/etl/review.py REASON_KINDS is the same table).
CREATE OR REPLACE FUNCTION nutrition.etl_review_kind(p_reason text) RETURNS text
    LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp
AS $$
    SELECT CASE p_reason
        WHEN 'energy_exceeds_950_kcal' THEN 'implausible_kcal'
        WHEN 'unverified_100g_basis' THEN 'reference_amount'
        WHEN 'change_needs_review' THEN 'changed_product'
        ELSE 'contradictory' END
$$;

-- 9. An open issue of a food: a barcode row in `conflict`, a review row on one of its sources without a released
-- accept or reject for that row's revision, or a held or unreleased decision on one of its sources. It sees every
-- row whatever the caller (SECURITY DEFINER): the API role has no privilege on the review tables.
CREATE OR REPLACE FUNCTION nutrition.food_open_issues(p_food uuid) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT EXISTS (SELECT FROM nutrition.barcodes b WHERE b.food_id = p_food AND b.validation_status = 'conflict')
        OR EXISTS (SELECT FROM nutrition.food_sources s
                   JOIN nutrition.import_review r ON r.provider = s.provider AND r.external_id = s.external_id
                   WHERE s.food_id = p_food
                     AND NOT EXISTS (SELECT FROM nutrition.review_decisions d
                                     WHERE d.kind = nutrition.etl_review_kind(r.reason) AND d.provider = r.provider
                                       AND d.external_id = r.external_id AND d.decision IN ('accept', 'reject')
                                       AND d.released_at IS NOT NULL AND d.revision IS NOT DISTINCT FROM r.revision))
        OR EXISTS (SELECT FROM nutrition.food_sources s
                   JOIN nutrition.review_decisions d ON d.provider = s.provider AND d.external_id = s.external_id
                   WHERE s.food_id = p_food AND (d.decision = 'hold' OR d.released_at IS NULL))
$$;

-- Back to `source_reported` (food and nutrient values) for every listed food that is `verified` and has an open
-- issue. Returns the foods changed.
CREATE OR REPLACE FUNCTION nutrition.etl_demote_unresolved(p_foods uuid[]) RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_changed integer;
BEGIN
    UPDATE nutrition.foods f SET quality = 'source_reported', updated_at = now()
    WHERE f.id = ANY(coalesce(p_foods, '{}')) AND f.quality = 'verified' AND nutrition.food_open_issues(f.id);
    GET DIAGNOSTICS v_changed = ROW_COUNT;
    UPDATE nutrition.nutrient_values v SET quality = 'source_reported'
    WHERE v.food_id = ANY(coalesce(p_foods, '{}')) AND v.quality = 'verified' AND nutrition.food_open_issues(v.food_id);
    RETURN v_changed;
END
$$;

-- Refuses `verified` on a food (or a nutrient value of a food) with an open issue, whoever writes it.
CREATE OR REPLACE FUNCTION nutrition.refuse_unresolved_verified() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_food uuid;
BEGIN
    IF TG_TABLE_NAME = 'foods' THEN
        v_food := NEW.id;
    ELSE
        v_food := NEW.food_id;
    END IF;
    IF nutrition.food_open_issues(v_food) THEN
        RAISE EXCEPTION 'food % has an open barcode conflict or review: it cannot be verified', v_food
            USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END
$$;

-- A conflict or a review row that opens after a food was verified sets it back.
CREATE OR REPLACE FUNCTION nutrition.demote_on_open_issue() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_TABLE_NAME = 'barcodes' THEN
        PERFORM nutrition.etl_demote_unresolved(ARRAY[NEW.food_id]);
    ELSE
        PERFORM nutrition.etl_demote_unresolved(ARRAY(
            SELECT s.food_id FROM nutrition.food_sources s
            WHERE s.provider = NEW.provider AND s.external_id = NEW.external_id));
    END IF;
    RETURN NULL;
END
$$;

DROP TRIGGER IF EXISTS nutrition_foods_verified_guard ON nutrition.foods;
CREATE TRIGGER nutrition_foods_verified_guard BEFORE INSERT OR UPDATE OF quality ON nutrition.foods
    FOR EACH ROW WHEN (NEW.quality = 'verified') EXECUTE FUNCTION nutrition.refuse_unresolved_verified();
DROP TRIGGER IF EXISTS nutrition_values_verified_guard ON nutrition.nutrient_values;
CREATE TRIGGER nutrition_values_verified_guard BEFORE INSERT OR UPDATE OF quality ON nutrition.nutrient_values
    FOR EACH ROW WHEN (NEW.quality = 'verified') EXECUTE FUNCTION nutrition.refuse_unresolved_verified();
DROP TRIGGER IF EXISTS nutrition_barcodes_conflict_demotes ON nutrition.barcodes;
CREATE TRIGGER nutrition_barcodes_conflict_demotes AFTER INSERT OR UPDATE OF validation_status ON nutrition.barcodes
    FOR EACH ROW WHEN (NEW.validation_status = 'conflict') EXECUTE FUNCTION nutrition.demote_on_open_issue();
DROP TRIGGER IF EXISTS nutrition_import_review_demotes ON nutrition.import_review;
CREATE TRIGGER nutrition_import_review_demotes AFTER INSERT OR UPDATE ON nutrition.import_review
    FOR EACH ROW EXECUTE FUNCTION nutrition.demote_on_open_issue();

-- 8, the writes. A decision on one item: the kind, the product, accept/reject/hold and a note. It records the
-- revision it is about (the newest review row of that kind, else the source row's) and is unreleased; its food, if
-- verified, goes back to `source_reported` (an unreleased decision is an open issue). Refused for an item that is
-- neither in the review queue nor a public catalog source. Returns the revision recorded ('' when none).
CREATE OR REPLACE FUNCTION nutrition.etl_review_decide(p_kind text, p_provider text, p_external_id text,
                                                       p_decision text, p_note text)
    RETURNS text
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_review text;
    v_source text;
    v_food uuid;
BEGIN
    IF p_kind IS NULL OR p_kind NOT IN ('contradictory', 'gtin_conflict', 'implausible_kcal', 'reference_amount',
                                        'changed_product', 'outdated', 'missing_variant', 'duplicate') THEN
        RAISE EXCEPTION 'unknown review kind %', p_kind USING ERRCODE = '22023';
    END IF;
    IF p_provider IS NULL OR p_provider NOT IN ('off', 'usda', 'bls') THEN
        RAISE EXCEPTION 'provider must be off, usda or bls' USING ERRCODE = '22023';
    END IF;
    IF p_decision IS NULL OR p_decision NOT IN ('accept', 'reject', 'hold') THEN
        RAISE EXCEPTION 'decision must be accept, reject or hold' USING ERRCODE = '22023';
    END IF;
    IF p_note IS NULL OR length(btrim(p_note)) NOT BETWEEN 1 AND 500 OR p_note ~ '@' THEN
        RAISE EXCEPTION 'a note of 1 to 500 characters without an address is required (no personal data)'
            USING ERRCODE = '22023';
    END IF;
    PERFORM pg_advisory_xact_lock(7419020);
    SELECT r.revision INTO v_review FROM nutrition.import_review r
    WHERE r.provider = p_provider AND r.external_id = p_external_id AND nutrition.etl_review_kind(r.reason) = p_kind
    ORDER BY r.last_seen_at DESC, r.reason LIMIT 1;
    SELECT s.food_id, s.revision INTO v_food, v_source
    FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
    WHERE s.provider = p_provider AND s.external_id = p_external_id AND f.owner_user_id IS NULL;
    IF v_review IS NULL AND v_food IS NULL THEN
        -- No external ID in the message: an OFF code is a barcode, and messages reach logs and stderr.
        RAISE EXCEPTION 'nothing to decide: this product is neither in the review queue nor in the catalog'
            USING ERRCODE = '22023';
    END IF;
    INSERT INTO nutrition.review_decisions (kind, provider, external_id, revision, decision, note)
    VALUES (p_kind, p_provider, p_external_id, coalesce(v_review, v_source), p_decision, btrim(p_note))
    ON CONFLICT (kind, provider, external_id) DO UPDATE SET revision = excluded.revision,
        decision = excluded.decision, note = excluded.note, decided_at = now(), released_at = NULL, effect = NULL;
    IF v_food IS NOT NULL THEN
        PERFORM nutrition.etl_demote_unresolved(ARRAY[v_food]);
    END IF;
    RETURN coalesce(v_review, v_source, '');
END
$$;

-- 8, the release: every unreleased accept and reject, in one transaction under the import lock. A reject takes the
-- product's food out when it is public, active and has only OFF, USDA or BLS sources (inactive; a retirement record
-- no longer counts as the reason, so a returning product does not bring it back, and its GTINs are refreshed);
-- a product not in the catalog stays out (the comparison holds it back on every later run). An accept changes no
-- row: for a changed product the next run applies the change of the accepted revision. Hold stays open. Returns
-- the counts.
CREATE OR REPLACE FUNCTION nutrition.etl_review_release()
    RETURNS TABLE (released integer, accepted integer, rejected integer, inactivated integer, kept_out integer,
                   held integer)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_foods uuid[];
    v_gtins text[];
    v_released integer;
    v_accepted integer;
    v_rejected integer;
    v_inactivated integer;
    v_kept_out integer;
    v_held integer;
BEGIN
    PERFORM pg_advisory_xact_lock(7419020);
    v_foods := ARRAY(
        SELECT DISTINCT f.id
        FROM nutrition.review_decisions d
        JOIN nutrition.food_sources s ON s.provider = d.provider AND s.external_id = d.external_id
        JOIN nutrition.foods f ON f.id = s.food_id
        WHERE d.released_at IS NULL AND d.decision = 'reject' AND f.owner_user_id IS NULL AND f.status = 'active'
          AND NOT EXISTS (SELECT FROM nutrition.food_sources o
                          WHERE o.food_id = f.id AND o.provider NOT IN ('off', 'usda', 'bls')));
    UPDATE nutrition.foods SET status = 'inactive', updated_at = now() WHERE id = ANY(v_foods);
    UPDATE nutrition.market_retirements r SET inactivated = false
    FROM nutrition.food_sources s WHERE s.id = r.source_id AND s.food_id = ANY(v_foods) AND r.inactivated;
    v_gtins := ARRAY(SELECT DISTINCT b.gtin FROM nutrition.barcodes b WHERE b.food_id = ANY(v_foods));
    PERFORM nutrition.etl_refresh_barcode_conflicts(v_gtins);
    WITH done AS (
        UPDATE nutrition.review_decisions d
        SET released_at = now(),
            effect = CASE
                WHEN d.decision = 'accept' AND d.kind = 'changed_product' THEN 'change_accepted'
                WHEN d.decision = 'accept' THEN 'kept'
                WHEN EXISTS (SELECT FROM nutrition.food_sources s
                             WHERE s.provider = d.provider AND s.external_id = d.external_id
                               AND s.food_id = ANY(v_foods)) THEN 'inactivated'
                WHEN NOT EXISTS (SELECT FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
                                 WHERE s.provider = d.provider AND s.external_id = d.external_id
                                   AND f.status = 'active') THEN 'kept_out'
                ELSE 'kept' END
        WHERE d.released_at IS NULL AND d.decision IN ('accept', 'reject')
        RETURNING d.decision, d.effect
    )
    SELECT count(*), count(*) FILTER (WHERE decision = 'accept'), count(*) FILTER (WHERE decision = 'reject'),
           count(*) FILTER (WHERE effect = 'inactivated'), count(*) FILTER (WHERE effect = 'kept_out')
    INTO v_released, v_accepted, v_rejected, v_inactivated, v_kept_out FROM done;
    SELECT count(*) INTO v_held FROM nutrition.review_decisions WHERE decision = 'hold';
    RETURN QUERY SELECT v_released, v_accepted, v_rejected, v_inactivated, v_kept_out, v_held;
END
$$;

REVOKE ALL ON FUNCTION nutrition.etl_review_kind(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.food_open_issues(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_demote_unresolved(uuid[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.refuse_unresolved_verified() FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.demote_on_open_issue() FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_review_decide(text, text, text, text, text) FROM PUBLIC;
REVOKE ALL ON FUNCTION nutrition.etl_review_release() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.etl_review_kind(text) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.food_open_issues(uuid) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_review_decide(text, text, text, text, text) TO ryft_nutrition_etl;
GRANT EXECUTE ON FUNCTION nutrition.etl_review_release() TO ryft_nutrition_etl;
