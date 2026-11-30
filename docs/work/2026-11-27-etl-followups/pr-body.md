Follow-ups to the full BLS import (`nutrition-etl-job-4r7vd`, image `sha256:d56ac763…`) and portions v2. D313, D318 (Codex's first review) and D323 (its second). Findings and reviews are in `docs/work/2026-11-27-etl-followups/`.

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
- **Every USDA write is pinned to its dry run (D318, D323).** A write needs the dry run's `sha256` as `--foundation-sha256` or `--sr-legacy-sha256`, for an official download and for a local ZIP alike. The pin is checked before extraction; a mismatch fails at once, so rerun the dry run. A local ZIP is copied into the run's staging directory, and that one copy is hashed, checked and extracted. A ZIP whose `FoodData_Central_<kind>_csv_<date>` folder names an older date than the release is stale and retried.
- **Everything is read before the first write (D323).** The staging phase checks the digest pins, the OFF revision, the BLS extract's hash, every USDA archive and the OFF Parquet schema, then reads, normalises and counts every USDA and BLS row in memory. Only then are batches written: the USDA kinds, BLS, then OFF (which streams). A bad later schema or row (OFF columns, an SR Legacy CSV, a BLS row) fails the run with the catalog untouched. What remains: a database error, or a failure while OFF streams, after earlier sources committed; batches are idempotent and a rerun completes them.
- **The job's default execution is a dry run (Terraform).** The default args drop `--write`, so `gcloud run jobs execute nutrition-etl-job` without `--args`, and the monthly schedule, print digests and counts. Every write is explicit, per source. **OFF is therefore written by hand from now on:** after a monthly dry run shows a new OFF revision (`infra/gcp/README.md`, Nutrition, step 5, with the SQL that shows the last imported revision).
- **No Foundation retirement (D323).** D318's retirement mechanism and its migration 0074 are removed again (the 0074 now on `main` is #276's, D320): the grant would have reached every unowned catalog food, and an inactive food breaks quantity edits and re-logging of saved items. Replaced Foundation FDC IDs stay active beside their successors. The follow-up (a restricted database function, the reviewed list, a plan for saved items) is briefed in `docs/work/2026-11-29-foundation-retirement/brief.md`.
- **Portions.** Salatgurke (168409) gets ½ Gurke = 200 g and Naturjoghurt (171284) gets 1 Becher = 150 g, both via a new curated kind `preset_grams`. Both are the default and sort first. SR Legacy has no fitting measure; the values are documented typical German sizes. Staples version 3.
- **Foundation release.** On a stale ZIP, `stage_usda` used to fall back to the previous release (#240), so the write read 2026-04-30 (469 rows) after the dry run read 2026-10-29 (498). Now it makes three attempts on the newest release, each with a fresh query parameter and `no-cache` headers, and then fails naming the release. It never imports an older one. Under `--source all` that failure ends the run before anything is written.
- **German labels.** About 40 more SR Legacy head words and 11 qualifiers are mapped. The USDA summary gains `unmapped_heads` (the top 25 with counts). There is no local before/after count: no USDA sample is committed and there was no network. The dry run below gives the count.

## Tests
- Passed locally (stdlib only): `scripts/etl/tests/test_followups.py`, 25 tests: the real-CSV counts, Codex's mass case, the 105 g boundary, the floor and fibre cases, USDA unaffected, the presets, the heads.
- CI is the first run for `test_etl.py`, `test_bls.py` and `test_staging.py`, which need httpx, duckdb and psycopg (not installed locally). `test_staging.py` covers the digest pin (local ZIPs included, and the staged copy), the folder check, the order, and D323's cases: a bad OFF schema, an unreadable SR Legacy CSV and a malformed BLS row each fail under `--source all --write` with no batch written. It keeps Codex's first regression: Foundation exhausting its retries in an all-source write commits no batch and never reads OFF.
- Reviews: code-reviewer, four passes (round 2: no blocker; its minors fixed or recorded in D323), security-privacy-reviewer on round 1.

## On merge (`deploy.yml`)
- The usual push run: the five service images are built and scanned. **No migration** (the PR has none since D323), so the migrate job applies nothing new.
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
3. Dry runs (`<row_limit>` is `nutrition_etl.row_limit` from your tfvars; use `--full` instead if `full_import = true`):
   ```bash
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,bls,--full
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,foundation,--full
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,sr-legacy,--limit,10000
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,off,--limit,<row_limit>
   ```
   Note each USDA line's `sha256` (the writes need it) and the OFF line's `version` (`py-etl4:off:<revision>`).
   - **BLS:** processed 7,140, accepted 7,104, rejected 16 (12 `atwater_deviation`, 3 `missing_or_invalid_macro`, 1 `macro_mass_exceeds_105_g`), skipped 20. The version is `py-etl4:bls_4_0:staples3:<digest>`.
   - **Foundation:** `source_release` 2026-10-29, about 498 processed (419 accepted on 2026-11-29; corrected, D325), no `superseded` key. If it fails with `still incomplete` or `stale (folder names …)` after 3 attempts, USDA is serving a stale ZIP. Rerun later, and don't write.
   - **SR Legacy:**
     - The version starts with `py-etl4:staples3:sr-legacy:`, and about 7,793 are accepted.
     - `staples.description_mismatch` and `staples.unmatched` are empty, and `portions.raw_marker` is 0.
     - `portions.unmapped_head` is well below the earlier 3,375. Please send back that line with `unmapped_heads` for the next pass.
   - **OFF:** accepted rows and a 40-hex revision. OFF's row logic is unchanged in this PR (only its schema check moved forward), so its counts are those of the last OFF run for the same revision and limit.
4. Writes, only if the dry runs match, with the dry runs' digests:
   ```bash
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,bls,--full,--write
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,foundation,--full,--write,--foundation-sha256,<sha256 from the Foundation dry run>
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,sr-legacy,--limit,10000,--write,--sr-legacy-sha256,<sha256 from the SR Legacy dry run>
   gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait --args=--source,off,--limit,<row_limit>,--write
   ```
   A USDA write without its digest, or with a digest that no longer matches what USDA serves, refuses before writing anything. If that happens, rerun the dry run. OFF has no pin: compare the OFF write line's `version` with the dry run's before trusting its counts. What to expect (the row checksum excludes the version, so only changed content is `updated`):
   - **BLS:** 79 `inserted`, 7,025 `unchanged`, 0 `conflict`. H764400 is rejected, so its catalog row is not touched.
   - **Foundation** (moving from the 2026-04-30 rows): at least 29 `inserted`, the rest `updated` or `unchanged`, 0 `conflict`. *(Wrong, D325: the 29 was a difference of processed rows. The write gave 0 inserted, 40 updated, 379 unchanged, which is correct: every accepted FDC ID was already in the catalogue.)* Foods whose FDC IDs USDA replaced stay next to their successors (D323).
   - **SR Legacy:** the two preset foods and the relabelled foods are `updated`, the rest `unchanged`, 0 `conflict`.
   - **OFF:** with the revision of the last OFF write, all `unchanged`; with a newer one, its changed products `updated` and new ones `inserted`, 0 `conflict`.
   - A rerun of any write gives `unchanged`.
5. From then on, the OFF write is yours: after each monthly dry run whose OFF line names a revision newer than the last imported one (the SQL in `infra/gcp/README.md`, Nutrition, step 5), run the OFF write of step 4.

Keep `schedule_enabled` as it is. A scheduled run is now a dry run either way.

Rollback: revert, pin the previous digest `sha256:d56ac763…` in `terraform.tfvars`, and plan and apply (the revert also restores `--write` in the job's args). Imported rows stay. There is no migration to undo.
