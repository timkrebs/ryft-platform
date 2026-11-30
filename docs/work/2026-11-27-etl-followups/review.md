# Review log, ETL follow-ups

## Implementation hand-back (backend-engineer, 2026-11-27)
- T1: baseline 7,140 / 91 atwater_deviation / 3 missing_or_invalid_macro / 20 skipped (matches plan). After bls2:
  7,105 accepted, 15 rejected (12 atwater, 3 missing macro), 20 skipped. Recovered 79: 67 fibre term only, 7 floor
  only, 5 either. No accepted row lost. Left: 6 organic acids, 6 polyols/sweeteners, 3 additives without fat.
- T2: new kind `preset_grams`; 168409 `half_200_g` 200 g default; 171284 `pot_150_g` 150 g default; staples 3.
- T3: newest release only, 3 attempts, fresh `ryft_retry` + no-cache headers; raise names release + attempts.
- T4: 40 heads + plurals, 11 qualifiers; `unmapped_heads` list (top 25) in the USDA summary. Before/after not
  measurable locally (no USDA sample, no network).
- Not run by the engineer: test_etl.py, test_bls.py (no httpx/duckdb/psycopg locally). Open: infra/gcp/README.md:174
  says staples version 2.

## code-reviewer, pass 1 (2026-11-27)
1. BLOCKER test_etl.py:1006-1007 expects `1 bag` English-only; `bag` now maps to Beutel (DB test, runs in CI).
2. SHOULD scripts/etl/README.md staples paragraph and infra/gcp/README.md:77 say every row becomes `updated`;
   checksum excludes version, so unchanged content stays `unchanged`.
3. SHOULD D313/STATUS: merge never retires sources missing from a batch; replaced Foundation FDC IDs from
   2026-04-30 stay searchable.
4. NIT transform.py:653 `preset_grams` accepts "200" strings; only 0 tested; half_of + preset_grams both apply.
5. NIT the 67/7/5 split comes from a test that checks the floor without fibre; the rule checks it with fibre.
6. NIT German: Stick→Stange, Oberschenkel→Oberkeule (poultry), "2 Bunde"→"2 Bund", frozen→tiefgekühlt,
   frankfurter relabelled "frank", cubic_inch German labels unused.
7. NIT preset order 10 equals "small"; the default sorts after it.
8. NIT `--source all`: a Foundation failure now aborts SR Legacy and BLS after OFF wrote; stale "3 conflict"
   comment run_etl.py:150-152.
Expected outcomes confirmed: BLS 79 inserted / 7,026 unchanged / 0 conflict. USDA staples 3: 168409, 171284 and
newly mapped foods updated, rest unchanged, 0 conflict. Foundation: same ID new content updated, new IDs inserted
(≥29 net), conflict only on older/missing publication date; retired IDs stay.
Disposition: 1, 2, 4, 6, 7, 8-comment fixed by backend-engineer; 3 documented; 5 split recomputed by the rule;
8 behaviour accepted (fail closed, rerun), noted in the PR.

## Codex adversarial review at 5050461 (2026-11-29), lead's verification
1. HIGH, a complete older Foundation ZIP passes as the newest: CONFIRMED. `stage_usda` accepts any ZIP with the
   two tables and labels it with the URL's date; the write downloads again and only logs the digest afterwards.
   Fix: writes of an official download require `--foundation-sha256`/`--sr-legacy-sha256` (the dry run's
   `sha256`), compared before any row; plus a content check: a ZIP whose release folder names another date is stale.
2. MEDIUM, a Foundation failure leaves `--source all --write` partly committed: CONFIRMED. The job's default args
   are `--source all --write` (infra/gcp/nutrition.tf), OFF commits before USDA is staged. Fix: stage and check
   every selected artifact before the first write. Residual: a failure while rows stream (DB, OFF reads) still
   leaves committed batches; batches are idempotent, a rerun completes them.
3. MEDIUM, the BLS rescue can admit >100 g per 100 g: CONFIRMED. Reproduced: carb 95, fibre 14, 550 kcal is
   accepted with no warning through `bls_row_food`. In the extract one row exceeds 105 g with fibre: H764400
   Sojamehl vollfett (107.8 g, plus 4.9 g water), accepted before bls2 and now. Fix: fibre counts in the BLS mass
   guard on every path, so H764400 becomes `macro_mass_exceeds_105_g`.
4. MEDIUM, superseded Foundation foods stay searchable: CONFIRMED (search filters `status='active'`, nothing sets
   it). No reviewed list exists and there is no network here to diff the two releases (NDB numbers are stable
   across FDC IDs). Fix: the mechanism (a reviewed list, applied only on a staged official release whose rows
   contain the successor and not the predecessor; a grant migration for `status`) with an empty list; the list is
   a brief for later.

### Hand-backs (2026-11-29)
- backend-engineer (1, 2, 4): flags `--foundation-sha256`/`--sr-legacy-sha256`; folder-date check (dates only);
  staging phase before the first write; `superseded.py` + `foundation_superseded.v1.json` (empty), applied only
  with `--full`; skip reasons not_an_official_release, other_release, limited_run, predecessor_in_release,
  successor_missing, successor_not_accepted; `retire_superseded` in import_pg.py; tests test_staging.py,
  test_superseded.py; Dockerfile/build context/ignore files list the new files. Ran no Python (approval gate).
  Flags: the monthly scheduler (`--source all --full --write`) now refuses without digests; the ETL role cannot see
  `ryft`-provider sources (etl_sources policy), so a human checks those before listing.
