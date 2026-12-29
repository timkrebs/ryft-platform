-- D474 (PR B): catalog releases. Additive only: five new tables and one function; nothing existing changes.
-- Rollback is a revert of the code; an older ETL image names none of these objects and writes as before.
--
-- 1. A release is one OFF market import: (provider, market, revision, input SHA-256, dataset version, scope) with a state
--    (staging -> validated -> active -> superseded | rolled_back, or failed). A run stages every batch into
--    nutrition.catalog_release_rows (its review rows into catalog_release_reviews, the codes it read but rejected
--    into catalog_release_rejected), each batch one transaction, checked as it lands. The catalog is not touched
--    until the promotion, which merges the staged rows, records the market's seen and rejected rows, retires the
--    unseen ones (0129's etl_mark_seen, etl_mark_rejected and etl_retire_unseen), writes the review rows and swaps
--    the states in ONE transaction (scripts/etl/release.py). A failed or aborted run therefore never releases half a
--    catalog.
-- 2. The lock: at most one open (staging or validated) release per (provider, market) and at most one active, both
--    by partial unique indexes. A run holds its open release by a lease (lease_id, lease_until) that every batch
--    renews in the batch's own transaction; no session-level advisory lock (scripts/check_session_state.sh). The
--    lease records its holder (the Cloud Run execution and task), so a retried attempt of that task resumes at once
--    instead of waiting out the lease of the attempt that died.
-- 3. Resume: rows_read and read_digest (SHA-256 over the source codes read so far) say where an aborted run stopped;
--    a rerun with the same identity continues there after checking the digest of the rows it skips.
-- 4. Rollback: the active release's predecessor keeps its staged rows and rejected codes (the last checked version),
--    so the ETL can promote it again. Older releases' rows are purged at each promotion (rows_purged_at); the records
--    stay. A release's review rows are read once, by its own promotion (a rollback does not rewind the queue), and
--    are deleted there.
-- 5. Review queue retention (W4): nutrition.etl_purge_reviews deletes review rows not seen for a window (at least
--    30 days; the ETL passes 90) and is the ETL role's only way to delete from the queue.
-- 6. The comparison and the incremental write (D474, Operations and storage): a release run compares every row it
--    reads with the catalog (scripts/etl/comparison.py) and stores the summary (`comparison`). It stages only the
--    rows the merge would change (added, updated, a provenance backfill), each with its predicted class (`compared`)
--    and changed parts (`changes`). A row the comparison finds unchanged, or holds back, is recorded by its code in
--    nutrition.catalog_release_seen (seen for the retirement, never rewritten), with the catalog's checksum and the
--    release whose staged row holds that content (`from_release`), so a rollback to this release can still merge
--    its complete content. The promote checks the prediction against the catalog and refuses a difference.
-- 7. Scope: a `complete` release retires what it did not read (0129's etl_retire_unseen); an `incremental` one
--    (part of the identity) stages and promotes the same way but never retires. At its validation it also keeps the
--    market's active codes it did not read (catalog_release_seen), so a rollback to it restores the market as its
--    promote left it.
--
-- Catalog data only: no account, no user, no meal in any of these tables. ryft_api has no privilege on them.
-- Lock reasoning: new, empty tables and a new function; no existing table is altered or scanned.

CREATE TABLE IF NOT EXISTS nutrition.catalog_releases (
    id uuid PRIMARY KEY,
    provider text NOT NULL CHECK (provider IN ('off')),
    market text NOT NULL CHECK (market ~ '^[A-Z]{2}$'),
    revision text NOT NULL CHECK (length(revision) BETWEEN 1 AND 100),
    input_sha256 text NOT NULL CHECK (input_sha256 ~ '^[0-9a-f]{64}$'),
    dataset_version text NOT NULL CHECK (length(dataset_version) BETWEEN 1 AND 200),
    -- Part of the identity, never updated: only a complete release retires (section 7).
    scope text NOT NULL DEFAULT 'complete' CHECK (scope IN ('complete', 'incremental')),
    manifest_sha256 text CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    state text NOT NULL DEFAULT 'staging'
        CHECK (state IN ('staging', 'validated', 'active', 'superseded', 'failed', 'rolled_back')),
    rows_read bigint NOT NULL DEFAULT 0 CHECK (rows_read >= 0),
    batches_done integer NOT NULL DEFAULT 0 CHECK (batches_done >= 0),
    staged_rows bigint NOT NULL DEFAULT 0 CHECK (staged_rows >= 0),
    read_digest text NOT NULL DEFAULT '' CHECK (read_digest ~ '^([0-9a-f]{64})?$'),
    tally jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(tally) = 'object' AND pg_column_size(tally) <= 65536),
    counts jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(counts) = 'object' AND pg_column_size(counts) <= 65536),
    -- The import comparison's summary at validation (counts per class, reasons, parts, the predicted retirement):
    -- what the owner reads before approving, and what the promote checks against the catalog. Catalog data only.
    comparison jsonb CHECK (comparison IS NULL OR (jsonb_typeof(comparison) = 'object'
                                                   AND pg_column_size(comparison) <= 65536)),
    reason text CHECK (length(reason) <= 500),
    lease_id uuid,
    lease_until timestamptz,
    -- Who holds the lease: the Cloud Run execution and task (CLOUD_RUN_EXECUTION/CLOUD_RUN_TASK_INDEX), NULL for a
    -- run outside Cloud Run. A retried attempt of the same task takes its own live lease over; any other run waits.
    lease_holder text CHECK (lease_holder ~ '^[a-z0-9][a-z0-9-]{0,62}/[0-9]{1,5}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    validated_at timestamptz,
    promoted_at timestamptz,
    superseded_at timestamptz,
    rows_purged_at timestamptz,
    CHECK ((lease_id IS NULL) = (lease_until IS NULL)),
    CHECK (lease_holder IS NULL OR lease_id IS NOT NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS nutrition_catalog_release_one_open
    ON nutrition.catalog_releases (provider, market) WHERE state IN ('staging', 'validated');
CREATE UNIQUE INDEX IF NOT EXISTS nutrition_catalog_release_one_active
    ON nutrition.catalog_releases (provider, market) WHERE state = 'active';
CREATE INDEX IF NOT EXISTS nutrition_catalog_release_history
    ON nutrition.catalog_releases (provider, market, created_at DESC);

-- The staged rows: the shape of the merge's etl_batch (scripts/etl/import_pg.py STAGING_SQL), keyed by release and
-- position. The CHECKs are the batch validation the database does as a batch lands; the ETL adds the release's own
-- (provider, market, dataset version) in the same transaction.
CREATE TABLE IF NOT EXISTS nutrition.catalog_release_rows (
    release_id uuid NOT NULL REFERENCES nutrition.catalog_releases(id) ON DELETE CASCADE,
    batch_no integer NOT NULL CHECK (batch_no >= 0),
    ordinal integer NOT NULL CHECK (ordinal >= 0),
    provider text NOT NULL,
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 200),
    stable_id uuid NOT NULL,
    version text NOT NULL,
    source_url text NOT NULL,
    license text NOT NULL,
    checksum bytea NOT NULL CHECK (octet_length(checksum) = 32),
    source_updated_at timestamptz,
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 500),
    brand text NOT NULL,
    food_type text NOT NULL,
    quality text NOT NULL,
    normalized_brand text NOT NULL,
    completeness smallint NOT NULL,
    markets text[] NOT NULL CHECK (cardinality(markets) > 0),
    gtin text CHECK (gtin ~ '^[0-9]{14}$'),
    names jsonb NOT NULL CHECK (jsonb_typeof(names) = 'array' AND jsonb_array_length(names) > 0),
    nutrients jsonb NOT NULL CHECK (jsonb_typeof(nutrients) = 'array' AND jsonb_array_length(nutrients) > 0),
    category text NOT NULL,
    confidence numeric NOT NULL,
    score_profile jsonb NOT NULL,
    portions jsonb NOT NULL CHECK (jsonb_typeof(portions) = 'array'),
    is_canonical_staple boolean NOT NULL,
    canonical_group_key text,
    food_form text,
    subtitles jsonb NOT NULL,
    attribution text,
    density_g_ml numeric,
    revision text NOT NULL,
    modifications text[] NOT NULL,
    package_quantity numeric,
    package_unit text,
    variant text,
    -- For the change history (0129 nutrition.food_changes): the parts an update changes, as the comparison read
    -- them, and the market. Then the comparison's class of the row (NULL: staged without a comparison).
    changes text[] CHECK (changes IS NULL OR (cardinality(changes) <= 9 AND changes <@ ARRAY['nutrients',
        'formulation', 'pack_size', 'variant', 'form', 'name', 'brand', 'markets', 'other']::text[])),
    change_market text CHECK (change_market ~ '^[A-Z]{2}$'),
    compared text CHECK (compared IN ('added', 'updated', 'unchanged')),
    PRIMARY KEY (release_id, batch_no, ordinal)
);
-- A row by its code: the content a later release refers to (catalog_release_seen.from_release) and a rollback joins.
CREATE INDEX IF NOT EXISTS nutrition_catalog_release_rows_code
    ON nutrition.catalog_release_rows (release_id, external_id);

-- The codes a release read, accepted and did not stage: unchanged (or held back by the comparison), so the promote
-- records them as seen without rewriting them. `checksum` is the catalog's at staging (NULL: not in the catalog);
-- `from_release` the release whose staged row holds that content (NULL: none kept, e.g. a held-back change). Codes,
-- checksums and release IDs only, no row data.
CREATE TABLE IF NOT EXISTS nutrition.catalog_release_seen (
    release_id uuid NOT NULL REFERENCES nutrition.catalog_releases(id) ON DELETE CASCADE,
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 200),
    checksum bytea CHECK (octet_length(checksum) = 32),
    from_release uuid REFERENCES nutrition.catalog_releases(id) ON DELETE SET NULL,
    PRIMARY KEY (release_id, external_id)
);
-- The purge keeps a staged row while a kept release refers to it.
CREATE INDEX IF NOT EXISTS nutrition_catalog_release_seen_from
    ON nutrition.catalog_release_seen (from_release, external_id) WHERE from_release IS NOT NULL;

