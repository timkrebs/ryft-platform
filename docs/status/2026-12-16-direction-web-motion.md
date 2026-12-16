## The site in the Direction design: the landing page moves (2026-12-16, web D33 step 5)

- **PR.** Branch `web/direction-motion`, base `main` at `9a17c8d3` (#411). The plan, code review and reference
  comparison are in `docs/work/2026-12-16-direction-motion/`.
- **Done.** `/preview` moves as the films show, in CSS only (`web/src/styles/direction-motion.css`):
  - **On load:** the navigation fade, the hero words, then the pill, lead, buttons and facts (`@starting-style`
    transitions, so focus never replays them), and the rise of the hero screens and the glow.
  - **Parallax** over the first 820 px of scroll (`scroll(root)`).
  - **On scroll** (`view()` and named timelines): every other entrance. The section words, pills and leads; the
    score cards with their rings and numbers (below 640 px, from the right on the row's own timeline); Train,
    Journal and Insights; the bars (scaleX over their drawn width); the trend line (a mask that scales X), then its
    area; the steps and privacy tiles with their icon pops; the Science card and its weight bars; the FAQ rows; the
    beta card and its screen; the footer.
  - **Guards:** every start state sits inside both `@media (prefers-reduced-motion: no-preference)` and
    `@supports (animation-timeline: view())`, and an element that holds or contains the focus is not animated. Only
    transform, translate, scale and opacity move. Crops are `overflow: clip`, with a `hidden` fallback, so no
    timeline binds to a crop.
- **Decided under D9** (web D33, the paragraph "Settled in step 5"):
  - The film's values live in one web file. The app's 250/400/600 ms stay with controls.
  - 1 s of film is 200 px of scroll. Ranges start 100 px inside the window (bars 150 px).
  - No blur, because only transform and opacity may move.
  - Bars keep their drawn width.
  - The load entrances sit inside both guards too.
- **Differences from the films:**
  - No blur on the words.
  - The trend line is drawn by a mask, not by `stroke-dashoffset`: dashes drew only part of the line on its
    non-scaling stroke.
  - The mobile swipe is the visitor's own.
  - Timing on scroll is distance, not time.
- **Tests.**
  - `tests/direction-motion.test.ts` (source and built page; in CI's "Tests on the built site") proves both guards
    around every keyframe, animation, transition and `@starting-style`, the focus exclusion, and the allowed
    properties.
  - `e2e/direction-motion.spec.ts`, at 390, 768, 1024 and 1440:
    - with reduced motion, every section and every animated element is at rest;
    - in an engine without scroll timelines (the CSS served with the `@supports` made unsupportable, the rewrite
      counted), the same;
    - with motion, every entrance reaches rest, the beta card and footer at maximum scroll, no sideways scroll, CLS 0,
      and axe clean after the entrances;
    - focusing a link, a summary or a score link before its entrance shows its card;
    - tabbing through the navigation and the hero doesn't replay them;
    - the trend at rest is the same picture as under reduced motion, and its mask covers the stroke.
  - The step-4 spec now measures the page at rest, with reduced motion.
- **Open.**
  - The score row's tab stop from 640 px up (CSS can't change `tabIndex` by width).
  - Hover lift on cards: not in the films, not built.
  - Locally, the 4 WebKit atlas e2e tests can't run (WebKit isn't installed; CI installs it). `make smoke` reaches
    no stack (this Mac has no container runtime), so CI's `smoke` job is the proof.
- **Next.** Step 6: Beta, both states (before and from 1 January 2027, switched the way `/beta` does it today), and
  German.
- **Deploy.** A merge deploys the site through `deploy.yml`'s `site` job. Only `/preview` changes; no live page does.
