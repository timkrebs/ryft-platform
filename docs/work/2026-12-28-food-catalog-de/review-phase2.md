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

### PR A (#509, 7872ab47) — code-reviewer: no blocker
| # | Sev | Finding (file:line in 7872ab47) | Fix | State |
|---|---|---|---|---|
| CA1 | should | `etl_mark_seen` (0129:150) reactivates only if this market's record has `inactivated=true`: DE→AT→DE leaves the food inactive with markets [DE] | after restore set active when inactive, markets non-empty, OFF-only; two-market test | open |
| CA2 | should | `evidenced_density` (transform.py:933, :1037) applies to every OFF row ("400 g ergibt 2 l" → 0.2); merge `coalesce(f.density, d.density)` (merge_catalog.sql:38) never corrects | only basis ml or drink tags; reject ergibt/für/makes/multipack; OFF-only foods take ETL value | open |
| CA3 | should | `no_nutrition_data` filed as `unverified_100g_basis` review rows (transform.py:874) floods the queue | own reason `no_nutrition_data`, counted not queued | open |
| CA4 | should | `etl_retire_unseen` (0129:210-217) counts only accepted rows as seen: rejected (contradictory) products lose DE as "no longer sold" | mark rejected-but-present as seen-rejected: retire reason distinct, or keep; dry run counts them for the share guard | open |
| CA5 | should | export view (0129:261-278) exports food-level fields under a source licence even if the food has other sources | NOT EXISTS other non-exportable source | open |
| CA6 | nit | conflict marking ignores market (0129:99-109); no backfill | market-scoped compare | open |
| CA7 | nit | retirement scans barcodes by food_id twice (0129:233-235) | note | open |
| CA8 | nit | `ADD CONSTRAINT` without guard (0129:30-40) | fine in one tx; leave | wontfix |
| CA9 | nit | "raw" matches brand words (transform.py:53); `\d` without re.ASCII in variant_key | word-boundary + re.ASCII | open |

### PR A — security-privacy-reviewer: no blocker
| # | Sev | Finding | Fix | State |
|---|---|---|---|---|
| SA1 | should | export view owner-rights, no barrier (0129:261-278): leaky WHERE function exposes custom food names | `WITH (security_invoker = true, security_barrier = true)` | open |
| SA2 | should | exported rows can lack attribution (old OFF/USDA rows NULL) | view requires `attribution IS NOT NULL` | open |
| SA3 | should | food-level fields under source licence (= CA5) | = CA5 | open |
| SA4 | should | `p_max_share` caller-set (0129:198,218) | cap inside function (> 0.5 raises) | open |
| SA5 | nit | README "only export path" | "supported export path" | open |
| SA6 | nit | restore can undo a deliberate takedown (0129:150) | restore only rows inactivated by retirement and unchanged since | open |
| SA7 | nit | search_path omits pg_temp | `pg_catalog, pg_temp` | open |

PR A fix round (ae796bc6): CA1–CA7, CA9, SA1–SA7 fixed with tests; CI red `TestNutritionPortionUpgradeFrom052` (NOT VALID left) fixed by VALIDATE in 0129. Lead: rows → fixed once CI is green. Open for the owner: the dry run cannot count "not sold" (needs DB read); new helpers `etl_food_off_only`, `etl_food_exportable`.

### PR B (fcd14abd) — code-reviewer: no blocker
| # | Sev | Finding | Fix | State |
|---|---|---|---|---|
| CB1 | should | run_etl.py:155-157, :601: OFF `--write` without `--market` (or `--source all`) bypasses releases | refuse OFF write without `--market` | open |
| CB2 | should | no way back from the first release (release.py:480-484) | runbook: backup/PITR before first promote, or baseline release | open |
| CB3 | should | catalog_storage.py:373-380 uploads the object before the manifest check → orphan | check manifest first / name manifest by sha | open |
| CB4 | should | OPERATIONS.md:218 wrong digest for `--from-storage`; :175 overstates input digest | correct text | open |
| CB5 | should | release.py:242-248 replay of a superseded revision → mixed catalog | refuse; point to `--rollback` unless `--new-release` | open |
| CB6 | nit | rollback under default retire share 0.2 (release.py:436) | runbook names the flag | open |
| CB7 | nit | only IntegrityError → BatchInvalid (release.py:315); DataError stalls resume | catch DataError | open |
| CB8 | nit | 0130:130 search_path without pg_temp | add | open |
| CB9 | nit | disk estimate omits catalog_release_reviews | add / purge on supersede | open |
| CB10 | nit | nutrition.tf:134 prevent_destroy also for `nutrition_etl = null` | runbook | open |
| CB11 | nit | etl_purge_reviews per provider, all markets | note | open |