-- The review rows of a release: they reach nutrition.import_review only with the promotion.
CREATE TABLE IF NOT EXISTS nutrition.catalog_release_reviews (
    release_id uuid NOT NULL REFERENCES nutrition.catalog_releases(id) ON DELETE CASCADE,
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 200),
    reason text NOT NULL CHECK (reason ~ '^[a-z0-9_]{1,64}$'),
    fields jsonb NOT NULL CHECK (jsonb_typeof(fields) = 'object' AND pg_column_size(fields) <= 8192),
    PRIMARY KEY (release_id, external_id, reason)
);

-- The source codes a release read in its market but rejected (contradictory or incomplete data). The promotion
-- hands them to 0129's etl_mark_rejected, so their retirement says `rejected`, not `not_sold`; a rollback to the
-- release hands them over again. Codes only, no row data.
CREATE TABLE IF NOT EXISTS nutrition.catalog_release_rejected (
    release_id uuid NOT NULL REFERENCES nutrition.catalog_releases(id) ON DELETE CASCADE,
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 200),
    PRIMARY KEY (release_id, external_id)
);

ALTER TABLE nutrition.catalog_releases ENABLE ROW LEVEL SECURITY;
ALTER TABLE nutrition.catalog_release_rows ENABLE ROW LEVEL SECURITY;
ALTER TABLE nutrition.catalog_release_reviews ENABLE ROW LEVEL SECURITY;
ALTER TABLE nutrition.catalog_release_rejected ENABLE ROW LEVEL SECURITY;
ALTER TABLE nutrition.catalog_release_seen ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON nutrition.catalog_releases, nutrition.catalog_release_rows, nutrition.catalog_release_reviews,
    nutrition.catalog_release_rejected, nutrition.catalog_release_seen FROM PUBLIC;
