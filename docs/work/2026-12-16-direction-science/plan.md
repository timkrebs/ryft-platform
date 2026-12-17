# Direction web, step 7: the Science page (RFT-236, package W)

Brief: head architect, 2026-12-16. Base `origin/main` d4f02440 (#416 and #413 merged). One PR:
`web: the Direction Science page, nine sections, on the preview path`. Not merged by the lead.

## Ticket

`/preview/science`: the Direction template for the site's Science text, all nine sections (`sources`, `baselines`,
`recovery`, `readiness`, `strain`, `sleep`, `journal`, `versions`, `limitations`), with the parts from #408 and the
motion rules from #415. Owner: Codex writes (companion task), the lead verifies, runs the gate and the e2e.

## Acceptance

1. `/preview/science` builds, is `noindex`, absent from the sitemap and `robots.txt`, has no `<script>`, and is
   served by the marketing CSP; the preview nav, footer and landing Science card link to it.
2. One source: the page renders `content/science/en.mdx` (the live page's file), so every number is the one the live
   page carries; the model version and the "checked" date come from its front matter. The name is "RYFT".
3. All nine sections in order, each reachable from "On this page" (card on desktop, native `<details>` on mobile).
4. Tables are table cards; the Recovery weights table has bars that grow with `scaleX` from the left; formulas sit
   in formula cards (the site's MathML).
5. Motion only inside both guards; long text does not move; reduced motion and no scroll timelines leave the page
   complete; nothing focused is animated.
6. 390 and 1440 wide: no horizontal overflow; axe clean; contrast at least 4.5:1; visible focus.
7. The page states D437's usual range the way `docs/SCORING.md` → "Usual range per driver (D437)" does.

## Decisions under D9 (owner's rule of 2026-12-15)

- **`content/science/meta.json` does not exist.** The model lives in `content/science/en.mdx`'s front matter
  (`model: '2026.12.4'`), and `tests/science.test.ts` pins it to SCORING.md. The page uses that front matter.
- **One text for both templates.** The Direction page renders the same MDX, so the live and preview pages cannot
  drift. The name becomes "RYFT" only in the Direction rendering (the live page keeps "ryft" until the switch, D30).
- **Usual range (D437).** The live page did not state it. One paragraph is added to "Baselines and calibration"
  in `en.mdx`, worded from SCORING.md lines 961–985. It also reaches the live page with the next deploy: it is a
  correct statement of the current model, the site's rule is "science numbers from SCORING.md", and keeping one
  text beats a preview-only paragraph.
- **English only.** The site has no German Science page (web D27); the template is English.

## Risks

- MDX component mapping changes the live page: the Direction components are passed only on the preview route.
- Lighthouse on a long page with MathML. Mitigation: no images on this page.

## Rollback

Revert the PR: the live `/science` only loses the usual-range paragraph.

## Needs the owner

Nothing to run. Merge when green; the merge deploys the site (a preview page, noindex).
