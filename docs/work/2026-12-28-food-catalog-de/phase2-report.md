# German food catalog, phase 2: closing report (2026-12-29)

PRs: #509 (data and identity), #512 (operations and storage), #513 (API, cache, contract, gaps, metrics, sample
compare). Decision D474; migrations 0129–0131. Measurements: CI run 52401915079 (`catalog-at-size`, a throwaway
Postgres 17 on a GitHub runner), details in `report-phase2.md`. Nothing here was read from production.

## 1. Capacity: measured, kept apart from the projection

**Measured** (first release; BLS 7,104 + OFF DE 44,010 = 51,114 foods; OFF rows processed 434,169):
- Database 13.4 MiB → **707.8 MiB** after the promote. The peak during the import was **1.92 GiB** (database, WAL
  and temp), with 1.19 GiB of WAL written and 171.7 MiB of spill.
- The catalog proper, indexes included, is about **295 MiB**, or 5.9 KiB per food. The rest is the review queue
  (`import_review` 137.9 MiB, 258,262 rows, share 0.595) and the kept release (`catalog_release_*` 253 MiB).
- The DE extract (Parquet, ZSTD) is 33.3 MiB per revision.
- Run times: BLS 23.2 s, OFF scan 1 min 47.6 s, staging 1 min 43.9 s, promote 1 min 11.8 s.
- Search, warm p95, is 12–62 ms (cold 30–89 ms). Barcode lookups are 0.9 ms warm and 6.8 ms cold.

**Projection** (not measured): after the second release about 961 MiB, or 18.8 KiB per food (two releases kept).
The peak during a later promote is about 2.3 GiB. Production's free disk and plan are unknown here; the owner reads
them (Needs you). The 5 GiB guard (`--max-db-bytes`) refuses a market write above that size.

## 2. Costs at 300k, 500k and 1M foods (projection)

Assumptions:
- Bytes per food stay as measured: 18.8 KiB steady (two releases), 5.9 KiB for the catalog proper, and 24 KiB of WAL
  per food written on a first full write.
- The review queue grows with the rows read, the same ratio as DE.
- Supabase Pro: 8 GB disk included, about $0.125 per GB-month beyond. The disk grows automatically and does not
  shrink. Compute add-ons: Micro (included credit), Small about $15, Medium about $60, Large about $110 a month.
- Cloud Run job: 2 vCPU, 4 GiB, 5400 s per staging run.
- Prices are from memory and were not checked in this run; check them against the current price lists.

| Foods | Catalog proper | Steady DB (2 releases) | Peak, first full write | Disk extra / month | Compute for a RAM-resident working set | Job / run |
|---|---|---|---|---|---|---|
| 51k (today) | 0.29 GiB | ~0.94 GiB | 1.9 GiB (measured) | $0 | Micro | ~$0.25 |
| 300k | 1.7 GiB | 5.5 GiB | ~12 GiB | ~$0.5–1 | Small (+~$5) | ~$0.25 |
| 500k | 2.8 GiB | 9.0 GiB | ~20 GiB | ~$1.5–2 | Medium (+~$50) | ~$0.3 |
| 1M | 5.6 GiB | 17.9 GiB | ~40 GiB | ~$4–5 | Medium–Large (+~$50–100) | ~$0.4 |

Disk is cheap; compute drives the cost, and only if the measured latencies must hold at size. Two levers come before
spending:
- Queue only contradictions, not "basis unclear": about 6k review rows instead of 258k, which takes the steady figure
  to about 14 KiB per food.
- Keep one superseded release instead of two.
The 5 GiB guard must be raised on purpose before 300k.

## 3. Cache and index strategy

- **No cache.** Measured at size, barcode lookups are sub-millisecond warm, and search p95 is ≤ 62 ms warm and
  ≤ 89 ms cold.
- **Indexes:** the names index serves search (26 of 26 plans), and the GTIN index serves barcodes.
- **`enable_seqscan=off`** stays in the search function (D473 point 3, D474 point 12). Reset, the planner still picks
  the names index, but Möhre, Müsli and Muesli run about twice as slow (a sequential scan of `foods`). So 0131 is not
  used for that.
