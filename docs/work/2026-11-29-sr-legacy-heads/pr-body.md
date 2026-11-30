## What
After #272's writes, SR Legacy's `portions.unmapped_head` is 1,332 (3,375 before D313). This maps the next heads (D325). Each one is decided on its own, and it changes labels only: the grams stay USDA's.

| Head (+ plural) | Kind | EN | DE |
|---|---|---|---|
| ear | count | 1 ear | 1 Kolben, only on corn (the description names `corn`); any other ear (pork) keeps its English source label |
| roast | count | 1 roast | 1 Braten |
| quart | count | 1 US quart | 1 US-Quart. Named, not converted: SR Legacy uses the quart for liquids (946 ml) and for berries (a dry quart is 1,101 ml). |
| inch | mass | grams, like `cubic inch` ("1 inch cube" is a length, not an amount) | grams |

**A label version for USDA.** The version becomes `py-etl4:staples3:<kind>:usda2:<sha256>` (`USDA_TRANSFORM_VERSION`, bumped with every label-table change, like BLS's `bls2`). Labels are in the checksum. Under #272's unchanged version, `merge_catalog.sql` would call every relabelled row a `conflict` and write nothing. OFF and BLS versions are unchanged.

Also: #272's Foundation expectation is corrected. 0 inserted / 40 updated / 379 unchanged is right. The merge is keyed by FDC ID and the checksum leaves out the release, so every accepted ID was already in the catalogue. 498 was `processed`, 419 `accepted`. STATUS, the ETL README, D325 and the archived #272 body are fixed, and STATUS has a read-only query that shows which ZIP each stored Foundation row came from.

## Expected count
SR Legacy `unmapped_head` = 1,332 minus the counts of ear/ears on corn foods, roast/roasts, quart/quarts and inch/inches in `../docs/work/2026-11-29-etl/sr-legacy-unmapped-heads.json`. This session could not read that file or download SR Legacy, so there is no local number. The next dry run confirms it.

## Tests
`tests/test_followups.py` (33, stdlib, run locally) covers:
- the `usda2` version and its length
- German labels for the new heads
- `ear` → `Kolben` only on corn: sweet corn gets it, raw pork ears keep "1 ear" in English (Codex round 1); `roast`, `quart`, `inch` do not depend on the food
- inch in grams, with `cubic inch` still winning
- the unmapped tally
- no false matches ("roasted", "earth", "quartered")

`tests/test_etl.py`'s pinned `UNITS` table gains the four rows (CI only, needs duckdb).

## On merge
`deploy.yml` runs as usual for main: the migrate job (nothing new) and the services, rolled with unchanged backend code. No site job (`web/` is unchanged). The ETL image is **not** published.

Nothing for you to run now. The heads ship with the next `publish_nutrition_etl` image. With that image, the dry run's version starts with `py-etl4:staples3:sr-legacy:usda2:` (`infra/gcp/README.md` updated). Its SR Legacy and Foundation writes show the relabelled foods as `updated` and the rest as `unchanged`, with 0 `conflict`. Portion IDs do not move. Never run an older image's write after a newer one: it would put the old labels back (D325, accepted risk).
