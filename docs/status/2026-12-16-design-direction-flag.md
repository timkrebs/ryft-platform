## The flag app.design_direction for the beta cutover (2026-12-16, D439)

- **PR.** #TBD, branch `flags/design-direction`.
- **Done.** Migration 0115 seeds `app.design_direction` dark (enabled, 0 %, an empty allow-list). The
  beta flag script holds it until `--design-direction` (the owner's flip, gate G2), puts the retired
  `app.design_ryft` off and no longer takes `--design-ryft`. The API contract, the config and
  migration tests, the script's tests and the runbook (**The Direction cutover**) record it.
- **Open.** The Postgres-backed tests and the smoke run only in CI (no container runtime on the build
  Mac). The owner flips the flag on 2026-12-21; until then every account sees the current design.
- **Deploy.** On merge, `deploy.yml` applies migration 0115 before rolling the API. No manual deploy
  step is required. Check the workflow with
  `gh run list --workflow deploy.yml --branch main --limit 1`. Reverting the PR leaves the row in
  place. The flip and the flip back are in `docs/OPERATIONS.md` → **The Direction cutover (G2, D439)**.