### PR B — security-privacy-reviewer
| # | Sev | Finding | Fix | State |
|---|---|---|---|---|
| SB1 | **blocker (CI)** | infra/gcp/tests/iam.tftest.hcl:216 counts 3 secretAccessor lines; nutrition.tf:143 makes 4 | count 4 + regex pinning the new binding | open |
| SB2 | should | catalog_storage.py:224 default redirect handler follows 3xx to http with authorization | no-redirect handler → StorageError | open |
| SB3 | should | Supabase S3 keys are project-wide (bypass Storage RLS): "least privilege" overstated | doc the real scope + rule "no personal data in Storage on this project" (D474) + rotation with `gcloud secrets versions disable` | open |
| SB4 | nit | prune trusts manifest `object` by startswith (:420-429) | validate exact name | open |
| SB5 | nit | manifest not a dict → AttributeError (:377) | IntegrityError | open |
| SB6 | nit | comment on server sha256 verification unverified (:271) | soften | open |

PR B fix round (a565c1c5): CB1–CB11 and SB1–SB6 fixed with tests where code (rows above read "open" as filed; all
fixed in PR B's fix commit). CB2 by a required backup reference (`--first-release-backup`), not a baseline release.
Integration with A's round: `nutrition.catalog_release_rejected`, `etl_mark_rejected` in promote and rollback.
Terraform: `terraform test` 125 passed (iam and guards counts 3 → 4).

### PR B (ca2223e7) — sre: no code blocker; owner question first
| # | Sev | Finding | Fix | State |
|---|---|---|---|---|
| RB0 | owner | Supabase plan: Free ≈ 500 MB cap, not 8 GB; import would go read-only | owner reads the plan (commands in status) | open |
| RB1 | should | nutrition.tf:180 `max_retries = 1` vs 600 s lease: retry fails "held" | lease takeover by the same Cloud Run execution; runbook "wait 10 min" | open |
| RB2 | should | no disk pre-check/stop line (OPERATIONS.md:192-202) | `pg_database_size` before staging; stop above 5 GB; re-measure after promote | open |
| RB3 | should | `full_import = true` makes the schedule `--source all --full` (nutrition.tf:188-191); deploy_job.sh:90-91 second deploy path | refuse full_import with schedule / bounded OFF; deploy_job.sh local-only | open |
| RB4 | should | nothing to watch during a run; no OBSERVABILITY entry, no failed-execution alert | progress line per N batches (counts), OBSERVABILITY entry, watch list; alert prepared | open |
| RB5 | should | first-release backup may not be on demand; restore rewinds whole DB | catalog-only `pg_dump` of catalog tables (not meals) as the way back | open |
| RB6 | should | step 3 `--task-timeout=3600s` unmeasured | 5400 s or measured | open |
| RB7 | nit | README.md:257 write example lacks `--input-sha256`; zsh-only `read`; lease renewed only per batch | fix | open |

RB1–RB7 fixed in PR B a008fcb7 (D474 points 9–11); RB0 stays with the owner. CI red on ca2223e7 (class code): COPY
into RLS staging tables refused for the ETL role, and the manifest's sorted schema vs column order refused every
`--from-storage` run: both fixed in a9d1a805 (debugger). OFF scan HTTPException in catalog-at-size (likely HF rate
limit, unproven): DuckDB retries + a verified one-time download (`RYFT_ETL_OFF_DOWNLOAD_DIR`), also closes WB3.

### PR C (c3ddaf68) — code-reviewer: no blocker (CC1–CC11 fixed in the next PR C commit)
| # | Sev | Finding | Fix | State |
|---|---|---|---|---|
| CC1 | should | nutrition-de-report.yml:221 job timeout 90 min < steps ~137 min | 120 min / trim probe | open |
| CC2 | should | API.md:1215 says no private food is a barcode match for its owner; code + tests show the owner sees it | reword | open |
| CC3 | should | catalog_probe.py:795 fixed order shipped→reset biases warm cache | interleave per term + warm-up pass | open |
| CC4 | nit | store test :346 any error passes | assert 42501 | open |
| CC5 | nit | store test :269 favourite proves nothing | favourite another product | open |
| CC6 | nit | rules_test :495 label loop no "matched at least one" guard | guard | open |
| CC7 | nit | probe sends de/en, store de-de/en-us | match store | open |
| CC8 | nit | workflow comments "no network on PR" wrong | fix comment | open |
| CC9 | nit | shared cancel-in-progress group | separate group per mode | open |
| CC10 | nit | API.md changelog names branch -prod | -api | open |
| CC11 | nit | API.md "name or portion" correction untested | narrow text to nutrient values | open |

### PR B (wave 2) — implementer open risks
| # | Risk | State |
|---|---|---|
| WB1 | Full DE scan ~39 min vs job timeout 1800 s → runbook `--task-timeout=3600s`; dead task retry waits for lease (≤10 min) | doc |
| WB2 | Parameterized DuckDB COPY and HF tree API shape unverified locally | CI |
| WB3 | Input digest = HF-reported, not a hash of bytes read | open |
| WB4 | Bucket file-size limit must be raised from 50 MB default | runbook |
| WB5 | Rollback one step only; review queue not rewound | D474 B4 |
| WB6 | Partial `--limit` OFF market write now refused | intended |
| WB7 | off2 checks → review share near 0.7 limit (DE 0.597) | measure |
| WB8 | `storage = null` after secret exists fails plan (prevent_destroy); use `{}` | runbook |
| WB9 | lint: status fragment format of PR A | fix on A |

## Follow-up 2 (2026-12-29)

### Security review: catalog gaps (0131, PR C), security-privacy-reviewer
No blockers; the counter stays off (none of the D474 point 23 preconditions are met).
| # | Sev | Finding | State |
|---|---|---|---|
| SG1 | should | `GapCountable` counts pharmacy (4150, PZN) and book/press (978, 979, 977) codes: special-category data | fix in progress |
| SG2 | should | allow-list rollout: with ~5 real accounts, k = 5 names who scanned a GTIN; report only at 100 % rollout | fix in progress |
| SG3 | should | D474 p17: pseudonymous, not anonymous, while the key exists; rotate monthly | fix in progress (docs) |
| SG4 | should | D474 p20: deletion/withdrawal cannot remove counted registers; privacy text must say so, Art. 11 | fix in progress (docs) |
| SG5 | should | legal basis: if Art. 9 data, Art. 6(1)(f) is not enough; separate opt-in or lawyer's view, DPIA screen | precondition, owner |
| SG6 | nit | `months_seen` can reveal one account's month | fix in progress |
| SG7 | nit | `nutrition-import -gaps` prints raw GTINs: workstation only | fix in progress |
Verified sound: flag off = no write; definer functions with pinned search_path; ryft_api count/purge only; ETL role report only with k ≥ 5; no GTIN or account in logs or metric labels; key_id leaks nothing.
Fixes: 3b4a6b21 (SG1: 4150, 7680, 3400 CIP, 977–979, PZN8), 052dca8b (SG2: counts only at rollout 100 with an empty allow-list, refused at write), c2630217 (SG6: `months_seen` dropped), 2251b217 (SG7: `-gaps` refuses on Cloud Run), ce921c5c (SG3, SG4, SG5 text in D474 17/20/23). Postgres tests for these run in CI only.

### Code review: comparison and releases (stack at C), code-reviewer
| # | Sev | Finding | Owner | State |
|---|---|---|---|---|
| CR1 | blocker | `merge_catalog.sql` update writes markets/barcodes from the DE extract's tags: adds AT/CH, drops AT with no retirement record or share guard (incremental too) | A | fixing |
| CR2 | should | A's condition tests drive `write_batch` with a connection; on B, OFF goes through `write_release`, so A's OFF write branch is dead there | B | open: move the tests onto the release path |
| CR3 | should | promote without a stored comparison skips the prediction checks | B | fixing |
| CR4 | should | rollback runs no merge/outcome checks inside its transaction; `differ` reported but succeeds | B | fixing |
| CR5 | should | `SET SESSION CHARACTERISTICS … READ ONLY` through the session pooler may leak; use `BEGIN READ ONLY` | A | fixing |
| CR6 | should | raw OFF codes (barcodes) reach stderr in `review.py` errors and 0129's `etl_review_decide` message | A | fixing |
| CR7 | nit | rollback busy check outside the promote's lock | B | fixing |
| CR8 | nit | carried checksums read outside the comparison's transaction | B | open |
| CR10 | nit | 0130 `IF NOT EXISTS`: confirm it never ran outside throwaway DBs | — | confirmed: unapplied (migrate job never ran it; CI DBs are fresh) |
| CR11 | nit | review dedupe keeps first (release) vs last (batch) | B | fixing |