- **Revisit** when any of these happens:
  - warm search p95 goes over 150 ms (the metrics job's `--with-latency` measures it);
  - the catalog passes 300k foods;
  - the database outgrows the compute's RAM.
  The next step then is a bigger compute, then a short-TTL response cache in the API keyed by normalised term and
  market. No outside service.

## 4. Update frequency

**Recommendation: a monthly complete release** (D474 B point 12; `report-phase2.md` → Update cadence):
- The paused schedule `nutrition-release-de` stages it on the 2nd of each month at 03:00 UTC.
- It retires products no longer sold (share guard 0.2) and keeps a rollback one month deep.
- The owner reads the comparison and promotes it.

Incremental releases (`--incremental`: new and changed only, never retires) are run by hand, out of cycle. A weekly
incremental adds three runs and three approvals a month and still needs the monthly run. Revisit after three
releases, with the measured staging time and the share of `added`. The schedule is prepared and paused (Terraform,
off by default).

## 5. BLS 7,104 locally vs 7,105 in production

The D296 write accepted H764400 (Sojamehl vollfett). Since D318 the mass guard counts fibre, and it rejects H764400
(`macro_mass_exceeds_105_g`, 107.8 g). BLS never deactivates, so production keeps the earlier copy: 7,104 + 1 =
7,105. The 20 twins are not the cause. The owner's read-only check (99 characters, prints one count):

```bash
psql "$DATABASE_URL" -Atc "SELECT count(*) FROM nutrition.food_sources WHERE external_id='H764400'"
```

- `1` confirms it; nothing to do. The comparison shows it as `held_back`, and removing it is a review decision.
- `0` refutes it; compare the production ID list with the extract.

## 6. Remaining quality and privacy risks

Quality:
- **Unproven basis:** 58 % of the DE rows (252,280, `unverified_100g_basis`) are rejected because their per-100 g/ml
  basis cannot be proven. That is the coverage lever, and accepting them needs a rule and the owner's call.
- **Private labels** come from a brand list (a heuristic). The 300-pack store sample (`sample_check.py`, with
  `compare` between two versions) has not been collected yet. The energy metric shows only that the energy matches,
  not that the product matches. A product identity check and a 12-pack pilot are open (the owner's review on #505).
- **Shared GTINs** are flagged `gtin_conflict` and written, not held back (D474 point 5). The API returns several
  candidates, and such a food is never shown as verified.
- **Changes held for review** cover OFF only. BLS and USDA rows that are missing or rejected stay as they are
  (`held_back`).
- **`review.py release --apply`** releases every pending decision in one transaction. There is no per-decision
  release.

Privacy:
- **Catalog gaps** (0131) are off by default. Turning them on needs, first:
  - a privacy-policy text and version (a new purpose: counting unknown barcodes per account, pseudonymised);
  - the legal basis (legitimate interest, with a balancing test or a DPIA screen);
  - the HMAC key in Secret Manager;
  - the retention of 3 months stated in the policy;
  - the owner's sign-off.
  The data is aggregate only (k ≥ 5, HyperLogLog registers, no account or diary link), and no barcode or term goes
  into logs or metric labels. Review findings: `review-phase2.md`.
- **Licences:** an OFF export is ODbL (attribution and share-alike). Six licence points (`report.md`) are open before
  any public export.

## 7. First DE import into production: plan and abort conditions

Nothing here runs without the owner's approval; each step is an owner command.

0. **Before:**
   - Read the plan and free disk: the steady state needs ≥ 1 GiB and the peak ≥ 2.5 GiB free, so at least 3 GiB free.
   - Run the H764400 check.
   - Approve migrations 0128–0131.
1. **Merge in order** #505 → #507 → #509 → #512 → #513. `deploy.yml`'s migrate job applies 0128–0131. The gap flag
   stays off.
2. **Bounded dry run**, then a **complete dry run** (`OPERATIONS.md` → the nutrition catalog, steps 1–2). Note the
   revision, `input_sha256` and the comparison.
3. **Stage only** (step 3), then read the stored comparison with `--status` (step 3a).
4. **Catalog-only dump** and its `<sha256>`, then **promote** with `--first-release-backup,dump-sha256:<sha256>`.
5. **Afterwards:** a smoke test of search and barcode lookup, `catalog_metrics.py report --with-latency`, and the
   status fragment.

**Abort, and do not promote, if any of these holds:**
- the target printed before the write is not the expected project;
- the database is over 5 GiB or the free disk is under 2.5 GiB;
- the lease is held by another run;
- the review share is over 0.7, or BLS accepted ≠ 7,104;
- OFF DE accepted is outside 44,010 ± 10 % for the pinned revision;
- `deactivated` > 0 on a first release, or any BLS or USDA `deactivated`;
- the retirement share is over 0.2;
- promote reports a comparison drift;
- migrations fail.

**Roll back** (fix forward first; after the second release, `--rollback`) if search warm p95 goes over 150 ms or the
error rate rises after the promote.
