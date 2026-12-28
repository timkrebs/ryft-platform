## D474 — The food catalog for Germany in production: OFF DE, identity, storage path, operations (2026-12-28)

**Status: proposed.** The owner approves before any production import, bucket or switch. Each point can be reversed
on its own. Builds on D473 (#505, #507).

### Data and identity (PR A, migration 0129)
1. **OFF for Germany = sold in Germany:** `countries_tags` contains `en:germany`, not the EAN prefix 400–440. A write
   reads one pinned Hugging Face revision (`--off-revision <sha>`), never "latest", and only the Parquet columns it
   needs.
2. **A market run touches only its market.** After a complete, validated OFF DE run, an OFF product no longer sold in
   Germany loses `DE` (and its DE barcode rows); it becomes inactive only when no market is left. A partial run
   (`--limit`) retires nothing. Other markets, other providers, custom foods and meal items are out of scope by the
   functions' predicates; nothing is deleted, every retirement is recorded and restorable. The ETL role still has no
   UPDATE on `foods.status`.
3. **Quality before coverage:** unknown nutrients stay absent (never 0); raw, cooked, dry and prepared stay separate
   foods; g↔ml only with an evidenced conversion; contradictory or basis-unclear rows go to `nutrition.import_review`
   with a reason code (catalog data only, no account data, not readable by the API).
4. **GTIN:** text, 8/12/13/14 digits with check digit, normal form 14 digits with leading zeros kept. Python
   (`transform.gtin`) and Go (`nutrition.GTIN`) read one test table (`scripts/etl/tests/gtin_cases.json`).
5. **Same code, different products are never merged:** all are kept, their barcode rows are marked `conflict`, and the
   lookup returns every match with `conflicted=true` (unchanged meaning).
6. **Provenance:** every source row carries provider, external ID, revision, licence, attribution and our
   modifications (closed vocabulary). The public export path is `nutrition.public_catalog_export` (ETL role only):
   public foods with redistributable licences, no custom foods, submissions, review rows or account data.

### Operations and storage (PR B, migration 0130)
(added by PR B)

### Search and cache (PR C)
(added by PR C)
