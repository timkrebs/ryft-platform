-- The Go importer takes the same transaction lock. This snapshot contains at most one candidate per source ID.
-- A rollback (release.py, D474) re-promotes the previous release's rows, whose source_updated_at is older than the
-- rows it replaces; it sets ryft.etl_rollback for its own transaction only (set_config(..., true)), and only then
-- an older source date is no conflict.
CREATE TEMP TABLE etl_merge ON COMMIT DROP AS
WITH candidates AS (
    SELECT DISTINCT ON (provider, external_id) * FROM etl_batch
    ORDER BY provider, external_id, source_updated_at DESC NULLS LAST, checksum, ordinal
)
SELECT c.*, coalesce(s.food_id, c.stable_id) AS food_id, coalesce(s.id, c.stable_id) AS source_id,
    CASE
        WHEN (s.id IS NOT NULL AND f.owner_user_id IS NOT NULL)
            OR (s.id IS NULL AND occupied.id IS NOT NULL) THEN 'conflict'
        WHEN s.id IS NULL THEN 'inserted'
        WHEN s.checksum = c.checksum THEN 'unchanged'
        WHEN s.dataset_version = c.version
            OR (s.source_updated_at IS NOT NULL AND (c.source_updated_at IS NULL OR c.source_updated_at < s.source_updated_at)
                AND current_setting('ryft.etl_rollback', true) IS DISTINCT FROM 'on') THEN 'conflict'
        ELSE 'updated'
    END AS outcome
FROM candidates c
LEFT JOIN nutrition.food_sources s USING (provider, external_id)
LEFT JOIN nutrition.foods f ON f.id=s.food_id
LEFT JOIN nutrition.foods occupied ON occupied.id=c.stable_id;

CREATE TEMP TABLE etl_delta ON COMMIT DROP AS
SELECT * FROM etl_merge WHERE outcome IN ('inserted', 'updated');

-- The markets an update writes. Only a complete market run takes a market away (0129 etl_retire_unseen, with its
-- share guard and a market_retirements record), so an update never removes one: it keeps what is stored and adds.
--  * A market run (change_market, OFF with --market) adds its own market only, when the release tags it. Another
--    market's tag is ignored, gained or lost: a DE run, partial or complete, leaves AT and CH as they are.
--  * A run without a market (BLS, USDA, OFF without --market) adds the release's markets, except those a retirement
--    took from this source (0129 etl_retired_markets): only that market's own run gives one back (etl_mark_seen,
--    after this merge). A market the release no longer tags stays too: such a run cannot tell "no longer sold" from
--    "not read", so it never decides that.
-- `markets` is the food's (stored: foods.markets), `barcode_markets` this source's barcode rows (stored: the rows it
-- has); a new food or a new source row writes the release's markets to both. comparison.written_markets is the
-- same rule for the food.
ALTER TABLE etl_delta ADD COLUMN barcode_markets text[];
UPDATE etl_delta SET barcode_markets = markets;
UPDATE etl_delta d
SET markets = ARRAY(SELECT DISTINCT m FROM unnest(f.markets || w.added) m ORDER BY m),
    barcode_markets = ARRAY(SELECT DISTINCT m FROM unnest(ARRAY(
        SELECT b.market FROM nutrition.barcodes b WHERE b.food_id = w.food_id AND b.source_id = w.source_id) || w.added) m
        ORDER BY m)
FROM (SELECT x.source_id, x.food_id,
             ARRAY(SELECT m FROM unnest(x.markets) m
                   WHERE CASE WHEN x.change_market IS NOT NULL THEN m = x.change_market
                              ELSE NOT (m = ANY(nutrition.etl_retired_markets(x.source_id))) END) AS added
      FROM etl_delta x WHERE x.outcome = 'updated') w
JOIN nutrition.foods f ON f.id = w.food_id
WHERE d.outcome = 'updated' AND d.source_id = w.source_id;

-- The change history (0129): one row per updated source and dataset version, written before the statements below
-- overwrite the old values. The parts were read in this transaction (import_pg.batch_changes); a row staged without
-- them says `other`. Old and new values only for the parts that changed: pack size, variant, kcal per 100.
INSERT INTO nutrition.food_changes (source_id, dataset_version, food_id, provider, market, from_revision, to_revision,
    parts, old_package_quantity, old_package_unit, new_package_quantity, new_package_unit, old_variant, new_variant,
    old_kcal, new_kcal)
