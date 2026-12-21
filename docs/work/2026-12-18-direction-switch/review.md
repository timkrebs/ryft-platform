# Review: the Direction switch

## code-reviewer, round 1 (2026-12-18)
Routing judged correct (one-hop /preview 301s, /de served with CACHE.pages, draft aliases still 301, /privacy
no-cache, app links and /h no-store, AASA unchanged, legal untouched, no /preview links in src).
1. Blocker: duplicate Playwright titles — `germanServed` now has '' (= /de), so explicit `/de` rows in
   `e2e/switch.spec.ts` and `e2e/pages.ts` duplicate it. Fix: drop the explicit rows.
2. Blocker: `e2e/routes.spec.ts` language-link loop over `germanServed` maps '' to `/undefined`. Fix: map '' to `/`.
3. Should-fix: `scripts/check-hosting.mjs` lists `/de` twice (explicit row + germanServed).
4. Should-fix: Lighthouse lost the 404 page; add an axe check of an unknown path.
Nit: `/preview/<p>.png` cache rule overrides the day cache (a 301 anyway).

Fixed by the lead in 85338c4f/ecdcf567 (also: url() join in postbuild, '' in german-paths, test fixes for the
root canonical `https://ryftlab.de`). Finding 4 left: Lighthouse covers `/sticker` instead; the 404 keeps its
e2e check in `switch.spec.ts`.

## code-reviewer, round 2 (re-verify)
No blockers, no should-fix. Findings 1–3 fixed, no new duplicates; '' handled by every consumer of the German
lists; the url() join resolves to the same files; no test weakened (the launch-content test moved to
`direction-beta.test.ts`/`beta.test.ts`). Nit: `e2e/hosting.spec.ts:53` checks `/de` twice in one test (harmless).
