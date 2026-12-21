# One scroll moment on the home page: night into morning (2026-12-21)

Brief: head architect, 21 Dec (owner's "ja" at 08:06). Branch `web/scroll-moment` from origin/main c64f6627. Draft PR;
the merge (and so the deploy) is the owner's, after the screenshots.

## The lead's call: CSS scroll timelines, not a script

The brief asks for "a small client component" with one `requestAnimationFrame` loop. The site can't run one: every
public page is `script-src 'none'` (web D2, D20), `scripts/postbuild.mjs` fails the build on any `<script>` outside
`/admin`, and `e2e/direction-landing.spec.ts` asserts zero scripts on both homes. Opening the marketing CSP is a
security decision for the owner, not a side effect of a motion step.

So the moment is built the way the rest of the Direction motion already is (web D33, step 5): CSS scroll-driven
animations (`view-timeline` on a tall runner, `position: sticky` pin, beats as `animation-range` windows inside
`contain 0%–100%`). Every rule of the brief still holds, more strictly: no dependency, no script at all, the browser
runs the timeline off the main thread, only `opacity`, `transform` and `stroke-dashoffset` move, reduced motion and
browsers without scroll timelines get the static final state with no pin. Recorded as a paragraph under web D33 (no
new number: decision numbers come from the head architect).

## Where and what

The top of `#how` (`.dl-morning`: the 07:10 chapter time, "First, last night.", the body) becomes the stage. The hero
already ends in carbon, so the stage starts at night with no seam and ends on the page's Cloud, handing over to the
score selector below.

Beats (progress p through the pin, 0 = pinned, 1 = about to unpin):

| window | what moves |
|---|---|
| 0.15–0.75 | the night layer (carbon) fades out over Cloud (0.00–0.70 before review finding 1) |
| 0.00–1.00 | a soft white light rises at the horizon (peak 0.45) and is gone at 1 |
| 0.00–0.25 | the time reads 23:38 (night, light text) |
| 0.20–0.44 | 03:00 (0.25–0.55 before review finding 1) |
| 0.55–1.00 | 07:10 (the real chapter time, dark text) |
| 0.15–0.45 | the Recovery ring draws (82 %) |
| 0.35–0.65 | the Sleep ring draws (91 %) |
| 0.55–0.85 | the Strain ring draws (12.4 of 21) |
| 0.60–0.85 | the heading, the body and the ring labels fade in (dark on light; later with the sky) |

Times 23:38 / 03:00 / 07:10 and every number and label are strings already on the page (the sleep chart's axis,
`scores`, `sample`). No new words.

Runner: about 260svh desktop, about 200svh phone. `#how` gets a negative `scroll-margin-top` inside the same guard so
the "Morning" link of the chapter track lands on the finished morning, not at 23:38.

## Tickets

1. **web-engineer** (builder): markup in `Landing.tsx` (`Scores`), static styles in `direction-landing.css` (final
   state, no motion), all motion in `direction-motion.css` under the existing guards; unit tests in
   `tests/direction-motion.test.ts` if a rule needs it; e2e in `direction-landing.spec.ts` (pins, rings reach the end,
   reduced motion static, Tab order unchanged); a screenshot spec writing to `docs/screenshots/scroll-moment/`.
2. **lead**: gate (`make web-test web-build`, `make web-e2e`, platform gate), screenshots review, Lighthouse before →
   after (before = CI run 50659746609 on main: perf 1.00, a11y 1.00, CLS 0, LCP ≈ 1.33 s on `/` and `/de`).
3. **code-reviewer** (read-only): the diff against the brief, the site's rules and the review classes.

## Risks

- `position: sticky` dies under an ancestor with `overflow` other than visible/clip: the stage sits outside `.dl-hero`
  (which has `overflow: hidden`); check `.dl-how` and `.dl-main`.
- The existing `dl-rise` entrance targets `.dl-how > div`; it must not move the runner (a transform on the pin's
  ancestor, and a double animation).
- Contrast: text that fades in only over light; axe and Lighthouse colour-contrast run at the top and in reduced motion.
- Lighthouse performance must stay ≥ main's; no new images.

## Rollback

Revert the squash commit; the next `deploy.yml` run ships the site without the stage.

## Needs the owner

Look at the screenshots in the PR, then merge (the merge deploys the site).
