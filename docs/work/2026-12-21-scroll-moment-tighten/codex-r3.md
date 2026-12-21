# Codex task r3: two layout refinements on the pinned stage (same worktree, uncommitted r1+r2 change)

## Traps (read first)

1. **`make smoke` before the push.** The lead runs the gate; you don't push or commit.
2. **Numbers come from the head architect.** No `D<n>`, no DECISIONS.md edits.

Same rules as r1/r2 (`codex-r1.md`, `codex-r2.md` in this folder). You may change ONLY
`web/src/styles/direction-motion.css`, and only the pinned-stage rules inside `@media (min-height: 520px)`.

## What the shots show (`web/docs/screenshots/scroll-moment-tighten/after/en-desktop-100.jpg`)

1. On desktop the rings (column 2, `grid-row: 2 / span 2`, ~240 px tall) are taller than heading + body, so grid
   track sizing spreads their extra height over rows 2 and 3: a ~65 px gap opens between the heading and the body.
2. The stage block sits at the geometric centre; it should sit a little higher (less dark band after the hero, and
   the phone stage no longer low).

## Changes

1. Desktop (≥ 760px) pinned grid: `grid-template-rows: 1fr auto auto auto 1fr`. Time row `grid-row: 2`, `h2`
   `grid-row: 3`, `p` `grid-row: 4`, rings `grid-row: 3 / span 3` with `align-self: start` (ring tops level with the
   heading's top). Why this works (put it in a short comment): an item that spans a flexible track gives its extra
   size only to the flexible track (CSS Grid §12.5, step 4), so rows 3 and 4 stay the heading's and the body's own
   height and the rings' overflow goes into the bottom `1fr`; the two `1fr` rows centre the text block.
   `align-content` no longer matters there; leave the shared rule as it is.
2. Lift: the pinned `.dl-morning`'s bottom padding becomes `clamp(32px, 14svh, 144px)` (was
   `clamp(16px, 4svh, 48px)`), for both widths. The short-phone rule (≤ 640px high) must still fit the whole stage:
   check the 320×568 case by arithmetic and, if it gets tight, keep the old bottom padding inside that media query.
3. Nothing else. Run `make web-test web-build`; report the diff and the last lines; review classes 7 and 10 as before.
