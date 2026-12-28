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
