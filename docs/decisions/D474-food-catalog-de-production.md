## D474 — The food catalog for Germany in production: OFF DE, identity, storage path, operations (2026-12-28)

**Status: proposed.** The owner approves before any production import, bucket or switch. Each point can be reversed
on its own. Builds on D473 (#505, #507).

### Data and identity (PR A, migration 0129)
1. **OFF for Germany = sold in Germany:** `countries_tags` contains `en:germany`, not the EAN prefix 400–440. A write
   reads one pinned Hugging Face revision (`--off-revision <sha>`), never "latest", and only the Parquet columns it
   needs.
2. **A market run touches only its market.** After a complete, validated OFF DE run, an OFF product no longer sold in
   Germany loses `DE` (and its DE barcode rows); it becomes inactive only when no market is left. A product the run
   read but rejected (contradictory or incomplete label) leaves `DE` too, since such data never stays in the catalog,
   but its retirement is recorded as `rejected`, not `not_sold`. The share guard counts both together, is at most 0.5
   (capped in the database), and is printed by every market run, the dry run included. A partial run (`--limit`)
   retires nothing. Other markets, other providers, custom foods and meal items are out of scope by the functions'
   predicates; nothing is deleted, every retirement is recorded and restorable. A returning product becomes active
   again only when a retirement made it inactive (DE, then AT, then DE again works); a food deactivated any other way
   stays inactive. The ETL role still has no UPDATE on `foods.status`.
3. **Quality before coverage:** unknown nutrients stay absent (never 0); raw, cooked, dry and prepared stay separate
   foods (whole words of the name, not the brand's); g↔ml only for drinks (a 100 ml basis or a drink tag) with a
   label that gives mass and volume of the same pack, never from "ergibt"/"für"/"makes"/"zubereitet" or a multipack,
   and an OFF-only food takes each release's value; contradictory or basis-unclear rows go to
   `nutrition.import_review` with a reason code (catalog data only, no account data, not readable by the API). A
   product with no nutrition data is counted (`no_nutrition_data`), not queued.
4. **GTIN:** text, 8/12/13/14 digits with check digit, normal form 14 digits with leading zeros kept. Python
   (`transform.gtin`) and Go (`nutrition.GTIN`) read one test table (`scripts/etl/tests/gtin_cases.json`).
5. **Same code, different products are never merged:** all are kept, their barcode rows in a market where several
   active products share the GTIN are marked `conflict`, and the lookup returns every match with `conflicted=true`
   (unchanged meaning).
6. **Provenance:** every source row carries provider, external ID, revision, licence, attribution and our
   modifications (closed vocabulary). The supported export path is `nutrition.public_catalog_export` (ETL role only,
   caller's rights with a security barrier): public foods with redistributable licences and an attribution, only
   when every source of the food is exportable; no custom foods, submissions, review rows or account data.
7. **A comparison before every write.** Every write and every dry run with a database compares the source with the
   catalog first, read-only, and sorts each food into one of five classes:
   - `added`;
   - `updated`, with the changed parts (nutrients, pack size, variant, form, name, brand, markets);
   - `unchanged`;
   - `held_back`, with a reason;
   - `deactivated`.

   There is one JSON summary per source and market, and `--compare-out` gives one sorted line per food, the same
   for the same catalog. `comparison.compare_release` is the entry point for the release path. BLS and USDA never
   deactivate: a row missing from the source, or rejected by today's rules, is held back and stays as it is. A
   shared GTIN is flagged on the item and still written (point 5). It is not held back.
8. **Change history:** the merge writes `nutrition.food_changes`, one row per updated source and dataset version. It
   holds the parts, the revisions, and old and new pack size, variant and kcal, all catalog data. The run's summary
   counts new brands and new private labels.
9. **Review:** `scripts/etl/review.py` (`list`, `show`, `decide`, `release --apply`) covers 8 kinds: contradictory,
   GTIN conflict, implausible kcal, reference amount, changed product, outdated, missing variant and duplicate.
   Decisions live in `nutrition.review_decisions`: accept, reject or hold, a note without personal data, the revision,
   and when the decision was made and released, but no operator identity. Only two SECURITY DEFINER functions write
   them. A released reject inactivates a public ETL-only food and keeps the product out of every later run. A
   returning product does not bring it back. An OFF change of the same transform that moves kcal by more than 30 %
   and more than 20 kcal per 100, moves the basis, or changes a stated pack size, variant or form waits for a
   released accept of that revision.
10. **Unresolved is never verified:** triggers on `foods` and `nutrient_values` refuse `quality='verified'` while
    the food has an open barcode conflict, an undecided review row or a held or unreleased decision. A conflict or
    review row that opens later sets a verified food back to `source_reported`. The test is
    `scripts/etl/tests/test_conditions.py`, which also pins stable IDs, favourites, portions and meal snapshots, the
    untouched private foods, DE not touching AT, and "every changed row is in the comparison".

### Operations and storage (PR B, migration 0130)
1. **A release is the unit of change.** `nutrition.catalog_releases` holds one row per (provider, market, revision,
   input SHA-256) with its state (`staging` → `validated` → `active` → `superseded`, or `failed`, `rolled_back`),
   row counts, the read digest and the manifest digest. Batches land in `nutrition.catalog_release_rows` (the codes
   read but rejected in `catalog_release_rejected`) and are checked as they land; a bad batch (a check or a value
   its type refuses) fails the release. Promotion is one transaction under a transaction-level advisory lock: the
   merge, 0129's seen and rejected rows and market retirement, the reviews, `active`, the previous one `superseded`.
   A failed or stopped run never reaches the catalog. **It is the only OFF write:** an OFF `--write` without
   `--market`, and every `--source all --write`, is refused; USDA and BLS are written on their own.
2. **One running release per provider and market, enforced by the database**: a partial unique index over the open
   states, plus a row lease (600 s, renewed per batch) so a dead run's release can be taken over after it expires.
   No session-level advisory lock (it would not survive the Supabase pooler). A held lease is refused with its expiry.
   The lease records its holder, the Cloud Run execution and task (`lease_holder`, `CLOUD_RUN_EXECUTION/
   CLOUD_RUN_TASK_INDEX`): Cloud Run's retry of a dead attempt (`max_retries = 1`) is the same holder and takes the
   live lease over at once, because Cloud Run starts it only after the attempt ended; any other run waits for the
   expiry. The lease is renewed per batch, not on a timer: a batch is matched by lease id, so an expired lease stays
   the run's until another run takes it, and then the slow run stops at its next batch.
3. **Resume by identity.** A rerun with the same revision and input SHA-256 continues after the last staged batch and
   checks a digest over the skipped rows' codes. Another input for an open release is refused; `--new-release`
   abandons it explicitly. A replay of the active identity is `unchanged`, a no-op. A replay of a superseded
   identity is refused and points to `--rollback` (staged again it would mix two revisions); `--new-release` stages it
   anyway, on purpose only.
4. **Rollback is a promote of the kept release.** The active release and the newest superseded one keep their staged
   rows and rejected codes (older ones are purged at each promote); `--rollback` re-merges the kept rows in one
   transaction, with the newer-source conflict rule switched off for that transaction only (`ryft.etl_rollback`).
   One step back only; the review queue is not rewound, so a release's staged review rows are deleted at its own
   promote. **The first release has no kept predecessor: its way back is a catalog-only dump (or a database
   backup).** A market's first promotion is refused unless it names one taken just before (`--first-release-backup
   dump-sha256:<sha256>`, or a Supabase backup ID or PITR timestamp, recorded in the release's counts). The dump
   (`scripts/etl/catalog_dump.sql`) holds the public rows of the catalog tables only, never a custom food's, a meal's
   or a favourite's (custom foods share `nutrition.foods`, so not a whole-table `pg_dump`), and is taken on demand
   on any plan. It is a last resort: it is never reloaded as a whole (meal items and favourites reference public
   foods and portions), only public rows are replaced in place by a reviewed one-off; fixing forward and, from the
   second release on, `--rollback` come first. We chose this over a baseline release (a snapshot of the market's
   current OFF rows in the staged shape) because rebuilding the merge's input from the catalog tables is a second
   transform that could drift from the real one, for a single use; a backup restore rewinds the whole database and
   is the owner's call.
5. **Guards before and at the promote.** The input digest is checked before any write: for a local file or a storage
   extract it is the SHA-256 of the bytes read; for the upstream Parquet it is the one Hugging Face reports at the
   pinned revision, so there the guarantee is the immutable revision. Validation refuses a review share above 0.7
   (DE measured 0.597) and a staged count different from the accepted count; the promote keeps 0129's retire-share
   guard (default 0.2, never above 0.5, rejected and not sold together) and leaves the release `validated` when it
   trips. A market write must be complete (`--full`) and pinned (`--off-revision`, `--input-sha256`); in production
   the owner approves the promote (`--stage-only`, then `--promote`).
6. **Review-queue retention: 90 days** since last seen, purged at each promote by `nutrition.etl_purge_reviews`
   (SECURITY DEFINER, ETL role only, refuses under 30 days), per provider across every market (the queue has no
   market column). The rows are catalog data, not account data; 90 days covers three monthly revisions.
7. **Extract storage is optional and off by default.** With `RYFT_ETL_STORAGE=supabase` the projected extract and its
   manifest go to a private Supabase Storage bucket over its S3 endpoint (SigV4 on the stdlib, no new dependency,
   redirects refused), with an S3 key from Secret Manager (`nutrition-etl-storage`, pinned version). The manifest is
   checked before any upload and before any read, the downloaded file's SHA-256 before any write, a manifest is
   never replaced, prune deletes only the exact object a manifest names, and two revisions are kept. Its purpose is
   to fit the job's timeout and make the dry run and the write read the same bytes.
8. **No personal data in Supabase Storage on this project.** Supabase's S3 keys reach no database and no Auth, but
   within Storage they are project-wide (every bucket, read and write) and bypass Storage's row-level security, and
   there is no per-bucket key. So the ETL's key is as strong as Storage itself: Storage on this project holds
   catalog extracts only, never account, health or meal data, and the key is rotated like a service credential
   (new key, new secret version, pin moved, old key revoked, old version disabled; OPERATIONS.md). A feature that
   wants to keep personal files in Supabase Storage needs its own decision first (another project, or no S3 key).
9. **A disk stop line, and the plan first.** A market write and `--promote` read `pg_database_size` and refuse
   above `--max-db-bytes` (default 5 GiB of the Pro plan's 8 GB disk, leaving the measured 1.4 GB peak, WAL and
   vacuum slack); the size is printed before staging, after it and after the promote. `--rollback` is never refused
   for size. On a plan below Pro (Free: 500 MB) the import does not run at all (the owner reads the plan first, RB0).
10. **The schedule stays bounded; one production path.** `full_import` and `schedule_enabled` exclude each other in
   `nutrition.tf` (a monthly `--source all --full` scans every OFF market, far beyond the 1800 s timeout); a complete
   run is an explicit execution per market (staging 5400 s, to be confirmed at size). `scripts/etl/deploy_job.sh` is
   deprecated, test projects only, refuses `ryftlab-prod` and deploys the bounded dry run.
11. **Watching a run; the failure alert waits for the owner.** The job writes `etl progress` lines (counts and
   elapsed seconds only) every 25 batches and per promote step; OBSERVABILITY.md lists what to watch. A log-based
   metric of failed attempts exists with the job; its alert policy (email, warning) is prepared but off
   (`nutrition_etl.failure_alert`): on, it is a ninth condition above D441's cap of eight, which only the owner
   raises.
12. **The comparison gates every release; complete monthly, incremental by hand; the schedule prepared, paused.**
   Every market write compares each batch with the catalog before it is staged. It stages only what the merge
   changes and carries the rest by code and checksum. The release stores the comparison's summary (counts added,
   updated, unchanged, held back, deactivated, per source and market; `--status`). The promote re-checks it against
   the live catalog and refuses on any difference: each staged row's class, the carried checksums, the market's
   active foods, then the merge's outcomes and the retirement. A rollback is verified the same way: afterwards a
   fresh comparison of the previous release's input matches the one taken while it was active (tested). An
   `incremental` release (`--incremental`, part of the identity, 0130 `scope`) merges only new and changed products
   and never retires; only a complete release retires. It keeps the market's unread active codes, so a rollback to it
   restores the market its promote left. Cadence: monthly complete (report-phase2.md, Update cadence). A weekly
   incremental run would still need the monthly one for the retirement, so it adds three approvals a month and a
   one-week rollback reach for fresher new products. `nutrition_etl.release_schedule` (off by default) prepares the
   monthly stage-only run of the latest revision (`nutrition-release-de`), always created paused. Unpausing it, and
   any weekly schedule, is the owner's decision.

### Search and cache (PR C, measured at size)
Measured by `nutrition-de-report.yml` → `catalog-at-size` (run 52401915079, PR #513): BLS + OFF DE at
`027bc8b2…` through the release path, 51,114 active public foods, 96,872 name rows, 48,198 barcode rows; as
`ryft_api` in the store's transaction; 13 terms × DE/EN, 50 warm runs and 5 cold (new backend) each.
12. **D473 point 3: keep `enable_seqscan=off` in `search_foods_v2`** (no migration 0131). The planner, with the
    setting reset, does choose a names index on its own in 26 of 26 cases, but for the broad terms it then also
    scans `foods` sequentially and is about twice as slow: warm p95 Möhre 48.0 vs 22.7 ms, Müsli 57.1 vs 31.4,
    Muesli 48.3 vs 21.2, joghurt equal (≈60). Every other term is equal within 2 ms. This departs from the head
    architect's lean (drop it when the planner picks the index): the measurement decides it. Reversible on its own
    with a migration that runs `ALTER FUNCTION nutrition.search_foods_v2(text,text,text,integer,integer,text)
    RESET enable_seqscan`. Re-measure once production has real `meal_items` and `food_favorites` volumes (empty in
    the probe).
13. **No API cache.** Warm search p95 is 12–62 ms (the broad `joghurt` the slowest), cold (new backend) p95 30–89 ms;
    barcode warm p95 0.9 ms, cold 6.8 ms. A cache of public candidate IDs would save a few tens of milliseconds on
    the broad terms only, and would add an invalidation path on every catalog promote. None is built; nothing about
    queries or barcodes is logged or labelled.
14. **Base tier and Plus on the server (tested, unchanged):** search, barcode, custom food and diary work without
    Plus and without an AI consent; the photo needs `nutrition.recognition`, the diary flag, a birth year of 19+,
    Plus (`nutrition.photo = true`), the health-data consent and the AI consent. The diary has no age gate today;
    whether it should is the owner's call. An invalid barcode answers 422 without a `code`, as before.

### Catalog gaps (PR C, migration 0131)
Which unknown barcodes the catalog should gain, from real lookups, without a profile of anyone. Built, **off**: it
counts nothing until the owner meets point 23 and switches it on (OPERATIONS → Catalog gaps). Point 12 above still
holds: search needs no migration; 0131 is this section's.
15. **Only a miss, only a valid code, nothing else changes.** A `POST /v1/nutrition/foods/barcode` whose GTIN is valid
    and matched no food (no `matches`) is offered to the counter after the lookup; the answer is the same byte for byte
    whether it is counted, skipped or fails (tested), and a count waits at most 500 ms. Search, custom foods
    (`POST /foods/custom`) and every other route are untouched; `docs/API.md` is unchanged (no shape, no status, no
    header). GS1 restricted and coupon numbers (in-store and variable-measure codes carry a weight or a price) are
    never counted, and neither are special-category ranges: medicines (the German NTIN 4150 + PZN, Swiss 7680,
    French CIP 13 3400, and a GTIN-8 that is also a valid PZN8) and books and periodicals (Bookland 977, 978, 979),
    at any packaging indicator (`GapCountable`, its table test).
16. **Distinct accounts without the account: a HyperLogLog per (GTIN, calendar month, key).** 256 one-byte registers.
    The api computes HMAC-SHA256(`NUTRITION_GAP_KEY`, account id): the first 8 bits pick the register, the leading
    zeros of the next 56 plus one are the rank; the database keeps the highest rank per register. The row is
    `(gtin, month, key_id, registers)`: no account, no hash of one, no meal or diary link, no device, no address, no
    query, no time finer than the month (tested by its columns). The same account twice is one (same slot), two
    accounts are two (tested); nothing is tied to a session or a device. Stdlib only (`crypto/hmac`, `math/bits`).
17. **The registers cannot test membership without the key.** Under HMAC-SHA256, an account's (register, rank) is a
    pseudo-random function of the key: without the key, every account is equally likely to sit in any register at
    any rank, so a sketch says nothing about any given account. With the key a holder could only test a necessary
    condition (register[slot(a)] ≥ rank(a): a definite "not counted" or a weak "maybe"). The key is a Secret Manager
    secret read by api alone (`nutrition-gap-key`, prepared container, no version); the report needs no key.
    **The data is pseudonymous, not anonymous, while the key version that fed it exists.** The key holder (the
    api's runtime, whoever can read the secret) together with the database owner can often single out an account:
    compute its slot, read the raw registers (below k, point 24 (c)), and set them next to the api's access lines
    and the WAL/backups' commit times (point 24 (a)). So the sketches are personal data under the GDPR until that
    version is destroyed. **Rotate the key monthly** (a new version at the start of each calendar month, the old one
    destroyed once the api serves the new pin), so each version feeds one month's sketches and becomes anonymous as
    soon as it is gone; three months (the window) is the outer limit, not the target. Only after destruction is what
    is left anonymous. Sketches carry `key_id` (an HMAC of a fixed label, revealing nothing)
    and are never merged across keys, so a rotation under-counts and never counts an account twice (tested).
    Absent key: the counter is off.
18. **Consent, checked at the moment of counting, fail closed.** The counting statement itself
    (`nutrition.api_count_catalog_gap`, SECURITY DEFINER, `search_path = pg_catalog, pg_temp`) reads the switch and
    the account's consent in force (the newest unrevoked `health_processing` grant, the store's selection) and counts
    only when it is of `NUTRITION_GAP_MIN_POLICY_VERSION` or later; empty or malformed is nobody. A withdrawal stops it
    with the next lookup (tested); a later grant of an older text does not bring it back. The api also refuses to
    build the counter unless the text in force is of that version or later. Policy versions compare as dates (`C`
    collation). If a later text ever drops the purpose, unset the version in the same PR.
19. **The switch is the flag `nutrition.catalog_gaps`,** read in the counting statement: enabled with `rollout_pct`
    100 and an empty allow-list counts everyone with consent; absent, disabled, any other rollout or any allow-list
    (alone or next to 100) is off, for the listed accounts too (tested). There is no staged test: a sketch fed only
    by a few known accounts would pass k and protect none of them, and a check at read time could not tell such a
    month from a full one, so the check is on the write and every stored register comes from the whole population.
    Turning it off writes nothing more and deletes nothing; months go by retention only (tested). Like every flag it appears in `GET /v1/config`'s open `flags` map once created; the app ignores it.
20. **Retention: three calendar months (UTC), the current one included,** fixed in the migration.
    `nutrition.api_purge_catalog_gaps` runs in every api tick (step `catalog gap retention`, on or off, like D396's
    hydration retention) and the report reads only the window, so a missed purge never shows an older month (tested).
    **Deletion and consent withdrawal cannot remove what was already counted.** A withdrawal stops further counts
    (point 18) and an account's deletion removes the account, but neither can take its rank out of a sketch: a
    register keeps a maximum, not the accounts behind it, and without the key no one can tell which register is
    the account's. What was counted stays until its month leaves the window, at most three calendar months, plus
    the backup and PITR window (point 24 (a)). An export cannot include it either: the controller cannot attribute
    it to the requester without the key and the database together (Art. 11 GDPR; Art. 15 and 20 then do not
    reach it), and is not obliged to hold extra data to do so. The privacy text must say all of this: that counts
    made before a withdrawal or deletion are not removed, how long they remain, and why they are not part of an
    export (point 23).
21. **k-anonymity in the database, k = 5.** `nutrition.etl_catalog_gaps(k)` (ETL role only; the api can count and
    purge but read nothing, the ETL role can read the report but not the table: tested) lists a GTIN only when its
    estimated distinct accounts over the window reach k, and prints a bucket (`5-9`, `10-19`, `20-49`, `50-99`,
    `100-249`, `250-499`, `500+`), never a count, and nothing per month (a month's own sketch can be below k: a
    "months seen" could tell which month one account looked a code up, so it is not reported; the function's two
    columns are tested). k below 5 is refused. Linear counting (HLL's small-range estimator) does not overshoot a
    handful of accounts (a register collision only lowers it): four accounts are never listed, five are unless two
    share a register (pinned in Go by `TestGapEstimateCalibration`, in SQL by `TestCatalogGapReportKeepsK`). The CLI is `nutrition-import -gaps
    [-gap-k N]` (an existing admin command; no Python next to the ETL scripts). The quality metrics report
    (`scripts/etl/catalog_metrics.py`) reads the same function with k = 5 and keeps only the number of GTINs per
    bucket; with no total lookup count stored, it reports the share of unknown lookups as "not measured".
22. **Nothing in logs or labels.** The count logs nothing (its error can carry its arguments); its metric
    `ryft_nutrition_catalog_gap_total` has one closed label (`counted`, `off`, `no_consent`, `restricted`, `error`).
    `TestNutritionLookupsKeepQueriesAndBarcodesOutOfLogs` now covers a counted miss.
23. **Legal and privacy preconditions for activation (the owner's; none is met, nothing here decides them). All of
    them hold before the switch goes on; any one missing keeps it off:**
    - **Art. 9 first:** either a separate opt-in for this counting (its own consent, not the existing
      `health_processing` grant, so the version gate alone is not enough and the counting statement needs a consent
      kind of its own, a code change), or a lawyer's written view that the
      scanned products, in this context and with point 15's exclusions, are not special-category data (Art. 9 GDPR).
      Without one of the two in writing, it stays off. The legal basis under Art. 6 (legitimate interest with a
      balancing test and an objection path, or consent) is decided in the same step and recorded;
    - a DPIA screening (Art. 35) for the new processing, recorded with the decision; a full DPIA if the screening
      says so;
    - the privacy text and its `PRIVACY_POLICY_VERSION` in the same PR (web/ and `config.env`); that version is
      `NUTRITION_GAP_MIN_POLICY_VERSION`. It names the aggregate counting of unknown barcodes, its purpose (improving
      the catalog), its form (no account stored, a monthly aggregate, pseudonymous until the key version is
      destroyed, k, retention), and point 20: counts made before a withdrawal or deletion are not removed, they
      remain up to three months plus the backup window, and they are not part of an export (Art. 11). The wording
      is the owner's;
    - the records of processing (Art. 30) gain the entry before the first count;
    - no new processor: the counting runs on the existing api and database (Supabase, already a processor); no
      processor, analytics tool or third party receives the table, the sketches or the list; the list stays with
      the operator and the GTINs to import go to the ETL only;
    - retention three months, the key rotated monthly (point 17) and each old version destroyed;
    - k at least 5 for any list that leaves the operator.
24. **Residual risks, accepted for review by the owner:** (a) the database's write-ahead log, PITR and backups keep
    each sketch update with its commit time for their retention; read next to the api's access lines (account and
    time of each `/v1/nutrition` call), someone with database-level access could guess which account made which
    count without the key. Only the owner and Supabase have that access; it ends with the backup window. (b) While
    a key version exists, its holder (api's runtime, whoever can read the secret) has the weak membership test of
    point 17 against the stored months. (c) The database owner can read the raw sketches in the SQL editor, below k;
    k binds the report, not the owner. (d) The report has no month column, so it cannot reveal a single account's
    month; the per-month rows remain visible to the database owner only, as in (c). (e) A counted miss adds a database round trip of at most 500 ms to that lookup.
