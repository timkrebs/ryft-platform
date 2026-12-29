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