SELECT d.source_id, d.version, d.food_id, d.provider, d.change_market,
    coalesce(s.revision, regexp_replace(s.dataset_version, '^.*:', '')), d.revision, p.parts,
    CASE WHEN 'pack_size' = ANY(p.parts) THEN f.package_quantity END,
    CASE WHEN 'pack_size' = ANY(p.parts) THEN f.package_unit END,
    CASE WHEN 'pack_size' = ANY(p.parts) THEN d.package_quantity END,
    CASE WHEN 'pack_size' = ANY(p.parts) THEN d.package_unit END,
    CASE WHEN 'variant' = ANY(p.parts) THEN f.variant END,
    CASE WHEN 'variant' = ANY(p.parts) THEN d.variant END,
    CASE WHEN 'nutrients' = ANY(p.parts) THEN (SELECT v.amount FROM nutrition.nutrient_values v
        WHERE v.food_id = d.food_id AND v.source_id = d.source_id AND v.code = 'energy_kcal'
          AND v.reference_amount = 100 ORDER BY v.reference_unit LIMIT 1) END,
    CASE WHEN 'nutrients' = ANY(p.parts) THEN (SELECT n.amount FROM jsonb_to_recordset(d.nutrients) n(code text, amount numeric)
        WHERE n.code = 'energy_kcal' LIMIT 1) END
FROM etl_delta d
JOIN nutrition.food_sources s ON s.id = d.source_id
JOIN nutrition.foods f ON f.id = d.food_id
CROSS JOIN LATERAL (SELECT CASE WHEN cardinality(d.changes) > 0 THEN d.changes ELSE ARRAY['other'] END AS parts) p
WHERE d.outcome = 'updated'
ON CONFLICT (source_id, dataset_version) DO NOTHING;

INSERT INTO nutrition.foods (id, canonical_name, brand, food_type, quality, markets, completeness,
    is_canonical_staple, canonical_group_key, food_form, subtitles, density_g_ml,
    package_quantity, package_unit, variant)
SELECT food_id, name, brand, food_type, quality, markets, completeness,
    is_canonical_staple, canonical_group_key, food_form, subtitles, density_g_ml,
    package_quantity, package_unit, variant
FROM etl_delta WHERE outcome='inserted';

-- A row explicitly associated with another canonical food keeps that food's operator-owned attributes.
-- The density of an OFF-only food is the label's evidence of this release (0129 etl_food_off_only sees every source):
-- a value an older transform derived wrongly is replaced, and cleared when the label no longer gives one. Any other
-- food keeps a density it has (curated, or from another source).
UPDATE nutrition.foods f
SET canonical_name=d.name, brand=d.brand, quality=d.quality, markets=d.markets,
    completeness=d.completeness, is_canonical_staple=d.is_canonical_staple,
    canonical_group_key=d.canonical_group_key, food_form=d.food_form, subtitles=d.subtitles,
    density_g_ml=CASE WHEN d.provider='off' AND nutrition.etl_food_off_only(f.id) THEN d.density_g_ml
                      ELSE coalesce(f.density_g_ml,d.density_g_ml) END,
    package_quantity=d.package_quantity, package_unit=d.package_unit, variant=d.variant, updated_at=now()
FROM etl_delta d WHERE d.outcome='updated' AND d.food_id=d.stable_id AND f.id=d.food_id;

-- Provenance (0129): the revision the content was taken from, licence, attribution and our modifications.
INSERT INTO nutrition.food_sources (
    id,food_id,provider,external_id,dataset_version,source_url,license_identifier,source_updated_at,checksum,attribution,
    revision,modifications
)
SELECT source_id,food_id,provider,external_id,version,source_url,license,source_updated_at,checksum,attribution,
    revision,modifications
FROM etl_delta WHERE true
ON CONFLICT (provider, external_id) DO UPDATE SET dataset_version=excluded.dataset_version,
    source_url=excluded.source_url, license_identifier=excluded.license_identifier,
    source_updated_at=coalesce(excluded.source_updated_at,nutrition.food_sources.source_updated_at),
    checksum=excluded.checksum,attribution=excluded.attribution,revision=excluded.revision,
    modifications=excluded.modifications,imported_at=now();