GRANT SELECT, INSERT ON nutrition.catalog_releases TO ryft_nutrition_etl;
GRANT UPDATE (manifest_sha256, state, rows_read, batches_done, staged_rows, read_digest, tally, counts, comparison,
              reason, lease_id, lease_until, lease_holder, updated_at, validated_at, promoted_at, superseded_at,
              rows_purged_at)
    ON nutrition.catalog_releases TO ryft_nutrition_etl;
GRANT SELECT, INSERT, DELETE ON nutrition.catalog_release_rows, nutrition.catalog_release_reviews,
    nutrition.catalog_release_rejected, nutrition.catalog_release_seen TO ryft_nutrition_etl;
-- A product's review row of a release holds the newest fields its staging read (an upsert, as import_review does).
GRANT UPDATE (fields) ON nutrition.catalog_release_reviews TO ryft_nutrition_etl;
DROP POLICY IF EXISTS etl_releases ON nutrition.catalog_releases;
CREATE POLICY etl_releases ON nutrition.catalog_releases FOR ALL TO ryft_nutrition_etl USING (true) WITH CHECK (true);
DROP POLICY IF EXISTS etl_release_rows ON nutrition.catalog_release_rows;
CREATE POLICY etl_release_rows ON nutrition.catalog_release_rows FOR ALL TO ryft_nutrition_etl
    USING (true) WITH CHECK (true);
