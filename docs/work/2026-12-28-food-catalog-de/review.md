# Review log — food catalog DE phase 1

## Hand-backs (2026-12-28)
- **A (T1+T2):** search.go variants + fold (fold after translation pairs; folded query that hits a table entry takes its target). Test assertions changed: `brokkoli == broccoli` cannot hold because `$6` matches name prefix only while the primary query also matches inner words (Romanesco broccoli, Quiche … mit Broccoli); test asserts variants find every generic food whose name starts with the catalog spelling, logs `only_<q>=`. Local: vet/gofmt/golangci-lint clean, Postgres tests skip. Open: pkgmap stale (cmd/api tests 102→103). CI step "Nutrition search on the BLS import, variants".
- **B (T3):** off_de_report.py (report/measure), tests, nutrition-de-report.yml, README section. Nothing ran (python refused). Risks: full DE scan runtime (60 min cap), HF 429, first-N batch not representative, WAL worst case.
- **C (T4):** sample_check.py, template, SAMPLE_CHECK.md, tests (22 OK locally), scripts/etl/.gitignore. Risks: no-kcal single match counts `wrong`; fresh account advised.

## Findings
| # | Source | Finding | Owner | State |
|---|---|---|---|---|
| CR1 | code-reviewer | MeasureTests skip in ci.yml (no RYFT_DE_REPORT_TEST_DSN); report workflow paths too narrow | B | fixed |
| CR2 | code-reviewer | search_test: pin CatalogSearchAlias == CatalogTranslationAlias for every translation term and its 4+ prefixes | A | fixed |
| CR3 | code-reviewer | fold has no length minimum (aloe→alo) | A | fixed |
| CR4 | code-reviewer | temp_bytes excludes TEMP staging tables; say so | B | fixed |
| CR5 | code-reviewer | summary step working-directory may not exist | B | fixed |
| CR6 | code-reviewer | CatalogTranslationAlias test-only export | — | accepted (nit) |
| S1 | security | test_sample_check.py:27 secret-looking TOKEN literal (gitleaks) → build at runtime | C | fixed |
| S2 | security | survey CSV / report inside repo not forced to *.local.* | C | fixed |
| S3 | security | LOCAL_HOSTS missing ::1 | C | fixed |
| S4 | security | ci.yml etl_password not masked | A | fixed |
| S5 | security | report workflow runs --full on pull_request | B | fixed |
