# Report — food catalog DE, phase 1 (2026-12-28, PR #505)

## Search: hits before/after (CI, BLS 4.0 import into a fresh database, through `POST /v1/nutrition/foods/search`)
Import: processed 7,140, accepted 7,104, rejected 16, aliases 1,558 (matches the brief's local transform).
"Before" = main's alias (DE↔EN pairs only), same database, same SQL.

| Query | Before | After | First plain | First dish (X/Y) |
|---|---|---|---|---|
| brokkoli | 0 | 21 | 1 | 5 |
| broccoli | 42 | 42 | 1 | 10 |
| moehre | 0 | 27 | 1 | 5 |
| möhre / mohre | 65 | 65 | 1 | 14 |
| karotte | 71 | 71 | 1 | 14 |
| mohrrübe / mohrrube | 63 | 63 | 1 | 14 |
| muesli | 33 | 33 | 1 | 7 |
| müsli | 19 | 19 | 1 | 2 |
| skyr | 1 | 1 | 1 | – |
| magerquark | 4 | 4 | 1 | 2 |
| haferflocken | 19 | 19 | 1 | 2 |
| haferdrink | 7 | 7 | 1 | – |
| jogurt | 54 | 60 | 3 | 1 |
| joghurt | 72 | 72 | 3 | 1 |
| spagetti | 0 | 1 | – | 1 |
| kaese | 1 | 41 | 3 | 1 |

- brokkoli finds all 21 foods whose name starts with "Broccoli" (raw, cooked, stewed, baked, frozen: separate IDs);
  broccoli's other 21 are inner-word matches (Romanesco, Quiche … mit Broccoli) that the alias slot never reaches.
- muesli (33) still reads the English names; the German Müsli rows come via the fold only where the English one
  is missing (14 only_muesli).
- **Plain before dish:** a BLS dish (X/Y) outranks the first plain food in the top 10 for 4 of 18 queries (jogurt,
  joghurt, kaese, spagetti). Haferflocken's top 5 are prepared cereals and biscuits, not plain oats. Fixing this is
  a body change of `nutrition.search_foods_v2` (demote X/Y, prefer a name whose first segment equals the query) and
  needs a migration number. Not built.

## OFF dry run DE (workflow run 52317615320, revision `027bc8b255e09b1a22b8eee0955b1d0065bae507`)
Filter: `countries_tags` contains `en:germany` (country of sale), not the EAN prefix. The full scan over HTTP range
requests took 39 min on a runner.

- Whole file 4,884,596 rows; sold in Germany **435,010** (of them 187,923 without a 400–440 prefix; 149,419
  German-prefixed rows are not sold in Germany).
- **Accepted 47,011**, rejected 387,999: `unverified_100g_basis` 258,070, `missing_or_invalid_macro` 110,380,
  `invalid_name` 11,081, `invalid_barcode_checksum` 6,100 (6,095 check digit, 4 length, 1 all zeros),
  `atwater_deviation` 1,479, `prefilter_bad_length` 841, `energy_exceeds_950_kcal` 27, `macro_mass_exceeds_105_g` 21.
  The 100 g basis rule alone drops 59 % of the German rows: the main lever for coverage, and an owner decision.
- GTINs with more than one row/match within OFF: **0** (multi-matches arise only across sources).
- Private labels (heuristic brand list): 10,360 = 22.0 % of accepted (Aldi 994, K-Classic 886, Edeka 822, dm Bio 808,
  ja! 803, Lidl 636, Rewe 505, Gut & Günstig 443, Rewe Bio 407, Rewe Beste Wahl 385, …).
- Variants (heuristic): 1,030 of 43,754 brand+name groups differ only by a variant (pack size 1,018, fat 30,
  sugar-free 6); 2,215 distinct variants in them. 1,309 accepted rows have no brand.
- Leading zeros: `code` is VARCHAR in the Parquet; 19,209 codes start with 0, `transform.gtin` keeps them all
  (0 violations); an integer cast would lose digits on all 19,209.

## Size (throwaway Postgres 17.12, real batch of 20,000 DE rows → 2,631 foods written)
- Growth 19,857,408 B incl. indexes = 7,548 B per food; WAL 12,353 B per food; temp spill 0.
- Projected to 47,011 DE foods: catalog **0.33 GiB**, import peak (WAL + staging estimate) **0.54 GiB**, together
  **0.87 GiB = 10.9 % of 8 GiB**. WAL counted as never recycled (worst case). Production's current use is the owner's
  read (command in the status fragment).

## Latency on the existing indexes (same DB, 40 runs, as `ryft_api`)
- Barcode known p95 0.18 ms, unknown 0.13 ms (`nutrition_barcodes_gtin`).
- Search broad (`joghurt`) p95 4.8 ms (names prefix/trgm/document indexes).
- Search selective (24 chars, 1 hit) p95 **26 ms**, and its inner plan used **no** names index: it grows with the
  catalog.

## Recommendation (not built)
- **API cache for public candidate IDs: not needed.** Barcode is 0.2 ms; broad search 5 ms. The one slow path is a
  plan problem (selective query without a names index), which a cache would hide, not fix: probe it at full size first.
- **Bucket for versioned DE extracts: worth it.** One full scan reads 4.9 M rows over range requests for 39 min to keep
  435 k; a pinned, digest-checked DE extract per revision makes dry run and write read the same bytes, cuts the job
  to minutes and survives Hugging Face rate limits. Its size was not measured (435 k of 4.9 M rows, projected columns only).

## Read only: photo flags
- `plus.features["nutrition.photo"]`: `deploy/run` sets no `PLUS_FEATURES`, so the compiled default applies:
  `true` = **Plus only** (`backend/internal/config/plus.go`).
- `nutrition.recognition`, `nutrition.diary_enabled`, `nutrition.enabled` live in `feature_flags` in production; the
  repo only has their seeds (recognition on at 0 %, diary off at 0 %, nutrition on at 0 %). Live values, read-only:
  `psql "$DATABASE_URL" -c "SELECT key, enabled, rollout_pct FROM feature_flags WHERE key IN ('nutrition.recognition','nutrition.diary_enabled','nutrition.enabled')"`

## Staging
No hosted staging environment exists. Only the synthetic local/CI staging (`docs/LOCAL_STAGING.md`) and
throwaway CI databases.

## Licences: open for the owner or a lawyer before public use
1. OFF (ODbL 1.0): is the public catalog a Derivative Database or a Produced Work, and how is the derivative or its
   alterations offered under §4 (share-alike)? Table separation does not decide it.
2. OFF: where the app and site show "Open Food Facts" with source and licence links (BLS has a named attribution in
   `sources[].attribution`; OFF has none in the app contract).
3. OFF Database Contents License for individual contents; product images stay out (not imported).
4. BLS (CC BY 4.0): marking of modifications (curated aliases, energy rule, normalised units) on the About/licences
   screen, wording per D296.
5. An export of the OFF-derived component that excludes private foods, submissions and health data.
6. Any live OFF barcode fallback: OFF's rate limits, client identification, disclosure of lookups.
