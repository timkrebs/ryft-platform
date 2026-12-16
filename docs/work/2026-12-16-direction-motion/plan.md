# Direction web, step 5: the landing page moves, with the guards

Branch `web/direction-motion`, base `main` at `9a17c8d3` (#411 merged). Brief: package W, RFT-236; the owner's order
of work, step "Landing page, motion". PR title: `web: the Direction landing page moves, with the guards`.

## The lead's decisions (D9: decided, not asked)

1. **Motion values (handover open point 2).** The films' values live in one hand-written web file,
   `web/src/styles/direction-motion.css`, next to `direction-type.css`, as custom properties (durations, distances,
   the two curves) plus the choreography. The generated `--motion-quick/standard/slow` (250/400/600 ms) stay what
   they are, the app's control transitions (hover, press, focus), and keep that job on the Direction pages.
   **Why:** (a) only the hero's load animations have a duration at all; everything else is scroll-driven, where a
   duration becomes a length of scroll, so mapping 0.5–1.2 s onto 250/400/600 ms would change the one place the
   owner can see time and mean nothing elsewhere; (b) halving the hero's 1.0–1.4 s to 600 ms would no longer be the
   film the owner approved (D33 decision 4); (c) the app's values are for controls on a phone, the films are a web
   page's entrance, a job the app has no token for, the same reason the web type scale is web-only (D33); (d) asking
   the app to add tokens it would never use couples two repos for nothing. Recorded as an amendment paragraph under
   web D33 (no new number: numbers come from the head architect).
2. **Film time to scroll length: 1 s of film = 200 px of scroll.** The desktop film scrolls 4837 px in 20.5 s
   (about 236 px/s, in stages); 200 px/s keeps ranges short enough that nothing waits half-transparent on screen,
   and it reproduces the site's existing 18 px lag per 90 ms stagger (`gallery.css`). Start point: the film starts an
   element when its top edge is 100 px inside the window (bars 150 px), so a range starts at `cover 100px` (bars
   `cover 150px`) plus its lag, and ends one duration later.
3. **No blur.** The film sharpens the headline words from a blur (10 px, 6 px). The owner's rule "only transform
   and opacity move" is explicit and the blur isn't among its named exceptions (stroke-dashoffset for rings and the
   trend line), so the words rise and fade without the blur.
4. **Bars keep their drawn width; the motion is `scaleX(0 → 1)` from the left on top of it.** The rounded end is
   distorted only while the bar moves; at rest it is exactly the step-4 bar.
5. **The load animations (hero, navigation) sit inside the same two guards as the scroll ones** (the owner's rule:
   every start state inside both), so an engine without scroll timelines gets a still hero too.

## Ticket (implementer; Codex per the owner's 2026-12-08 rule, web-engineer as the fallback)

Build the choreography of `handover.md` → Motion on `/preview` only. Acceptance:
- Every row of the table is built or named as a difference with its reason (blur; the swipe is the visitor's).
- Every start state (opacity 0, translate, scale, scaleX 0, dashoffset) sits inside both `@media
  (prefers-reduced-motion: no-preference)` and `@supports (animation-timeline: view())`; nothing outside them hides
  or moves anything. An element that holds or contains the focus is not animated.
- Only transform and opacity move, plus stroke-dashoffset for the rings and the trend line. CLS stays 0.
- No script, no inline style, no new request, the CSP unchanged, colours only from `direction-` tokens.
- Tests: (1) a source test that proves the guard structure of the motion CSS and that no other Direction CSS file
  animates or hides; (2) e2e: with reduced motion every section and every animated element is visible and at rest
  (opacity 1, no transform, dashoffset at rest) at 390 and 1440; (3) e2e: in an engine without scroll timelines
  (the CSS served with the `@supports` condition made unsupportable) the same holds with motion allowed; (4) e2e:
  with motion on, every animated element reaches rest when scrolled into view, including at the end of the page;
  (5) a focused link inside a card that has not yet entered is visible.
- `make web-test web-build` and `make web-e2e` green; Lighthouse budgets hold.

## Review
code-reviewer (read-only, scoped to the diff). The lead checks the CSP, the guards and the copy (no copy changes
are expected in this step) and writes the reference comparison in `review.md`.

## Risks
- Scroll containers: `view()` binds to the nearest scroll container; an `overflow: hidden` crop or the mobile score
  row would make the timeline inactive (the element would not move, but also not be hidden: harmless, but not the
  film). Crops use `overflow: clip`, the score row a named view timeline.
- Elements near the page end must reach rest at maximum scroll (test 4).
- Local e2e lacks WebKit; CI runs it.

## Rollback
Revert the PR. No live page changes (only `/preview`).
