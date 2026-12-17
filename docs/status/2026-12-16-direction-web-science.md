## The site in the Direction design: the Science page (2026-12-16, web D33 step 7)

- **PR.** Branch `web/direction-science`, base `main` (d4f02440). Plan and review in
  `docs/work/2026-12-16-direction-science/`.
- **Done.** `/preview/science` in the Direction design: noindex, absent from the sitemap and robots.txt, no
  script, the marketing CSP unchanged, no image, no new request, cookie, form or storage.
  - **One text.** The page renders the live page's own `content/science/en.mdx`. The model (2026.12.4) and the
    "checked" date come from its front matter. `loadMdx` gained a text transform (the Direction route writes
    "RYFT") and a split before the first `h2` (the intro becomes the header's lead).
  - **All nine sections** in order: one reading per source, baselines and calibration, Recovery, Readiness,
    Strain, Sleep, Journal, model versions, limitations. "On this page" is a card on desktop and a native
    `<details>` row on mobile. Tables are table cards (stacked rows below 960 px). The Recovery weights get the
    drawn bars, sized from the table's own numbers. Formulas sit in formula cards and keep the site's MathML.
  - **Motion.** The header enters on load like Beta's. Table and formula cards rise, and the weight bars grow with
    `scaleX`, 120 ms apart. Every start state is inside both guards. Paragraphs, lists and the contents card stay
    still.
  - **Links.** The preview nav, footer, the landing's "Read the science" and its score cards point to
    `/preview/science`; no live page links into `/preview`.
- **Science text corrected against `docs/SCORING.md`** (live `/science` changes with the next deploy). Every number
  is traced in `docs/work/2026-12-16-direction-science/review.md`. Corrected:
  - the calibrating rule (L994–1000);
  - sex for Strain, now that privacy 2026-12-17 names it (L723–725);
  - late data also rescoring later days (L1995–2005);
  - "an early sign of illness" removed (no medical claims);
  - "curves" that are partly published;
  - the re-written workout copy (L56).
  The usual range per driver (D437, L961–985) is new in "Baselines and calibration".
- **Decided under D9** (web D33, "Settled in step 7"):
  - there is no `content/science/meta.json`, so the front matter is the source, and `web/CLAUDE.md` now says so;
  - one MDX for both templates;
  - the text corrections above;
  - English only (web D27).
- **Differences from the references** (1440 and 390):
  - the references draw three sections and shortened text; the page has all nine and the full text;
  - the formulas are MathML, not plain text, and a wide one scrolls inside its card;
  - "In words" is a paragraph under the first formula card;
  - the respiratory-rate row says "higher is worse";
  - the usual-range paragraph and the wellness line at the end are not drawn;
  - the intro has two paragraphs;
  - the contents dot stays on the first item (no script).
- **Tests.**
  - `tests/output.test.ts` (built site) checks the isolation, the nine ids and contents links, the model against
    SCORING.md, the bars against `en.mdx`, "RYFT", and the usual range.
  - `tests/content.test.ts` checks that legal texts are untouched, the branding both ways, URLs and `tex`
    attributes intact, and the split.
  - `e2e/direction-science.spec.ts` (Chromium) runs at 390 and 1440. It covers overflow, axe, table roles, focus
    rings, the skip link and contents links. It also checks that nothing is hidden with reduced motion or without
    scroll timelines, the bars scaling from the left, and that live `/science` is unchanged.
- **Open.**
  - WebKit can't test the Direction pages on the local emulator. The CSP's `upgrade-insecure-requests` makes it fetch
    the CSS from `https://localhost`, so every page renders unstyled there. A Safari check needs an https harness
    or a real device.
  - `docs/ARCHITECTURE.md` L417–419 still says no policy names sex for Strain (scoring-scientist).
  - SCORING.md's version table has no 2026.12.4 row.
  - The live homepage principle still says "the first 7 nights" (old site, goes at the switch).
  - `science-docs/topics.mjs` was not changed.
  - `/preview/science` is written in three places; the switch rewrites them.
- **Next.** Step 8, Documents and Support, after the owner merges this PR.
- **Deploy.** A merge deploys the site through `deploy.yml`'s `site` job (when `SITE_DEPLOY` is on). The preview is
  new, and live `/science` shows the corrected text and the usual-range paragraph. No service changes, nothing for
  the owner to run.
