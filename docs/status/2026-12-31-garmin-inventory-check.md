## Bounded Garmin inventory check, 24–30 Dec (2026-12-31)

- **PR.** Draft, branch `ops/garmin-inventory-check`, off main 6b47f4f4. Ops tooling only: no migration, no runtime change, no grant.
- **Done.** `scripts/garmin_inventory_check/` (`check.sh`, `ingest.sql`, `api.sql`). It reads the owner's pilot account for the wake days 2026-12-24 to 2026-12-30 in two READ ONLY transactions, bounded by the account and the days' windows. The night window follows scoring's rule; an undecidable night is `unknown`. Summaries are placed by end and points by start; deliveries by arrival day. The UUID goes to psql on stdin only. Output is counts, yes/no and labels.
- **Tests.** `TestInventoryCheckSQLOnPostgres` (CI, synthetic seven nights) and `TestInventoryCheckFilesReadOnly`.
- **Open.** The owner ran the check on 2026-12-31. It runs from this PR's reviewed head, or from main after the merge, with the account ID at the hidden prompt only. Each further run (the after-check of 2026.12.5's recompute, #497) needs its own approval. `garmin-replay -inventory` reads the whole history; bounding it by date is its own PR, not done here.
- **Deploy.** Nothing: the merge deploys no service change. The script runs only on the owner's machine.
