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
