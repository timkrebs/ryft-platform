# Food catalog DE, phase 2: report

## BLS pre-check

Checked on 2026-12-28 against the committed extract, in a local run with no database. The test
`scripts/etl/tests/test_bls_precheck.py` pins every number below and needs only the standard library, so it runs in
CI's ETL step and on any checkout.

| | |
|---|---|
| Source | BLS 4.0 (`BLS_4_0_Daten_2025_DE.xlsx`, sha256 `524bbefe25b691f5cb3de7a9f3e27fa2967aebfeabf217d99414ba7806e78c60`) |
| Extract | `scripts/etl/data/bls_4_0.csv`, sha256 `6c1dc665f0542ed82f785747bff5ef5fe89c195dcd875fdede616d1278045ba9`, converter version 2, 7,140 rows written |
| Transform | `bls2` (D313 energy rule), staples version 3 |
| Processed | **7,140** |
| Accepted | **7,104** |
| Skipped | **20**: the curated twins of USDA staples (`bls_curation.v1.json`). The staple serves them, so they are not rejections. |
| Rejected | **16**: 12 `atwater_deviation`, 3 `missing_or_invalid_macro`, 1 `macro_mass_exceeds_105_g` (H764400, Sojamehl vollfett: 107.8 g of protein, fat, carbohydrate and fibre) |

The counts add up: 7,140 = 7,104 + 20 + 16. Verdict: **as expected**. The extract matches its manifest
(`transform.verify_bls_extract`), and the counts are the ones the brief names.

The README's older "7,105 / 15" was the D313 state. Since then the BLS mass guard counts the fibre (BLS
carbohydrate excludes it), which rejects H764400. The README now gives both states.

What the phase 2 changes do to BLS: nothing. The new contradiction checks (sugars over carbohydrates, saturated over
total fat, kJ/kcal mismatch, basis) run on OFF rows only. BLS rows gain provenance (`revision` = the BLS input digest,
`modifications`) and nothing else. Of the 16 rejections, the 13 contradictions (12 Atwater, 1 mass) go to the review
queue `nutrition.import_review` on a BLS write. The 3 rows without a fat value are incomplete, so they are counted but
not queued.

## At size: BLS + OFF DE through the release path (CI run 52401915079, PR #513, head 9089534a)
Throwaway Postgres 17 on a GitHub runner; OFF revision `027bc8b255e09b1a22b8eee0955b1d0065bae507`, downloaded once
and checked against its LFS SHA-256; the real CLI (`--publish-extract`, `--write --stage-only`, `--promote`).
Full tables: the job summary and the `catalog-at-size` artifact of that run.

### Counts
- **BLS:** processed 7,140, accepted 7,104, skipped 20, rejected 16 (Atwater 12, macro missing 3, mass 1); review 13.
- **OFF DE:** processed 434,169 (sold in DE; 841 fewer than phase 1's 435,010: the length prefilter now runs
  before counting), **accepted 44,010**, rejected 390,159. Of the accepted: brands 32,976, private labels 9,898
  (heuristic: Aldi 944, K-Classic 841, dm Bio 810, ja! 760, Edeka 742, Lidl 604, Rewe 482, Gut & Günstig 422, …),
  drinks 1,785, no brand 1,136.
- **Rejection reasons:** `unverified_100g_basis` 252,280, `missing_or_invalid_macro` 114,617, `invalid_name`
  11,081, `invalid_barcode_checksum` 6,100, `energy_kj_kcal_mismatch` 4,233 (new), `atwater_deviation` 1,646,
  `no_nutrition_data` 99 (counted, not queued), `sugars_exceed_carbohydrates` 32, `energy_exceeds_950_kcal` 28,
  `saturated_fat_exceeds_fat` 22, `macro_mass_exceeds_105_g` 21. Review queue 258,262 rows (share 0.595, limit 0.7).
  Phase 1 accepted 47,011; the 3,001 fewer are the new contradiction checks (kJ/kcal above all).
- **Promote:** inserted 44,010, merge duplicates 0, retired 0 (first release), restored 0.

### Run times (runner, local download)
BLS write 23.2 s · OFF scan + extract 1 min 47.6 s · staging (with per-batch checks) 1 min 43.9 s · validation
queries 0.2 s · promote 1 min 11.8 s. Total ≈ 5 min. On Cloud Run the scan reads over HTTP ranges (no disk): phase 1
measured 39 min for that path, so the job keeps `--task-timeout=5400s`.

### Storage (measured, not projected)
- Database 13.4 MiB before → 85.7 after BLS → 341.9 after staging → **707.8 MiB after the promote**.
- Peak during the import **1.92 GiB** (database + WAL directory + temp), in the promote; WAL written 1.19 GiB; sort
  and hash spill 171.7 MiB.
- The catalog proper (nutrient_values 163.4, food_names 58.4, food_sources 32.9, foods 13.5, barcodes 10.9,
  classifications 10.5, portions 5.3 MiB) ≈ **295 MiB incl. indexes**. The rest is the review queue
  (`import_review` 137.9 MiB) and the kept release (`catalog_release_rows` 82.0, `catalog_release_reviews` 124.5,
  `catalog_release_rejected` 46.7 MiB; two releases are kept, so this roughly doubles at the second release).
- DE extract (Parquet, ZSTD, projected columns): 434,169 rows, **33.3 MiB** per revision.
- **Projection, kept apart from capacity:** after two monthly releases ≈ 1.0–1.1 GiB of database, peak during a
  promote ≈ 2.3 GiB with WAL. Production's free capacity is unknown here (8 GB disk if the project is on Pro;
  ~500 MB on Free, where the import must not run): the owner reads it (status fragment).