DROP POLICY IF EXISTS etl_release_reviews ON nutrition.catalog_release_reviews;
CREATE POLICY etl_release_reviews ON nutrition.catalog_release_reviews FOR ALL TO ryft_nutrition_etl
    USING (true) WITH CHECK (true);
DROP POLICY IF EXISTS etl_release_rejected ON nutrition.catalog_release_rejected;
CREATE POLICY etl_release_rejected ON nutrition.catalog_release_rejected FOR ALL TO ryft_nutrition_etl
    USING (true) WITH CHECK (true);
DROP POLICY IF EXISTS etl_release_seen ON nutrition.catalog_release_seen;
CREATE POLICY etl_release_seen ON nutrition.catalog_release_seen FOR ALL TO ryft_nutrition_etl
    USING (true) WITH CHECK (true);

-- 5. Review rows of one provider not seen for p_days days (a reason that no longer holds, or a product gone). The
-- floor keeps a typo from emptying the queue: below 30 days the function refuses and deletes nothing. The scope is
-- the provider, every market: import_review has no market column, and a review row's last_seen_at is renewed by
-- any market's promotion that still reports it, so a DE promote also purges rows only an AT run had reported (once
-- they are p_days old).
CREATE OR REPLACE FUNCTION nutrition.etl_purge_reviews(p_provider text, p_days integer) RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_deleted integer;
BEGIN
    IF p_provider IS NULL OR p_provider NOT IN ('off', 'usda', 'bls') THEN
        RAISE EXCEPTION 'unknown provider %', p_provider USING ERRCODE = '22023';
    END IF;
    IF p_days IS NULL OR p_days < 30 THEN
        RAISE EXCEPTION 'the review window is at least 30 days, not %', p_days USING ERRCODE = '22023';
    END IF;
    DELETE FROM nutrition.import_review
    WHERE provider = p_provider AND last_seen_at < now() - make_interval(days => p_days);
    GET DIAGNOSTICS v_deleted = ROW_COUNT;
    RETURN v_deleted;
END
$$;
REVOKE ALL ON FUNCTION nutrition.etl_purge_reviews(text, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.etl_purge_reviews(text, integer) TO ryft_nutrition_etl;
