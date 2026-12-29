-- D474 (PR C, "Catalog gaps"): which unknown barcodes the catalog should gain, counted as distinct accounts per
-- (GTIN, calendar month) without storing any account. Additive only: one new table and three functions; nothing
-- existing changes. Off until the owner turns it on: the api counts only with NUTRITION_GAP_KEY and
-- NUTRITION_GAP_MIN_POLICY_VERSION set and this function sees the switch on, so with this migration alone the table
-- stays empty. Rollback is a revert of the code; the table stays (empty, or purged within the window).
--
-- 1. A row is (gtin, month, key_id, registers): a HyperLogLog sketch, 256 one-byte registers, of the accounts whose
--    valid barcode lookup matched nothing that month. The api maps the account with HMAC-SHA256 under its gap key to
--    one register and a rank (internal/nutrition/catalog_gap.go); the database keeps the highest rank per register.
--    No row holds an account, a hash of one, a meal, a diary link, a device, an address, a search term or a time
--    finer than the month. key_id is the key's public id (an HMAC output): sketches of different keys are never
--    merged, so a rotation can only under-count.
-- 2. nutrition.api_count_catalog_gap is the api's only access. It counts only while, in this statement, the switch
--    `nutrition.catalog_gaps` is enabled with rollout_pct 100 and an empty allow-list AND the account's consent in
--    force (the newest unrevoked health_processing grant, store.userColumns' selection) is of p_min_policy or later.
--    Otherwise it writes nothing and says why ('off', 'no_consent'). p_user is read for those two checks only and is
--    stored nowhere. There is no staged test on an allow-list, and the check is on the write, not the read: a sketch
--    fed by a handful of listed accounts would pass k with every one of them known, and a read-side check could not
--    tell such a month from a full one. So every stored register comes from the whole consenting population.
-- 3. Retention: three calendar months (UTC), the current one included. nutrition.api_purge_catalog_gaps deletes
--    every older month; the api's tick calls it every 15 minutes whether the switch is on or off. The report reads
--    only the window, so a missed purge never shows an older month either.
-- 4. nutrition.etl_catalog_gaps is the only read: for the ETL role (the operator's CLI, `nutrition-import -gaps`),
--    never the api. It lists a GTIN only when its estimated distinct accounts in the window reach p_k (at least 5),
--    as a bucket, never a count, with the months it was seen. ryft_api can count and purge but read nothing.
--
-- Lock reasoning: a new, empty table and new functions; no existing table is altered or scanned.

CREATE TABLE IF NOT EXISTS nutrition.catalog_gaps (
    gtin text NOT NULL CHECK (gtin ~ '^[0-9]{14}$'),
    month date NOT NULL CHECK (extract(day FROM month) = 1),
    key_id bytea NOT NULL CHECK (octet_length(key_id) = 8),
    registers bytea NOT NULL CHECK (octet_length(registers) = 256),
    PRIMARY KEY (gtin, month, key_id)
);
CREATE INDEX IF NOT EXISTS nutrition_catalog_gaps_month ON nutrition.catalog_gaps (month);

-- RLS on and no policy: only the functions (their owner) reach the rows.
ALTER TABLE nutrition.catalog_gaps ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.catalog_gaps FROM PUBLIC;

CREATE OR REPLACE FUNCTION nutrition.api_count_catalog_gap(p_user uuid, p_gtin text, p_key_id bytea,
    p_register integer, p_rank integer, p_min_policy text) RETURNS text
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_month date := date_trunc('month', clock_timestamp() AT TIME ZONE 'UTC')::date;
BEGIN
    IF p_user IS NULL OR p_gtin IS NULL OR p_gtin !~ '^[0-9]{14}$' OR p_key_id IS NULL OR octet_length(p_key_id) <> 8
       OR p_register IS NULL OR p_register NOT BETWEEN 0 AND 255 OR p_rank IS NULL OR p_rank NOT BETWEEN 1 AND 57 THEN
        RAISE EXCEPTION 'invalid catalog gap input' USING ERRCODE = '22023';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM public.feature_flags f
                   WHERE f.key = 'nutrition.catalog_gaps' AND f.enabled
                     AND f.rollout_pct = 100 AND cardinality(f.allow_user_ids) = 0) THEN
        RETURN 'off';
    END IF;
    IF p_min_policy IS NULL OR p_min_policy !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' OR NOT COALESCE((
        SELECT c.policy_version COLLATE "C" >= p_min_policy COLLATE "C"
        FROM public.consents c
        WHERE c.user_id = p_user AND c.kind = 'health_processing' AND c.revoked_at IS NULL
        ORDER BY c.granted_at DESC, c.id DESC LIMIT 1), false) THEN
        RETURN 'no_consent';
    END IF;
    INSERT INTO nutrition.catalog_gaps AS g (gtin, month, key_id, registers)
    VALUES (p_gtin, v_month, p_key_id, set_byte(decode(repeat('00', 256), 'hex'), p_register, p_rank))
    ON CONFLICT (gtin, month, key_id) DO UPDATE
        SET registers = set_byte(g.registers, p_register, p_rank)
        WHERE get_byte(g.registers, p_register) < p_rank;
    RETURN 'counted';
