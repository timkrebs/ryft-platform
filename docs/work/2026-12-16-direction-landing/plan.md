# Direction web, step 4: the landing page, still, on the preview path

Branch `web/direction-landing`, stacked on #408 (`web/direction-shell`, head `42c05092`), which is stacked on #389
(`web/direction-tokens`, head `c254d6ec`). Both merged later on 2026-12-16, and the branch merged `origin/main`;
the PR's base is `main`.
Brief: package W, RFT-236; the owner's order of work, step "Landing page, still".

## Ticket (web-engineer)
Build every section of the landing page, without motion, at `/preview` (the preview root: at the switch it becomes
`/`). Use the parts from #408. The design draws 390 and 1440. In between, the grids reflow from four columns to two
to one. Screenshots at 768 and 1024 go to the owner.

Acceptance:
- Sections in order: navigation, hero (Today in front, Sleep behind; one screen on mobile), four scores (sideways
  scroll on mobile, CSS only), in the app (Train image, Journal and Trends as HTML/SVG), how it works, science (Carbon
  card, weights from `docs/SCORING.md` for the model in `content/science/meta.json`), privacy, FAQ (five `details`
  from `home.faq.items`, the first one open), beta (the Volt card with the Health screen), footer.
- App pictures: AVIF and WebP in three widths from `web/docs/work/2026-12-15-direction-web/images/`, with width,
  height and alt. The hero Today screen is eager with `fetchpriority="high"`, the rest are lazy. The corner radius is
  measured on the file, and the shadow is CSS. The note says "Illustrative app views with sample data."
- No script, only `direction-*` colours, the system font stack, the skip link, visible focus, text contrast of at
  least 4.5:1, no layout overflow at 390 / 768 / 1024 / 1440.
- `noindex`, not in the sitemap or `robots.txt`, linked from no live page, the marketing CSP unchanged. Links and
  Lighthouse include `/preview`.
- Copy: the site's copy wins. A line marked new stays only where the site already says the same thing; otherwise it
  is left out and named.
- `make web-test web-build` and `make web-e2e` pass. A reference comparison at 390 and 1440 goes in `review.md`, and
  screenshots at 768 and 1024 go in `docs/work/2026-12-16-direction-landing/`.

## Review
code-reviewer, scoped to the diff. The lead adds the CSP, robots, copy-claim and privacy checks.

## Risks
- Lighthouse LCP with the three phone images (the hero is 1205 × 2556 at 3×): widths must fit the drawn size.
- The beta label "opens 1 January 2027" must switch the way `/beta` does today, at build time.
- The stack: #389 and #408 must merge first.

## Rollback
Revert the PR. No live page changes.
