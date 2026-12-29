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

### Search and cache (PR C)
(added by PR C)
