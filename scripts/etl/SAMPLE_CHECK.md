# Supermarket sample: `sample_check.py`

An offline tool for the owner's field sample of German supermarket packs. You record the packs in a CSV file; the
script validates it against the plan, reports coverage, and (in a real run) asks the RYFT catalog read-only (barcode,
search, detail; market `DE`, language `de`). It writes a JSON report and a short summary. Python standard library only,
no `pip install` (it imports `transform.gtin` from this folder for the GTIN rule).

## The plan

| Retailer | private label | brand |
| --- | --- | --- |
| REWE | 25 | 25 |
| EDEKA | 25 | 25 |
| Lidl | 25 | 25 |
| Aldi Nord | 25 | 25 |
| Aldi Süd | 25 | 25 |
| Kaufland | 25 | 25 |

Six retailers exactly, 12 cells, 300 products. A cell counts **unique GTINs**. These are **targets** (a plan). The tool
prints and stores them apart from what was **measured** (recorded): never one mixed number such as `24/25` or a
coverage percentage.

## In the shop

One row per pack, everything from the label. Take a photo of the nutrition table and the barcode when unsure (the
photos stay with you).

- **Date** of recording, **retailer**.
- **GTIN** (EAN) digit by digit, **with leading zeros**. Spreadsheets drop zeros: format the `gtin` column as
  **text**. A row with a wrong check digit or length is rejected, never padded or guessed.
