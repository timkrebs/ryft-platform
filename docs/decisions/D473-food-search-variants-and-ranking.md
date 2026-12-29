## D473 — Food search for Germany: spelling variants, plain foods before dishes, no API cache (2026-12-28)

**Status: proposed.** The owner decides; each point can be reversed on its own.

1. **Spelling variants are handled when the query is read, not stored in the data** (PR #505). A one-way table
   (brokkoli→broccoli, jogurt→joghurt, …) and the ae/oe/ue fold fill the alias slot of `search_foods_v2`. A spelling
   variant is tried before the German–English pair, and the fold comes after it. Nothing stored changes, so no reimport
   and no production write are needed, and the variants cover every source, OFF included. Regional synonyms (Möhre,
   Karotte, Mohrrübe) stay as aliases in `bls_curation.v1.json`.
2. **Plain foods before dishes** (migration 0128). A BLS food whose code starts with X or Y is a dish. Results are
   grouped in this order: exact name matches (dishes too, so `Broccoliauflauf` finds itself first) and plain foods
   with a real match; dishes with a real match; plain fuzzy-only hits; dish fuzzy-only hits. Inside each group the
   0061 order stays as it was. Favourites and recent use do not lift a dish above plain foods. This is a deliberate
   choice for the default search, and the owner can reverse it. A name written without its spaces counts as the same
   name (`haferflocken` = `Hafer Flocken`), and a new index on that compact name serves it.
3. **The narrow search uses the names indexes.** Each names arm is its own branch, joined by `UNION`. The tsqueries
   are built from the parameters, and the function runs with `enable_seqscan=off`. On the BLS table the planner
   still scanned `food_names` with the split alone, because it costs the trigram and tsquery tests like plain
   comparisons. Which foods qualify does not change, apart from the new compact-name arm. Measured in CI on the BLS
   import, p95: the narrow search took 76.7 ms on 0061, 81.7 ms on 0128 with seq scans allowed and 31.4 ms with them
   off; the broad search 53.5 ms on 0061 and 25.3 ms on 0128. The setting can be reversed on its own with
   `ALTER FUNCTION … RESET enable_seqscan`. A later redefinition of the function must repeat it.
4. **No API cache for public candidate IDs.** Measured on the existing indexes, a barcode lookup takes 0.2 ms at p95
   and a broad search 5 ms. The one slow path was the query plan (item 3), and a cache would have hidden it.
5. **A versioned DE extract in a storage bucket is a later option, not built.** One full OFF scan takes 39 minutes to
   keep 435,010 of 4.9 M rows. A pinned, digest-checked extract per revision would let the dry run and the write read
   the same bytes.

Measurements: `docs/work/2026-12-28-food-catalog-de/report.md` (PR #505) and the CI log of the 0128 PR.
