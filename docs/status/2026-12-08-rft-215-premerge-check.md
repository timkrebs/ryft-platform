## RFT-215 Pre-merge checks (2026-12-08, D428)

- **PR.** #349 (branch `ops/premerge-check`).
- **Done.** The pre-merge check reads declared prerequisites and verifies production smoke consent,
  new Secret Manager pins and containers, and migration and decision numbers. The PR template, deploy
  preflight and [operator runbook](../OPERATIONS.md#deploy-roll-back-rotate) point to the check. If `main`
  moves during the check, every check runs again against the new SHA.
- **Open.** The owner wires the documented launcher into the merge runner after this lands. Check and merge one PR
  at a time, stop on a non-zero exit and use `gh pr merge <pr> --match-head-commit <sha>` with the checked SHA.
- **Deploy.** Nothing to deploy: the merge ships a script and docs only.
