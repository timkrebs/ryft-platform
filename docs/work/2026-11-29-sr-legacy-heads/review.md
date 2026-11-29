# Review — PR #277 (etl: map the next SR Legacy portion heads)

## Round 1: code-reviewer, at 11067b1/the body commit
- **Blocker:** the version string stays `py-etl4:staples3:sr-legacy:<digest>`. New labels change the checksum, and
  `merge_catalog.sql:13-14` (`s.dataset_version = c.version`) makes such rows `conflict`, so nothing is relabelled.
  Fix: bump `PIPELINE_VERSION` (pins in `tests/test_bls.py`).
- **Minor:** the STATUS query shows the ZIP of each row's *last content change*, not its origin: `unchanged` rows
  keep their old `dataset_version`. Reword.
- Checked sound: 0 inserted ⇒ every accepted FDC ID already present; pattern order; false matches; collisions;
  orders < 100; the pinned table shape; no staple keys; portion IDs unaffected.
- Nits (no change): two `inch` portions with equal grams both read `17 g` (as `oz`); `roast beef slice` loses
  its German label (as every head with an unknown qualifier).

## Round 2: code-reviewer, at ff95b33
No blockers or majors. Relabelled rows now fall through to `updated` (the version differs; `source_updated_at` is
the CSV `publication_date`, equal for the same ZIP). Unchanged rows stay `unchanged` (checksum first). No test pins
the old USDA format (`test_staging.py:340` matches `:foundation`/`:sr-legacy`). The longest version is 97 characters, and
`usda_version` raises in staging before a write if a later bump exceeds 100. The STATUS query wording is fixed.