-- An unchanged row keeps its dataset version, so its revision stays the one its content came from: a row written
-- before 0129 gets it from that version (its last segment, as transform.source_revision). Attribution and the
-- modifications follow the current code. Only rows that differ are written, so a rerun writes none.
UPDATE nutrition.food_sources s
SET revision=coalesce(s.revision, regexp_replace(s.dataset_version, '^.*:', '')),
    attribution=m.attribution, modifications=m.modifications
FROM etl_merge m
WHERE m.outcome='unchanged' AND s.id=m.source_id
  AND (s.revision IS NULL OR s.attribution IS DISTINCT FROM m.attribution OR s.modifications <> m.modifications);

DELETE FROM nutrition.food_names n USING etl_delta d WHERE n.food_id=d.food_id AND n.source_id=d.source_id;
DELETE FROM nutrition.nutrient_values n USING etl_delta d WHERE n.food_id=d.food_id AND n.source_id=d.source_id;
DELETE FROM nutrition.barcodes b USING etl_delta d WHERE b.food_id=d.food_id AND b.source_id=d.source_id;
DELETE FROM nutrition.classifications c USING etl_delta d
WHERE c.food_id=d.food_id AND c.source_id=d.source_id AND c.origin='python_etl'
  AND (c.system, c.version) IN (('ahei_category', '1'), ('ryft_nutrition', '1'));

INSERT INTO nutrition.food_names (food_id, source_id, language, label, normalized, normalized_brand, alias)
SELECT d.food_id, d.source_id, n.lang, n.label, n.normalized, d.normalized_brand, n.alias
FROM etl_delta d CROSS JOIN LATERAL jsonb_to_recordset(d.names) n(lang text,label text,normalized text,alias boolean);

INSERT INTO nutrition.nutrient_values (
    food_id, source_id, code, amount, reference_amount, reference_unit, method, quality
)
SELECT d.food_id, d.source_id, n.code, n.amount, 100, n.basis, n.method, d.quality
FROM etl_delta d CROSS JOIN LATERAL jsonb_to_recordset(d.nutrients) n(code text, amount numeric, method text, basis text);

INSERT INTO nutrition.barcodes (food_id, source_id, original_barcode, gtin, market)
SELECT d.food_id, d.source_id, d.external_id, d.gtin, market
FROM etl_delta d CROSS JOIN LATERAL unnest(d.barcode_markets) market WHERE d.gtin IS NOT NULL;

CREATE TEMP TABLE etl_portions ON COMMIT DROP AS
SELECT d.food_id, d.source_id, coalesce(prior.id, p.id) AS id,
    p.label,p.labels,p.unit,p.weight_g,p.volume_ml,p.source_portion_id,p.portion_key,
    p.short_label_en,p.short_label_de,p.is_default,p.sort_order
FROM etl_delta d CROSS JOIN LATERAL jsonb_to_recordset(d.portions)
    p(id uuid,legacy_id uuid,label text,legacy_label text,labels jsonb,unit text,weight_g numeric,volume_ml numeric,
      source_portion_id text,portion_key text,short_label_en text,short_label_de text,is_default boolean,sort_order integer)
LEFT JOIN LATERAL (
    SELECT k.id FROM nutrition.portions k
    WHERE k.food_id=d.food_id AND k.source_id=d.source_id AND k.origin='python_etl'
      -- A keyed row is the same portion only while its measure is the same. A changed measure
      -- gets the new ID computed by import_pg.py and the old row is retired below, so a
      -- selection saved against the old ID cannot log the new grams. Rows imported before
      -- D284 have no key; their legacy ID already contains the measure.
      AND ((k.source_portion_id=p.source_portion_id AND k.unit=p.unit
              AND k.weight_g IS NOT DISTINCT FROM round(p.weight_g,6)
              AND k.volume_ml IS NOT DISTINCT FROM round(p.volume_ml,6))
           OR (k.source_portion_id IS NULL AND k.id=p.legacy_id))
    ORDER BY (k.source_portion_id IS NOT NULL) DESC, k.id
    LIMIT 1
) prior ON true
WHERE prior.id IS NOT NULL OR NOT EXISTS (SELECT FROM nutrition.portions known
    WHERE known.source_id=d.source_id AND known.food_id=d.food_id AND known.origin='manual'
      -- The Go importer wrote the raw text (amount measure modifier), which is the legacy label here.
      AND known.label IN (p.label, p.legacy_label) AND known.unit=p.unit AND known.quantity=1 AND NOT known.estimated
      AND known.weight_g IS NOT DISTINCT FROM p.weight_g AND known.volume_ml IS NOT DISTINCT FROM p.volume_ml);

