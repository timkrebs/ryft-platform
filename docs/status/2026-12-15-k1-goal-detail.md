## K1 profile goal detail and focus metrics (2026-12-15, D436)

- **PR.** Branch `me/goal-detail-focus`.
- **Done.** `GET` and `PATCH /v1/me` serve the goal detail and its ordered focus metrics. A detail
  write updates both goal fields together. A goal-only write compares the compatibility of the
  current detail in SQL. The API contract, Swift mirror, schemas and package map record the addition.
- **Open.** The Postgres-backed store tests and the smoke run only in CI (no container runtime on
  the build Mac). The app can send the detail once its last `GET /v1/me` includes the key.
- **Deploy.** On merge, `deploy.yml` applies migration 0113 before rolling the API. No manual
  deploy step is required. Check the workflow with
  `gh run list --workflow deploy.yml --branch main --limit 1`. Reverting the PR leaves the
  nullable column in place so the previous API can continue writing `goal`.
