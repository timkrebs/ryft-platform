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

### Operations and storage (PR B, migration 0130)
1. **A release is the unit of change.** `nutrition.catalog_releases` holds one row per (provider, market, revision,
   input SHA-256) with its state (`staging` → `validated` → `active` → `superseded`, or `failed`, `rolled_back`),
   row counts, the read digest and the manifest digest. Batches land in `nutrition.catalog_release_rows` and are
   checked as they land; a bad batch fails the release. Promotion is one transaction under a transaction-level
   advisory lock: the merge, 0129's market retirement, the reviews, `active`, the previous one `superseded`. A failed
   or stopped run never reaches the catalog.
2. **One running release per provider and market, enforced by the database**: a partial unique index over the open
   states, plus a row lease (600 s, renewed per batch) so a dead run's release can be taken over after it expires.
   No session-level advisory lock (it would not survive the Supabase pooler). A held lease is refused with its expiry.
3. **Resume by identity.** A rerun with the same revision and input SHA-256 continues after the last staged batch and
   checks a digest over the skipped rows' codes. Another input for an open release is refused; `--new-release`
   abandons it explicitly. A replay of the active identity is `unchanged`, a no-op.
4. **Rollback is a promote of the kept release.** The active release and the newest superseded one keep their staged
   rows (older ones are purged at each promote); `--rollback` re-merges the kept rows in one transaction, with the
   newer-source conflict rule switched off for that transaction only (`ryft.etl_rollback`). One step back only; the
   review queue is not rewound.
5. **Guards before and at the promote.** The input digest is checked before any write; validation refuses a review
   share above 0.7 (DE measured 0.597) and a staged count different from the accepted count; the promote keeps
   0129's retire-share guard (0.2) and leaves the release `validated` when it trips. A market write must be complete
   (`--full`) and pinned (`--off-revision`, `--input-sha256`); in production the owner approves the promote
   (`--stage-only`, then `--promote`).
6. **Review-queue retention: 90 days** since last seen, purged at each promote by `nutrition.etl_purge_reviews`
   (SECURITY DEFINER, ETL role only, refuses under 30 days). The rows are catalog data, not account data; 90 days
   covers three monthly revisions.
7. **Extract storage is optional and off by default.** With `RYFT_ETL_STORAGE=supabase` the projected extract and its
   manifest go to a private Supabase Storage bucket over its S3 endpoint (SigV4 on the stdlib, no new dependency),
   with a Storage-only S3 key from Secret Manager (`nutrition-etl-storage`, pinned version). The manifest and the
   file's SHA-256 are checked before any write, a manifest is never replaced, and two revisions are kept. Its
   purpose is to fit the job's timeout and make the dry run and the write read the same bytes.

### Search and cache (PR C)
(added by PR C)
