## The site in the Direction design: FAQ, Open in RYFT, Sticker and the 404 page (2026-12-16, web D33 step 9)

- **PR.** Branch `web/direction-faq`, base `main` at `d4f02440` (#413). #420 (Science) and #421 (documents and
  support) were still open, so this step starts from `main` and leaves their files alone. Plan and reference
  comparison: `docs/work/2026-12-16-direction-faq/`.
- **Done.**
  - Four preview pages, noindex, not in the sitemap, linked from no live page, no script: `/preview/faq`,
    `/preview/open`, `/preview/sticker`, `/preview/not-found` (`src/components/direction/Pages.tsx`,
    `src/styles/direction-pages.css`).
  - The FAQ renders all ten items of the site's list, grouped by topic in the drawn order, the first one open.
    Questions, answers and links are the live strings with only the name in capitals. A built-site test compares
    them with `/faq` word for word and pins the withdrawal answer (privacy 2026-12-17, #413) exactly.
  - Open keeps the live switch (TestFlight only with `BETA_OPEN=1` and a link) and, like Sticker, `noindex`,
    `nofollow` and `referrer: no-referrer`; an e2e test proves a click sends no Referer. Sticker shows both
    languages on one page, as live.
  - Motion as the other subpages: the header and the card come in on load, the icon tile pops, FAQ topics and rows
    rise as they enter. Every start state is inside both guards; a focused element is not animated.
  - Decided under D9 (web D33, "Settled in step 9"): navigation and footer on Open and Sticker; "On this page"
    instead of the drawn "Topics"; "How do I join?" rendered though not drawn; the 404 preview is a 200 page; the
    subpage motion values are a test-pinned copy of `direction-motion.css`.
- **Open.**
  - The switch (step 10) needs the owner's go. Then: `/open` and `/sticker` take these pages (Hosting's
    universal-link rewrite keeps pointing at `open.html`), `global-not-found.tsx` takes the 404 card in its own
    root document, the motion copy in `direction-pages.css` folds into `direction-motion.css`, and the footer's
    FAQ link points at the new page.
  - Locally, 3 e2e tests on live pages failed (WebKit on the local emulator, two phone timeouts); CI's `web-e2e`
    run is the proof, Lighthouse included. `make smoke` reaches no stack on this Mac (no container runtime); CI's
    `smoke` job is the proof.
- **Deploy.** Nothing to deploy by hand: the merge ships the four preview pages with `deploy.yml`'s `site` job.
  No live page changes.
