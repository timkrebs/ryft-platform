# Codex task r2: review fixes on your r1 change (same worktree, same branch, still uncommitted)

## Traps (read first)

1. **`make smoke` before the push.** The lead runs the gate; you don't push or commit.
2. **Numbers come from the head architect.** No `D<n>`, no DECISIONS.md edits.

Same rules as r1 (`docs/work/2026-12-21-scroll-moment-tighten/codex-r1.md`): CSS only plus its tests, tokens only,
no script, no copy, no static-stage changes, no `npx prettier` (keep printWidth 110). You may change ONLY
`web/src/styles/direction-motion.css`, `web/tests/direction-motion.test.ts`, `web/e2e/direction-landing.spec.ts`.
The review is in `docs/work/2026-12-21-scroll-moment-tighten/review.md`.

## Fixes

1. **The sky steps with the ink, so every ink stays ≥ 4.5:1.** Two fixed inks can't both reach 4.5:1 at one sky
   opacity (4.27:1 at the crossover), so the sky jumps across the gap at the same 45.8 % as `dl-ink`:
   ```css
   @keyframes dl-sky {
     from { opacity: 1; }
     45.8% { opacity: 0.565; animation-timing-function: step-start; }
     45.81% { opacity: 0.515; }
     to { opacity: 0; }
   }
   ```
   Check in a comment: Carbon at 0.565 over Cloud gives white 4.6:1; at 0.515, Carbon text 4.6:1 (white needs the
   composite's luminance ≤ 0.183, Carbon ≥ 0.209, i.e. s ≥ 0.558 and s ≤ 0.525). Update the 45.8 % comment above
   `dl-ink` accordingly. The sky keyframe's `animation-timing-function` is allowed by the unit test already.
2. **The horizon light starts after the flip**: `.dl-glow` range `contain 48% contain 100%` (so light ink is never
   over it). Update the windows table in the long comment.
3. **The bar's blur is off only while the stage is pinned**: range `contain 0% contain 100%` (was `entry 90% exit
   90%`); update its comment (the pinned stage shows only the sky under the bar; outside the pin, content slides
   under the bar and the glass blur is wanted).
4. **Pinned rules win by specificity, not file order**: the pinned rules that override static ones in
   `direction-landing.css` (`.dl-morning > .dl-rings` margin/grid, `.dl-morning h2 + p` margin, `.dl-morning > p`,
   `.dl-morning h2`, `.dl-morning .dl-time` grid placement) get a `.dl-runner > ` prefix (e.g.
   `.dl-runner > .dl-morning > .dl-rings`), so each is strictly more specific than its static counterpart.
5. **Tests** (`e2e/direction-landing.spec.ts`, the scroll-driven describe):
   - The contrast loop checks every visible text of the stage, not only h2 and p: `.dl-morning h2`,
     `.dl-morning > p`, each `.dl-ring-text` (`span` and `b`), `.dl-rings > small`, and `.dl-time > time`; skip an
     element whose computed opacity (its own times its ancestors' up to `.dl-morning`) is < 0.5. Threshold **4.5**.
     Background stays the sky composite over Cloud (the glow now only shines behind dark ink, where it raises
     contrast).
   - Drop the vacuous `expect(start.heading).toBe(1)`; instead assert at p = 0 that h2 and p have opacity 1 AND are
     inside the viewport (bounding box within `0..innerHeight`).
   - In "pins …": at p = 0.5 the bar's `backdrop-filter` is `none` on both `.dx-nav` and its `::before`
     (`getComputedStyle(el, '::before')`); after scrolling to the top of the page (y = 0), the element that carries
     the blur at that width (`.dx-nav` from 960px, its `::before` below) has a `backdrop-filter` that is not `none`.
   - `web/tests/direction-motion.test.ts`: assert `dl-sky` has exactly one `step-start` at `45.8%`, the same offset
     as `dl-ink`.
6. Run `make web-test web-build` (if Prettier flags a file you didn't touch, run the remaining checks as in r1 and
   say so). Read your diff against the review classes again (7 and 10 apply; the rest are not applicable). Report
   the diff summary and the last lines.
