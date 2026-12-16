## The site in the Direction design: the shell and parts (2026-12-15, web D33 step 3, D36)

- **PR.** Branch `web/direction-shell`, stacked on #389 (`web/direction-tokens`); it merges after #389.
- **Done.** `/preview/parts` shows the glass sticky navigation (solid Pure where `backdrop-filter` is missing),
  the footer, the wordmark, the 61 icons, buttons, pills, cards, icon tiles, the page header, the "On this page"
  card (a native `details` on mobile) and table cards. Its own root layout `(direction)`: system font stack,
  `direction-*` colours only, the skip link, no script, no motion. `noindex`, not in the sitemap, `robots.txt`
  unchanged, linked from no live page, served by the marketing CSP unchanged. Links and Lighthouse take it as an
  extra entry. `tests/direction-shell.test.ts` and `e2e/direction-preview.spec.ts` pin it. D36 records the choices.
- **Skipped tests.** The 80 skips on #389 were a fresh checkout without `out/`: `output.test.ts`,
  `legal-output.test.ts` and parts of `legal.test.ts` and `science-docs.test.ts` read the built site. After a
  build 16 skip, as on #388. CI runs them after the build with `REQUIRE_OUT=1`, which fails if `out/` is missing.
- **Open.** The reference comparison (`docs/work/2026-12-15-direction-shell/review.md`) lists what differs.
  The landing page uses these parts next.
- **Next.** Step 4, the landing page without motion, on `/preview/`, after #389 and this PR are merged.
- **Deploy.** Merging deploys the site through `deploy.yml`'s `site` job: `/preview/parts` can be reached by its
  URL, and no live page changes.
