# Review: the science docs (docs.ryftlab.de)

code-reviewer on 26f7ec1f (commits 8dcb2840 and 26f7ec1f; the merges of #354 and main excluded). No blockers.

## Should fix
1. **The deploy-step test ran only in `smoke`** (`make test-scripts`), whose PR filter doesn't cover
   `.github/workflows/deploy.yml`. A PR that edits only the site step would stay green and fail on main.
   **Fixed:** `science_docs_deploy_test.sh` also runs in `manifests`, beside `check_workflows_test.sh`.
2. **Turning the switch off leaves docs.ryftlab.de up**, unlinked and no longer checked live, with
   `Allow: /` in robots.txt. **Fixed:** web D32 and the README name the owner's command to take it down
   (`firebase hosting:disable --site ryftlab-docs --project ryftlab-site`).

## Nits
- Switching on and pushing without a `web/` change skips the deploy, and the live docs check goes red.
  Accepted: the README and the PR say to dispatch right after switching; red is the right signal.
- `hosting.mjs serve`: Ctrl-C killed Node before `finally`, leaving the staged copy in the temp dir.
  **Fixed:** serve mode ignores SIGINT in the parent (the emulator still gets it), so the cleanup runs.
- `matchesGlob` and dotfiles: harmless today (the guide has no dotfiles). Accepted.
- The live check step has no test. Accepted: it is exercised on the first run with the switch on.
- The off-site links carry no screen-reader cue. Accepted for now.

## Verified
The exact switch (unit, built output, deploy-step test), the formula test (11 formulas against
`renderFormula`, model and review date), the CSP against the pages, `hosting.mjs` staging and the
second emulator, the jq checks and the `find` guard, no secrets or IDs in logs.