END
$$;
REVOKE ALL ON FUNCTION nutrition.api_count_catalog_gap(uuid, text, bytea, integer, integer, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.api_count_catalog_gap(uuid, text, bytea, integer, integer, text) TO ryft_api;

CREATE OR REPLACE FUNCTION nutrition.api_purge_catalog_gaps() RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_deleted integer;
BEGIN
    DELETE FROM nutrition.catalog_gaps
    WHERE month < (date_trunc('month', clock_timestamp() AT TIME ZONE 'UTC') - interval '2 months')::date;
    GET DIAGNOSTICS v_deleted = ROW_COUNT;
    RETURN v_deleted;
END
$$;
REVOKE ALL ON FUNCTION nutrition.api_purge_catalog_gaps() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.api_purge_catalog_gaps() TO ryft_api;

-- The estimator: per (gtin, key_id) the union of the window's months (the highest rank per register), HyperLogLog
-- with alpha_256 = 0.7213 / (1 + 1.079 / 256) = 0.71827, linear counting (256 ln(256 / empty registers)) while the
-- raw estimate is at most 2.5 * 256 and a register is empty; per GTIN the largest of its keys' estimates. At small
-- counts linear counting does not overshoot (a collision only lowers it): four accounts never reach 5
-- (internal/nutrition TestGapEstimateCalibration pins this estimator in Go).
CREATE OR REPLACE FUNCTION nutrition.etl_catalog_gaps(p_k integer)
    RETURNS TABLE (gtin text, accounts text, months_seen integer)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
#variable_conflict use_column
BEGIN
    IF p_k IS NULL OR p_k < 5 THEN
        RAISE EXCEPTION 'k is at least 5, not %', p_k USING ERRCODE = '22023';
    END IF;
    RETURN QUERY
    WITH win AS (
        SELECT g.gtin AS code, g.month AS month, g.key_id AS key_id, g.registers AS registers
        FROM nutrition.catalog_gaps g
        WHERE g.month >= (date_trunc('month', clock_timestamp() AT TIME ZONE 'UTC') - interval '2 months')::date
    ), regs AS (
        SELECT w.code, w.key_id, i.n AS register, max(get_byte(w.registers, i.n)) AS rank
        FROM win w CROSS JOIN generate_series(0, 255) AS i(n)
        GROUP BY w.code, w.key_id, i.n
    ), sketch AS (
        SELECT r.code, 0.71827 * 65536 / sum(power(2::float8, -r.rank)) AS raw,
               count(*) FILTER (WHERE r.rank = 0) AS empty
        FROM regs r GROUP BY r.code, r.key_id
    ), est AS (
        SELECT s.code, max(CASE WHEN s.empty > 0 AND s.raw <= 640 THEN 256 * ln(256::float8 / s.empty)
                                ELSE s.raw END) AS n
        FROM sketch s GROUP BY s.code
    ), seen AS (
        SELECT w.code, count(DISTINCT w.month)::integer AS months FROM win w GROUP BY w.code
    )
    SELECT e.code,
           CASE WHEN e.n < 10 THEN '5-9' WHEN e.n < 20 THEN '10-19' WHEN e.n < 50 THEN '20-49'
                WHEN e.n < 100 THEN '50-99' WHEN e.n < 250 THEN '100-249' WHEN e.n < 500 THEN '250-499'
                ELSE '500+' END,
           s.months
    FROM est e JOIN seen s ON s.code = e.code
    WHERE e.n >= p_k
    ORDER BY e.n DESC, s.months DESC, e.code;
END
$$;
REVOKE ALL ON FUNCTION nutrition.etl_catalog_gaps(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.etl_catalog_gaps(integer) TO ryft_nutrition_etl;
