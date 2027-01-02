## The four pilot flags protected (2026-12-31, D483)

- **PR.** `feat/pilot-flags-guard` (draft). Brief P0-b: section 1 of the pilot handoff.
- **Done.**
  - The four pilot keys are allow-list only with at most one account, and a stored second id turns a key off.
  - `PUT` and `DELETE /v1/admin/flags/{key}` take `If-Match` and `If-None-Match: *` and answer `412 flag_changed`.
  - Admin routes log the route pattern, not the id.
  - `GET /v1/admin/users/{id}` gains `blocked`.
  - `beta_flags.py` manages the pilot keys separately, with no PUT for a valid row and a block before the first write.
  - The script reads the target only from `BETA_PILOT_ACCOUNT_FILE` and adds `--pilot-assign` and a stop-only `--pilot-stop`.
  - Writes and restore entries are conditional, and no id is printed.
- **Open.** Waits for the Garmin freeze to end (files in `backend/internal/store`). #431 must keep `hydration.enabled`
  in the pilot set. Postgres tests first ran in CI.
- **Deploy.** Merge only after the head architect reports the 2026.12.5 after-check done. `deploy.yml` rolls api
  (no migration). Then, from the operator machine with `BETA_PILOT_ACCOUNT_FILE` set, preview first:
  `python3 -I scripts/beta_flags.py`. Never `--apply` without the owner.