- **Product type**: `private_label` (the retailer's own label, e.g. its house brands) or `brand`.
- **Brand** and **product name** as printed (both required; a private label has a brand name too).
- **Variant** exactly as printed: fat level, "zuckerfrei", "light", pack size.
- **kcal per 100 g or per 100 ml** from the nutrition table (not per portion, not kJ), with the reference amount and
  unit as printed.

No personal data: no names, no photos of people, no receipts, no loyalty-card or payment data, no store address
beyond the retailer.

## Columns

The first non-comment line is exactly this header (order free), UTF-8, delimiter `,` (or `--delimiter ";"` for a
German Excel export). Blank lines and lines starting with `#` are skipped.

| Column | Content | Rule (rejection reason) |
| --- | --- | --- |
| `date` | recording date | ISO `YYYY-MM-DD`, not in the future (`date_missing`, `date_invalid`) |
| `retailer` | retailer | one of `REWE`, `EDEKA`, `Lidl`, `Aldi Nord`, `Aldi Süd`, `Kaufland`; case and extra spaces do not matter, any other value is rejected (`retailer_missing`, `retailer_unknown`) |
| `gtin` | barcode as text | 8, 12, 13 or 14 digits, GS1 check digit as `transform.gtin` (the importer), not all zeros; leading zeros count (`gtin_missing`, `gtin_not_digits`, `gtin_length`, `gtin_all_zero`, `gtin_check_digit`) |
| `product_type` | private label or brand | `private_label` or `brand` (`product_type_missing`, `product_type_invalid`) |
| `brand` | brand as printed | required, up to 200 characters (`brand_missing`, `brand_too_long`) |
| `product_name` | product name as printed | required, up to 200 characters; brand + name together at most 100 characters, the API's search limit (`product_name_missing`, `product_name_too_long`, `search_text_too_long`) |
| `variant` | variant as printed | may be empty; with a comma, quote it: `"3,5 % Fett, 500 g"` (`variant_too_long`) |
| `kcal` | kcal from the label | number 0-900, decimal point or comma, at most 2 decimals (`kcal_missing`, `kcal_invalid`) |
| `reference_amount` | reference amount | `100` (the EU label basis) (`reference_amount_missing`, `reference_amount_not_100`) |
| `reference_unit` | reference unit | `g` or `ml` (`reference_unit_missing`, `reference_unit_invalid`) |

A row with the wrong number of fields is `column_count`. The template `sample_check.template.csv` holds the header and
three invented example rows as `#` comments (never read). A rejected row stops the real run before any request is
sent: fix or delete it.

## Coverage

The dry run and the real run print, per retailer and product type:

```
PLAN 6 retailers x 2 product types x 25 = 300 products (targets, not measurements)
MEASURED 287 unique GTINs recorded
COVERAGE EDEKA / brand: target 25 | measured 24 | short
...
COVERAGE INCOMPLETE
```

The status is `met` (exactly 25), `short` (fewer) or `over` (more). The report holds the same in `coverage.target`
(the plan, independent of the data), `coverage.measured` (counts of unique GTINs) and `coverage.status`, plus
`coverage.complete`. A short or over cell is reported, not refused; `--require-full-plan` makes it exit `2` before any
request.

## Duplicate GTINs

A GTIN recorded more than once (the same pack twice at one retailer, or the same brand product at two retailers) is
listed **separately**: `DUPLICATE <gtin> lines … (retailers): counted once in <retailer> / <product type> (line n)`
in the output and in `duplicates` in the report (lines, retailers, where it was counted, conflicting fields). It counts
**once**, in the cell of the row where it was first recorded, in coverage and in the accuracy numbers; the later rows
count nowhere. If `kcal`, `reference_unit`, `product_type`, `brand` or `variant` differ between its rows, the entry
names those fields and the GTIN is **not** sent to the catalog (a recording conflict, not a catalog error).

## Running

Real data lives in `*.local.csv`, outside the repository or excluded by `scripts/etl/.gitignore` (`*.local.csv`,
`*.local.json`). Never commit it. Inside a git repository the script refuses any input not ending in `.local.csv` and
any report not ending in `.local.json` (except the shipped template with `--dry-run`).

```bash
cd scripts/etl
cp sample_check.template.csv ~/ryft-sample/sample-2027-01.local.csv   # fill in

# 1. Validate and see coverage; no network request, no token needed:
python3 sample_check.py ~/ryft-sample/sample-2027-01.local.csv --dry-run

# 2. Compare against the catalog (the token only through the environment, never as an argument):
read -rs RYFT_SAMPLE_TOKEN && export RYFT_SAMPLE_TOKEN
python3 sample_check.py ~/ryft-sample/sample-2027-01.local.csv \
  --api-url https://<API host> --out ~/ryft-sample/report-2027-01.local.json
unset RYFT_SAMPLE_TOKEN
```

- `--api-url`: `https` only; `http` only for `localhost`, `127.0.0.1` and `[::1]` (local stack). Redirects are refused
  so the token never goes to another address.
- `RYFT_SAMPLE_TOKEN`: the bearer token of a test account with the nutrition catalog enabled. It is only sent in the
  `Authorization` header, never printed, never in error messages or the report. Use a **fresh account without diary
  or favourites**: search ranks favourites and recently used foods first, which would skew the top-5 check.
- `--require-full-plan`: exit `2` unless all 12 cells are `met`.
- `--kcal-tolerance-pct` (default `5`): see tolerance.
- Polite to the API: at most 5 requests per second; on `429`/`503` up to 4 attempts, `Retry-After` honoured (above
  60 s the run stops instead of waiting less). Per unique GTIN 1 barcode, up to 1 detail and up to 1 search request:
  300 packs take a few minutes.
- Exit code `0` report written (dry run: valid), `2` input or configuration error (nothing sent), `3` API error (no
  report).

## Classes

Exactly one per checked GTIN:

- **`correct`**: exactly one match, and its energy per 100 g or 100 ml (same reference amount and unit) is within the
  tolerance of the label.
- **`ambiguous`**: more than one match (`conflicted`, possibly `truncated`).
- **`unknown`**: no match.
- **`wrong`**: exactly one match, but the energy is outside the tolerance (`kcal_out_of_tolerance`), the reference unit
  differs, e.g. g instead of ml (`reference_unit_mismatch`), the catalog has the value only for another reference
  amount (`reference_amount_differs`) or no energy at all (`no_energy`). **Every `wrong` match is listed with GTIN,
  retailer, catalog ID, label and catalog value in `wrong` in the report and as a `WRONG` line in the output**, never
  only as a count.

**Tolerance:** |catalog − label| ≤ max(5 % of the label value, 2 kcal). A review heuristic for this sample, **not the
EU legal tolerance** for nutrition declarations.

**Energy share:** of the GTINs with exactly one match whose catalog food has a value at the same reference amount and
unit, the share within the tolerance.

**Name + brand:** with exactly one barcode match, the script searches `brand product_name` and checks whether that
food is in the top 5 (`found` with its rank, or `not_found`); otherwise `not_applicable`. Split by product type in
`name_search.private_label` and `name_search.brand`.

Everything is given overall and per retailer, by unique GTIN, at the retailer where it was first recorded.

## Accuracy targets

Printed as `TARGET … -> PASS/FAIL`, apart from the measurements; they are targets, not measurements:

- at least 95 % `correct` overall,
- at least 90 % `correct` per retailer,
- 0 silent wrong matches: no `wrong` (a single match without a conflict hint, which the app would show as is, with a
  wrong energy value).

## Privacy

- The sample holds no personal data (see above). The CSV with real data and the report stay on your machine
  (`*.local.csv`, `*.local.json`) and never go into the repository.
- The report holds GTINs, retailers, product types, CSV line numbers, dates (first/last), classes, reasons, kcal
  values and catalog IDs. It **never** holds the search text sent (product name, brand), the token or an account ID;
  neither does the console output. The search text is not logged anywhere, not even as a hash.
- Error messages name only method, route, HTTP status and the API's `code`/`request_id`.

## Tests

`tests/test_sample_check.py` (standard library `unittest`, against a local HTTP mock of the three routes):

```bash
cd scripts/etl
python3 -m unittest tests.test_sample_check
```

It also runs with the other ETL tests (`python3 -m unittest discover -s tests`).