- backend-engineer (3): BLS mass guard counts fibre; Codex case rejected; 105.0 passes, 105.1 rejected; extract
  7,140 / 7,104 accepted / 16 rejected (12 atwater, 3 missing macro, 1 mass) / 20 skipped; only H764400 flips;
  `bls2` kept (unreleased). test_followups green (25).
- database-engineer: 0074_nutrition_etl_retire_foods.sql, `GRANT UPDATE (status)`; RLS `etl_foods` (0045) is FOR
  ALL with owner_user_id IS NULL, no policy change.

### code-reviewer, pass 2 (2026-11-29): no blocker
1. SHOULD run_etl.py:183-209 a Foundation failure after staging (bad CSV, non-Reject error, retire fails) still
   leaves OFF written. → process OFF last (USDA, BLS are local and small).
2. SHOULD download.py:150-156 folder-date check untested on real layouts (SR Legacy URL `2018-04`). → stale only
   when the folder date sorts before the release date and neither is a prefix of the other.
3. SHOULD infra/gcp/nutrition.tf:127-130 job default `--source all --write` now always exits 1 (+1 retry). → drop
   `--write` from the Terraform args (scheduled runs become dry runs that print digests); document the write command.
4. SHOULD import_pg.py:143-153 retire guards: an SR Legacy ID could be retired (both `usda`) → require
   `dataset_version LIKE '%:foundation:%'`; staples listable → reject `STAPLES["usda"]` IDs; `ryft` sources hidden
   by `etl_sources` → document.
NITs: D318 missing; stale-folder message says "incomplete"; a retired ID that returns stays inactive; both USDA
extracts in /tmp during OFF; `bls =parser` spacing.

### security-privacy-reviewer (2026-11-29): no blocker
- 0074 clean (status only, RLS owner_user_id IS NULL). Retired food: out of search/favorites, detail 404, relog
  fails; logged meals are snapshots, unaffected; export works.
- SHOULD import_pg.py:146 SR Legacy ID retirable (same as CR 4). SHOULD import_pg.py:148 `ryft`/`user` sources
  invisible to the role; Go importer makes one food per source, so defence in depth → document in D318.
- NITs: local archive hashed then reopened (local only, cannot retire); official archive extracted before the
  digest check (check first); base image/requirements not hash-pinned (pre-existing). No new processor.

Disposition: CR1, CR2, CR4 (+ SR Legacy guard, staples reject), message and spacing NITs, digest-before-extract
→ backend-engineer; CR3 → infra-engineer (prepared, user applies with the image digest); `ryft`-source visibility,
reactivation, /tmp → D318 and README; local TOCTOU and image pinning → not fixed (local-only; pre-existing).

### code-reviewer, pass 3 (re-verify, 2026-11-29)
CR1, CR2, digest-first, CR3 (Terraform), CR4 (`%%` runs with params), D318 and counts: hold.
1. BLOCKER test_staging.py:240-251 pins self.digest but serves STALE → plain ValueError before the retries.
2. BLOCKER test_staging.py:232-236 repacked bytes fail the pin, not the folder check.
3. SHOULD scripts/etl/deploy_job.sh:91 schedules `--source=all,--full,--write`; German README ~207 matches it.
4. SHOULD docs/STATUS.md:118,265-266 write commands lack digest flags.
5. NIT run_etl.py:200 other-source exemption uses every listed ID, not only the applicable ones.
6. NIT archive hashed twice (download.py:136, run_etl.py:155).
Disposition: 1, 2, 3, 5, 6 → backend-engineer; 4 → lead with the STATUS merge.

## Round 2: Codex's second pass at 137e9e1 (2026-11-29, D323)
Codex: [high] 0074 grants status over every unowned catalog food; [medium] later sources parsed after earlier
commits (OFF schema last); [medium] local USDA ZIP skips the pin, hash-then-reopen TOCTOU; [medium] retirement breaks
quantity edits and re-logging of saved items; [medium] the dry-run schedule leaves OFF writes unowned.
Scope (architect): remove retirement + 0074 (later brief), full pre-write validation, digest on every USDA write,
document the OFF write. backend-engineer implemented A/B/C.

### code-reviewer (round 2): no blocker
- MAJOR D318/STATUS/PR body still describe the removed mechanism; README cites D323 before it exists → lead (docs).
- MINOR README:199 "mit offiziellem USDA-Download" implies a local-ZIP exemption → fixed (lead).
- MINOR prepared USDA/BLS batches held while OFF streams → `write()` frees them (lead).
- MINOR local `--off-parquet` hashed in resolve_off, read later → not fixed (local only), D323.
- NIT order test passes on the old code too → docstring says so (lead). NIT run() comment lists the staging order
  wrongly → fixed (lead). NIT Postgres connection idle longer during prepare → D323.
Verified: removal complete; the three failure tests fail on the old code; mocks fit; ExitStack order; summaries see
their state; main() maps OSError; summary keys unchanged.
