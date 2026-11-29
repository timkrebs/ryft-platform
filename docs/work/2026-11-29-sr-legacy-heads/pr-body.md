## What
After #272's writes, SR Legacy's `portions.unmapped_head` is 1,332 (3,375 before D313). This maps the next heads (D324). Each one is decided on its own, and it changes labels only: the grams stay USDA's.

| Head (+ plural) | Kind | EN | DE |
|---|---|---|---|
| ear | count | 1 ear | 1 Kolben |
| roast | count | 1 roast | 1 Braten |
| quart | count | 1 US quart | 1 US-Quart. Named, not converted: SR Legacy uses the quart for liquids (946 ml) and for berries (a dry quart is 1,101 ml). |
| inch | mass | grams, like `cubic inch` ("1 inch cube" is a length, not an amount) | grams |

Also: #272's Foundation expectation is corrected. 0 inserted / 40 updated / 379 unchanged is right. The merge is keyed by FDC ID and the checksum leaves out the release, so every accepted ID was already in the catalogue. 498 was `processed`, 419 `accepted`. STATUS, the ETL README, D324 and the archived #272 body are fixed, and STATUS has a read-only query that shows which ZIP each stored Foundation row came from.

## Expected count
SR Legacy `unmapped_head` = 1,332 minus the counts of ear/ears, roast/roasts, quart/quarts and inch/inches in `../docs/work/2026-11-29-etl/sr-legacy-unmapped-heads.json`. This session could not read that file or download SR Legacy, so there is no local number. The next dry run confirms it.

## Tests
`tests/test_followups.py` (29, stdlib, run locally) covers:
- German labels for the new heads
- inch in grams, with `cubic inch` still winning
- the unmapped tally
- no false matches ("roasted", "earth", "quartered")

`tests/test_etl.py`'s pinned `UNITS` table gains the four rows (CI only, needs duckdb).

## On merge
`deploy.yml` runs as usual for main: the migrate job (nothing new) and the services, rolled with unchanged backend code. No site job (`web/` is unchanged). The ETL image is **not** published.

Nothing for you to run now. The heads ship with the next `publish_nutrition_etl` image. That image's SR Legacy and Foundation writes show the relabelled foods as `updated`, and portion IDs do not move.
