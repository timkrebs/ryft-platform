## HRV chart baseline on a missing-reading day (2026-12-31)

- **PR.** `fix/hrv-trend-baseline-gap` follows the chart review finding on #497.
- **Done.** Read the latest non-null baseline of the chart's selected method independently of its points, in the same bounded statement. Gaps remain gaps; no method or account is mixed. No scoring, stored score, migration, or rescore change.
- **Open.** Exact-head PostgreSQL CI; owner review and confirmation that the model-release freeze is lifted before merge. No live data or recompute was used to verify this fix.
- **Deploy.** Do not merge during #497's freeze. Once the owner releases the freeze and CI is green, the usual deploy.yml runs on main.
