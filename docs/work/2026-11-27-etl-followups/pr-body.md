Follow-ups to the full BLS import (`nutrition-etl-job-4r7vd`, image `sha256:d56ac763…`) and portions v2. D313 and D318 (Codex's review). Findings and reviews are in `docs/work/2026-11-27-etl-followups/`.

## What changes
- **BLS rejects (`bls2`).** BLS energy (`ENERCC`) counts fibre at 2 kcal/g (EU 1169/2011, Annex XIV), and BLS `CHO` doesn't include fibre. The data is right; the rule was wrong. For BLS rows only, the Atwater check now adds fibre × 2 and accepts within 30 % or within 2 kcal (BLS rounds kcal). Since D318 the 105 g mass guard also counts fibre for BLS, on every path. That rejects rows like carbohydrate 95 g + fibre 14 g at 550 kcal, which the fibre term would otherwise have admitted.

  | | before | after |
  |---|---|---|
  | accepted | 7,026 | 7,104 |
  | rejected | 94 | 16 |
  | skipped | 20 | 20 |

  - 72 of the 79 recovered rows are fibre-rich vegetables, fruit and mushrooms (Grünkohl, Artischocke, Himbeere, Morchel, …) that fall inside 30 % once fibre counts.
  - The other 7 are near-zero drinks (coffee, tea), which pass on the 2 kcal floor.
  - Still rejected, on purpose: 6 organic acids and 6 polyols/sweeteners (the extract has no `OA`/polyol columns), and 3 additives with no fat value.
  - Newly rejected: H764400 Sojamehl vollfett, 107.8 g of macros plus fibre (and 4.9 g of water) per 100 g, now `macro_mass_exceeds_105_g`. It is the only previously accepted row that changes. Its copy from the earlier write stays in the catalog unchanged.
  - The 20 skipped are the curated USDA twins (D296), by design.
- **Writes are pinned to the dry run (D318).** A write of an official USDA download needs the dry run's `sha256` as `--foundation-sha256` or `--sr-legacy-sha256`. The pin is checked on the downloaded bytes before extraction; a mismatch fails at once, so rerun the dry run. A ZIP whose `FoodData_Central_<kind>_csv_<date>` folder names an older date than the release is stale and retried.
- **Stage first, OFF last (D318).** Every selected source is staged and checked before the first batch. The USDA kinds, BLS and OFF are then processed in that order, so a Foundation failure under `--source all --write` commits nothing.
- **The job's default execution is a dry run (Terraform).** The default args drop `--write`, so `gcloud run jobs execute nutrition-etl-job` without `--args`, and the monthly schedule, print digests and counts. Every write is explicit, per source.
- **Superseded Foundation foods (mechanism, empty list).** `foundation_superseded.v1.json` lists reviewed predecessor→successor FDC IDs. An entry applies only on a `--full`, pinned official Foundation release whose rows contain the successor and not the predecessor. It sets the old food `inactive`: it leaves search and favorites, and logged meals are untouched. Migration **0074** grants the ETL role `UPDATE (status)`. The list itself is a later ticket (diff the two releases by NDB number; no network here), so today nothing is retired.
- **Portions.** Salatgurke (168409) gets ½ Gurke = 200 g and Naturjoghurt (171284) gets 1 Becher = 150 g, both via a new curated kind `preset_grams`. Both are the default and sort first. SR Legacy has no fitting measure; the values are documented typical German sizes. Staples version 3.
- **Foundation release.** On a stale ZIP, `stage_usda` used to fall back to the previous release (#240), so the write read 2026-04-30 (469 rows) after the dry run read 2026-10-29 (498). Now it makes three attempts on the newest release, each with a fresh query parameter and `no-cache` headers, and then fails naming the release. It never imports an older one. Under `--source all` that failure ends the run before anything is written (D318).
- **German labels.** About 40 more SR Legacy head words and 11 qualifiers are mapped. The USDA summary gains `unmapped_heads` (the top 25 with counts). There is no local before/after count: no USDA sample is committed and there was no network. The dry run below gives the count.

## Tests
- Passed locally (stdlib only):
  - `scripts/etl/tests/test_followups.py`, 25 tests: the real-CSV counts, Codex's mass case, the 105 g boundary, the floor and fibre cases, USDA unaffected, the presets, the heads.
  - `test_superseded.py`, list validation and plan; its DB tests skip locally.
- CI is the first run for `test_etl.py`, `test_bls.py` and `test_staging.py`, which need httpx, duckdb and psycopg. `test_staging.py` covers the digest pin, the folder check and the order. It includes Codex's regression: Foundation exhausting its retries in an all-source write commits no batch and never reads OFF. The superseded DB tests (retire, rerun, SR Legacy ID, skipped predecessor, owned food) also run in CI.
- Reviews: code-reviewer three passes (two blockers in new tests, fixed and re-verified), security-privacy-reviewer (no blocker; the grant only reaches unowned catalog foods).

## On merge (`deploy.yml`)
- The usual push run: the five service images are built and scanned, and the migrate job applies **0074** (a column grant to `ryft_nutrition_etl`, no data change).
- Services roll in the order scoring, notify, ingest, api, with unchanged backend code, then `smoke-prod`.
- The site is not redeployed (`web/` is unchanged).
- **The ETL image is not published by the merge.**

## For you, in order (a new image and a tfvars digest are needed)
1. Publish the ETL image from main, then take the digest from the run's **Nutrition ETL image** summary:
   ```bash
   gh workflow run deploy.yml --ref main -f publish_nutrition_etl=true
   gh run list --workflow deploy.yml --event workflow_dispatch --limit 1
   ```
2. In the local `infra/gcp/terraform.tfvars`, set `nutrition_etl.image_digest = "sha256:<new digest>"` and keep the other fields. Then plan and apply. The plan should change only `google_cloud_run_v2_job.nutrition_etl`, in place: its image, and its args lose `--write`.
   ```bash
   terraform -chdir=infra/gcp plan -out=nutrition-etl-followups.tfplan
   terraform -chdir=infra/gcp apply nutrition-etl-followups.tfplan
   ```
3. Dry runs:
   ```bash
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,bls,--full
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,foundation,--full
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,sr-legacy,--limit,10000
   ```
   Note each USDA line's `sha256`; the writes need it.
   - **BLS:** processed 7,140, accepted 7,104, rejected 16 (12 `atwater_deviation`, 3 `missing_or_invalid_macro`, 1 `macro_mass_exceeds_105_g`), skipped 20. The version is `py-etl4:bls_4_0:staples3:<digest>`.
   - **Foundation:** `source_release` 2026-10-29, about 498 accepted, `superseded.listed` 0. If it fails with `still incomplete` or `stale (folder names …)` after 3 attempts, USDA is serving a stale ZIP. Rerun later, and don't write.
   - **SR Legacy:**
     - The version starts with `py-etl4:staples3:sr-legacy:`, and about 7,793 are accepted.
     - `staples.description_mismatch` and `staples.unmatched` are empty, and `portions.raw_marker` is 0.
     - `portions.unmapped_head` is well below the earlier 3,375. Please send back that line with `unmapped_heads` for the next pass.
4. Writes, only if the dry runs match, with the dry runs' digests:
   ```bash
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,bls,--full,--write
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,foundation,--full,--write,--foundation-sha256,<sha256 from the Foundation dry run>
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,sr-legacy,--limit,10000,--write,--sr-legacy-sha256,<sha256 from the SR Legacy dry run>
   ```
   A USDA write without its digest, or with a digest that no longer matches what USDA serves, refuses before writing anything. If that happens, rerun the dry run. What to expect (the row checksum excludes the version, so only changed content is `updated`):
   - **BLS:** 79 `inserted`, 7,025 `unchanged`, 0 `conflict`. H764400 is rejected, so its catalog row is not touched.
   - **Foundation** (moving from the 2026-04-30 rows): at least 29 `inserted`, the rest `updated` or `unchanged`, 0 `conflict`, `superseded.retired` 0. Foods whose FDC IDs USDA replaced stay next to their successors until the reviewed list lands (a later ticket).
   - **SR Legacy:** the two preset foods and the relabelled foods are `updated`, the rest `unchanged`, 0 `conflict`.
   - A rerun of any write gives `unchanged`.

Keep `schedule_enabled` as it is. A scheduled run is now a dry run either way.

Rollback: revert, pin the previous digest `sha256:d56ac763…` in `terraform.tfvars`, and plan and apply (the revert also restores `--write` in the job's args). Imported rows stay. The 0074 grant can stay.
