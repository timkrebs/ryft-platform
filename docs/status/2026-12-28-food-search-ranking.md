## Food search: plain foods before dishes, migration 0128 (2026-12-28)

- **PR.** Branch `feat/food-search-ranking`, on main. Its spelling-variant half depends on #505.
- **Done.** Migration 0128 gives `search_foods_v2` a new body. Plain foods now rank before BLS dishes (X/Y), and
  exact names still come first. A name written without its spaces counts as the same name, served by the new index
  `nutrition_names_compact`. Each names arm is its own branch (UNION), and the function runs with `enable_seqscan=off`. Narrow
  search p95 76.7 → 31.4 ms and broad 53.5 → 25.3 ms in CI on the BLS import. Plain-first: 12 → 14 of 18 through
  the API, and the 4 left have no plain hit without #505. D473 is proposed.
  CI imports BLS into `ryft_bls_rank` and measures the 18 queries through the API, before (0061, in a rolled-back
  transaction) and after.
- **Open.** After #505 merges, rebase this PR, rerun `scripts/pkgmap.sh` and fold the two BLS CI steps into one. D473
  is proposed and waits for the owner. In CI, plain oats come from BLS (`Hafer Flocken, gekocht`), because C133000 is
  the twin of the USDA oats staple, which the BLS-only test database does not hold.
- **Deploy.** On merge, `deploy.yml`'s migrate job applies 0128: the function body plus one index on
  `nutrition.food_names`, in one transaction. The index takes a share lock on `food_names` while it builds, about
  10^5 rows in production. `api` does not need a new image for this, though it rolls if its image changes. There is
  no ETL run and no Terraform. Rollback is a new migration that re-applies 0061's body and drops the index.
