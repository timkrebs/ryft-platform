# The home's scroll moment: tighter and smoother (2026-12-21)

Brief: head architect, from the owner's look after #444 ("the header animation and the rings below are much too far
apart, and the motion isn't smooth"). Draft PR, branch `web/scroll-moment-tighten`, from origin/main `cfa05880`.
The owner merges after his look on the iPhone and the Mac. No decision number in the brief: recorded as a paragraph
under web D33, as #444 was.

## Ticket (one, CSS and its tests; Codex writes, the lead verifies)

1. **Tighter.** Runner 170svh from 760px wide, 140svh below (was 260 / 200). Heading and body are there from the
   first frame of the stage, light on the night, and turn Carbon with the sky in one step where the two inks have
   equal contrast (p ≈ 47.5 %). The rings fill in order over the middle (10–50, 25–65, 40–80 %), the hours swap
   alongside (23:38 to 30 %, 03:00 14–44 %, 07:10 from 48 %). Desktop: time row across, heading and body stacked
   on the left, the rings on the right: one block. Phone: one column, less space between the parts.
2. **Smoother.** Every scroll-linked beat in the stage is linear (the film's ease-move has a slope of ~6 at its
   start: the first wheel notch drew most of a ring). Windows overlap. `stroke-dashoffset` stays (three 150 px
   SVGs; measured). The glass bar keeps its Carbon tint but drops `backdrop-filter` while it is over the stage (a
   fully opaque tint would turn the bar from grey to black at the stage's edges)
   (`timeline-scope` on `.dl-page`, range `entry 90%` to `exit 90%` of the runner).
3. Static state (reduced motion, no scroll timelines, short screens): unchanged.

## Acceptance

- `tests/direction-motion.test.ts`: the allowlist grows by `color` (only `dl-ink`) and `backdrop-filter` (only
  `dl-glass`), nothing else; runner ≤ 300svh still holds.
- `e2e/direction-landing.spec.ts`: heading and body visible in the viewport at p = 0; arcs ordered at p = 0.5
  (Recovery done, Sleep and Strain part-way, Sleep ahead); every visible text on the stage ≥ 4.5:1 against the sky
  at every 1/40 of p (the sky steps with the ink, review round 1); light hours only over a dark sky; the bar has no
  blur while pinned and its glass back at the top; the static state test unchanged.
- Shots before and after (1440 and 390, EN and DE, entry, p 0/25/50/75/100, end, reduced motion).
- Frame times before and after, Chromium (4x throttle, main-thread trace) and WebKit, stepped wheel and smooth.
- Lighthouse 1.00 / CLS 0 in `make web-e2e`.

## Risks and rollback

- Safari 26 on a real iPhone is unchecked (headless WebKit has no scroll timelines: it shows the static state).
- `timeline-scope` unsupported: the bar keeps its blur (no harm).
- Rollback: revert the PR; the site job redeploys main.