### Latency (as `ryft_api`, store transaction, market DE, limit 21)
| | warm p50 | warm p95 | cold p50 | cold p95 |
|---|---|---|---|---|
| search, shipped (`enable_seqscan=off`), 13 terms × DE/EN | 11.5–58.2 ms | 11.9–61.6 ms | 29.3–79.9 ms | 29.5–88.5 ms |
| search, setting reset | 11.7–56.2 ms | 11.9–59.6 ms | 29.8–78.8 ms | 31.3–89.7 ms |
| barcode, known / unknown | 0.32 / 0.27 ms | 0.89 / 0.85 ms | 6.26 / 6.24 ms | 6.76 / 6.35 ms |

Per term the reset is about twice as slow for Möhre (warm p95 48.0 vs 22.7), Müsli (57.1 vs 31.4) and Muesli
(48.3 vs 21.2), where it scans `foods` sequentially; the others are equal within 2 ms. The planner uses a names index
in 26 of 26 cases either way. Decision in D474 point 12: keep the setting, no 0131. Cold = a new backend after
`DISCARD ALL`; shared buffers and the OS cache stay warm on a runner. `meal_items` and `food_favorites` are empty
in the probe.

### Remaining data gaps
1. `unverified_100g_basis` (252,280, 58 % of the DE rows) is the coverage lever: OFF rows whose nutrient basis we
   cannot prove per 100 g/ml. Accepting them needs a rule (e.g. `nutrition_data_per` present and consistent) and the
   owner's call. It is also why the review queue is 138 MiB: queuing only contradictions, not "basis unclear", would
   cut it to ~6k rows.
2. `missing_or_invalid_macro` (114,617): no fat, carbohydrate or protein on the label data.
3. Private labels are recognised by a brand list (heuristic), not by retailer data. The sample check (300 packs,
   six chains) measures real coverage; it has not been run yet (needs the owner's store visits).
4. Licences (report.md, 6 open points) before any public export.

## BLS 7,104 vs 7,105

Today's extract accepts 7,104 rows. Production holds 7,105 BLS foods. The history explains the difference, and no
database was read to get it.

1. **D296, the first production write.** It accepted 7,026 rows under `bls1`, and H764400 (Sojamehl vollfett) was one
   of them. At that time the mass guard did not count fibre (STATUS: 7,026 accepted, 7,023 inserted plus 3 updated).
2. **#272 (D313, D318), the second write.** The energy rule moved to `bls2`, and the mass guard now counts fibre, so
   H764400 is rejected (`macro_mass_exceeds_105_g`, 107.8 g). That write gave 79 inserted and 7,025 unchanged, which
   is 7,104 accepted. The BLS path never deactivates a food, so the copy from the D296 write stayed. The #272 PR body
   and D318 both say so ("the copy written before stays in the catalog unchanged").
3. So 7,104 accepted plus H764400 makes 7,105. H764400 keeps its D296-era dataset version, because an unchanged or
   unread row keeps the version it has.

The 20 twins are not the cause. They are skipped, the stale-twin check reports all of them as `imported: false`, and
the 3 curated staples are among the 7,140 CSV rows.

**One read-only check for the owner** (99 characters, prints one count):

```bash
psql "$DATABASE_URL" -Atc "SELECT count(*) FROM nutrition.food_sources WHERE external_id='H764400'"
```

- `1`: confirmed. The extra row is H764400 from the D296 write. Nothing needs to be done. The next BLS run's
  comparison lists it as `held_back` with `rejected:macro_mass_exceeds_105_g` and `in_catalog: true`, and it stays
  active. Taking it out is a review decision (`review.py decide bls H764400 --kind contradictory --decision reject
  --note "…"`, then `review.py release --apply`), not a side effect of an import.
- `0`: refuted. The extra row is something else. The next step is a list of production BLS external IDs compared
  with the extract. That needs more than a count, so it is not this command. A BLS dry run against the database shows
  it as a `held_back` `not_in_source` item in `--compare-out`.
- Any other number cannot happen: `(provider, external_id)` is unique, and only BLS uses codes of this form.

## Update cadence: weekly incremental or monthly complete

Both read the whole DE extract. OFF publishes a full snapshot, not a delta, so both scan about 435,000 rows and
compare every accepted one with the catalog. Both stage only new and changed products: a complete release stages
its changes too and carries the rest by code. So the two cost about the same per run, one staging execution of about
5400 s (to be confirmed at size). The difference is what happens after the run.

| | Weekly incremental | Monthly complete |
|---|---|---|
| New products in the app | within a week | within a month |
| Products no longer sold, or now rejected | stay active until a complete run | leave the market (share guard 0.2) |
| Owner promotes (production) | 4 a month, each with its comparison | 1 a month |
| Rollback reach (one step back) | the week before | the month before |
| Review queue (90-day retention) | about 13 revisions in the window | 3 revisions, as D474 point 6 assumes |
| Staging time per month | about 4 × 5400 s | about 5400 s |

**Recommendation: a monthly complete release**, staged by the paused schedule (`nutrition-release-de`, the 2nd of
the month at 03:00 UTC, stage-only) and promoted by the owner after reading its comparison. A weekly incremental run
would still need a monthly complete one for the retirement, so it adds three runs and three approvals a month for
fresher new products. It also shortens the rollback reach to a week. Use `--incremental` by hand, out of cycle, when
a batch of new products is needed sooner (a new store brand, say). Revisit after three monthly releases, with the
measured staging time and the measured share of `added` per release. A weekly cadence pays only if `added` is
large and promotes are routine by then.

Not measured: how often the OFF dataset revision changes (the run pins whatever is latest), and the staging time at
size. Neither changes the recommendation. Both are inputs to the revisit.
