## main green after #352: the apply-lock test and smoke sync pages (2026-12-09)

- **PR.** `ci: the shared-lock test waits for the lock; smoke pages like the app` (branch `ci/main-green`).
- **Done.** CI run 48257857798 on main (`6c89de40`) failed in `test` and `smoke`; the deploy was held.
  - `test` (flaky): `TestSyncWorkoutUpdateAndRescoreShareApplyLock` read `wait_event` from a
    `pg_stat_activity` snapshot joined with a live `pg_blocking_pids`, so it could catch scoring in
    `ClientRead`. It now polls `pg_locks` for scoring's ungranted lock and requires this account's
    apply lock (7419005); another lock type or a 5 s timeout fails. CI runs it 50 times under `-race`.
  - `smoke` (code, in the smoke harness): 21 synthetic days hold 25,075 samples (one run on 2026-12-09;
    the count moves with the UTC hour), over #351's 25,000 per page: a correct 422. `scripts/lib/sync_pages.py` pages whole UTC
    days at 10,000 samples and 10,000 sleep segments; `smoke.sh` and `seed_demo.py` use it, and
    smoke prints the status and the (redacted) body of a refused page. The decoder is unchanged.
- **Open.** Nothing.
- **Deploy.** The merge deploys main as usual (`deploy.yml`); no migration, no service change.
