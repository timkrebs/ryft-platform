# Phase 2 review log (2026-12-28)

## Implementer findings (wave 1)
| # | From | Finding | Owner | State |
|---|---|---|---|---|
| W1 | A1 | `infra/gcp/README.md` and the Cloud Run OFF write commands need `--off-revision` now | B | open → PR B runbook |
| W2 | A1 | An OFF run without `--market` neither retires nor restores | doc | documented (README) |
| W3 | A1 | Every OFF row reports `updated` once under the new `off2` transform version | doc | expected, runbook |
| W4 | A1 | Review queue purged by hand | B | open → PR B retention |
| W5 | A1 | Go importer (`cmd/nutrition-import`) does not refresh barcode conflicts | lead | open |
| W6 | C1 | Invalid barcode answers 422 without `code` (brief said "invalid code"); pinned as is | owner | open question |
| W7 | C1 | Custom foods cannot carry a barcode (no field, no grant); same-GTIN private/public tested via a direct DB row | doc | tested |
| W8 | C1 | Diary has no age gate; photo 404 without birth year. Pinned, not changed | owner | open question |
| W9 | C1 | API.md ~:1795 says `nutrition.photo` compiled default is off; server default is `true` (Plus only) | api-contract-owner | open |
| W10 | A1, C1 | `docs/ARCHITECTURE.md` package map stale (new test files) | lead | fix at commit |

## Reviews
(filled as hand-backs arrive)