DELETE FROM nutrition.portions p USING etl_delta d
WHERE p.source_id=d.source_id AND p.food_id=d.food_id AND p.origin='python_etl'
  AND NOT EXISTS (SELECT FROM etl_portions candidate WHERE candidate.id=p.id);

-- At most one default per food (nutrition_portions_one_default), across all of its sources.
-- A default set by hand (not python_etl) is kept and the import brings none; otherwise the
-- delta's first default by (source, order, ID) wins.
UPDATE etl_portions e SET is_default=false
WHERE e.is_default AND (
    EXISTS (SELECT FROM nutrition.portions m WHERE m.food_id=e.food_id AND m.is_default AND m.origin<>'python_etl')
    OR EXISTS (SELECT FROM etl_portions o WHERE o.food_id=e.food_id AND o.is_default
        AND (o.source_id,coalesce(o.sort_order,100),o.id) < (e.source_id,coalesce(e.sort_order,100),e.id)));
-- The index is checked per row, so a default moving to another portion (or to another source of
-- the same food) would collide mid-statement. Clear the imported defaults of every food that
-- receives one first; the upsert below sets the flag on the portion that keeps it.
UPDATE nutrition.portions p SET is_default=false
WHERE p.origin='python_etl' AND p.is_default
  AND p.food_id IN (SELECT food_id FROM etl_portions WHERE is_default);
-- The same holds for nutrition_portions_semantic_key: a curated key that moves to another surviving
-- row (a staple match edited, a release renaming a row) is released first; the upsert sets it again.
UPDATE nutrition.portions p SET portion_key=NULL
WHERE p.origin='python_etl' AND p.portion_key IS NOT NULL
  AND EXISTS (SELECT FROM etl_portions e WHERE e.food_id=p.food_id AND e.source_id=p.source_id
      AND e.portion_key=p.portion_key AND e.id<>p.id);

INSERT INTO nutrition.portions (id,food_id,source_id,label,labels,quantity,unit,weight_g,volume_ml,origin,
    source_portion_id,portion_key,short_label_en,short_label_de,is_default,sort_order)
SELECT id,food_id,source_id,label,labels,1,unit,weight_g,volume_ml,'python_etl',
    source_portion_id,portion_key,short_label_en,short_label_de,is_default,sort_order
FROM etl_portions
ON CONFLICT (id) DO UPDATE SET label=excluded.label,labels=excluded.labels,quantity=excluded.quantity,
    unit=excluded.unit,weight_g=excluded.weight_g,volume_ml=excluded.volume_ml,
    source_portion_id=excluded.source_portion_id,portion_key=excluded.portion_key,
    short_label_en=excluded.short_label_en,short_label_de=excluded.short_label_de,
    is_default=excluded.is_default,sort_order=excluded.sort_order
WHERE nutrition.portions.origin='python_etl';

INSERT INTO nutrition.classifications (food_id, source_id, system, version, code, confidence, contribution_fraction, origin)
SELECT d.food_id, d.source_id, 'ahei_category', '1', d.category, d.confidence, NULL, 'python_etl'
FROM etl_delta d
UNION ALL
SELECT d.food_id, d.source_id, 'ryft_nutrition', '1', p.key, d.confidence, p.value::numeric, 'python_etl'
FROM etl_delta d CROSS JOIN LATERAL jsonb_each_text(d.score_profile) p WHERE true
ON CONFLICT DO NOTHING;

-- Same GTIN, different products (0129): every GTIN this batch wrote is checked against all public foods. Two or
-- more active foods on one GTIN mark all their barcode rows `conflict` (never merged; the lookup lists each).
SELECT nutrition.etl_refresh_barcode_conflicts(ARRAY(SELECT DISTINCT gtin FROM etl_delta WHERE gtin IS NOT NULL));

SELECT outcome, count(*) FROM etl_merge GROUP BY outcome
UNION ALL
SELECT 'duplicates', (SELECT count(*) FROM etl_batch) - (SELECT count(*) FROM etl_merge);
