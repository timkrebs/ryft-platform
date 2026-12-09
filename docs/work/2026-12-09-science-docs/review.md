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

# Codex r1 (2026-12-09), fixed in 9ae5fcb5

Base: #354 squash-merged as 6158bcbb; #359 now targets `main`. The PR's head had merged an older
`web/signal-atlas` (a218847b), so the branch merged a438028e and then `origin/main` (9bb16f1d).
Taking "ours" from the old head would have reverted #354's later atlas commits.

1. **[high] Probe the docs domain before the main release.** Fixed: `scripts/lib/docs_probe.sh`
   (overview 200, unknown path 404, CSP) runs after the ryftlab-docs release and before the ryftlab.de
   release, under `env -i`, from the checkout. The live drift step uses the same probe. Test:
   `science_docs_deploy_test.sh`: a curl stub; bad status, network error, a 404 that answers 200,
   duplicate or weakened CSP: only the docs deploy call, zero main calls.
2. **[high] Pin the main artifact to ryftlab-site.** Fixed: the main config needs the default site or
   `ryftlab-site` and no `target`; the docs config has no `target`. Test: `ryftlab-docs`, `other` and
   `target` in the main config give zero deploy calls with the switch off and on; `ryftlab-site` passes.
3. **[medium] The wellness notice on score pages.** Fixed: `home.scores.disclaimer` from en.json,
   above the method on Readiness, Recovery, Strain, Sleep and Baselines. Test: Vitest on the build, once
   per page, directly before `<article>`.
4. **[medium] Historical scores.** Fixed: the versions FAQ and the MDX Model versions bullet name the
   one-off 455-day rescore after 2026.12.3 (SCORING.md, OPERATIONS.md → Rescoring), the days outside it,
   and that readers should compare stored model versions. Test: Vitest on the MDX and the generated FAQ.
5. **[medium] CSP independent of the config.** Fixed: the six directives must each be `'none'`, exactly
   once, in the probe (200 and 404), in the emulator e2e (every 200 page and both 404s) and in a Vitest
   check of `firebase.docs.json`. The equality check stays for delivery.

Review classes: 1, 3, 5, 9 not applicable (public static pages, no account, queue or allocated
number); 2 tested (exports built for the other switch are refused); 4 tested (exact deploy and probe
call counts); 6 tested (probe failures stop the main release); 7 tested (only `on` probes and deploys
docs); 8 tested (the curl stub refuses Google credentials and the Actions token); 10 tested
(the notice and the rescore copy against SCORING.md).

# Codex r2 (2026-12-09), the last round

Codex r2 confirms the deploy ordering and the site pinning. Two findings, both fixed:

1. **[medium] Rescore copy names accounts without consent.** Fixed: the versions FAQ (`topics.mjs`) and
   the MDX Model versions bullet say the job rescores the last 455 days "for accounts with current
   consent to health-data processing" (`rescore.go`: `engine.Admits` skips the rest; SCORING.md →
   Consent). No German version of these passages exists. Test: `expectRescoreAdvice` requires the
   phrase and refuses "every account", on the MDX section and on the `versions` answer from source.
2. **[medium] CSP gate let img-src, style-src and connect-src widen.** Fixed: the probe, the Vitest
   check of `firebase.docs.json` and the emulator e2e now hold a table of nine directives: the six as
   `'none'`, plus `img-src 'self'`, `style-src 'self'`, `connect-src 'none'`, exactly once each. Test:
   `science_docs_deploy_test.sh` adds `img-src *`, `style-src 'self' 'unsafe-inline'`,
   `connect-src https:` and a missing `img-src`; each stops the main release (docs call only), and a
   guard fails the test if an edit leaves the policy unchanged.

Review classes: 1 tested (the published rescore copy matches the consent skip); 7 tested (widening any of the
three stops the main release); 10 tested (the copy against rescore.go and SCORING.md; no German passage);
2, 3, 4, 5, 6, 8, 9 not applicable (a static copy and a header check; no account state, queue, paid call,
log line or allocated number).
