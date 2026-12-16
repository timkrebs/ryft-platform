# Code review of step 5 (code-reviewer, read-only, 2026-12-16, uncommitted diff after Codex round 2)

Scope: `git diff` and the new `direction-motion.css`, `tests/direction-motion.test.ts`, `e2e/direction-motion.spec.ts`,
the status fragment. The lead had run `make web-test web-build` (green) and `make web-e2e` (green but for 4 WebKit
atlas tests: WebKit missing locally).

## Should fix
1. **Trend line may be incomplete at rest** (`Landing.tsx` `pathLength={1}` + `stroke-dasharray: 1 1`, with
   `vector-effect: non-scaling-stroke` and `preserveAspectRatio="none"`): `pathLength` dashes are sized in user units,
   the non-scaling stroke is drawn in screen units, and the SVG is stretched 1.4–2×, so at offset 0 the dash may cover
   only 1/scale of the line. Tests read only the computed offset. Fix: draw with a mask `rect` that scales X (a
   transform), and compare a motion-on screenshot of `.dl-trend` at rest with the reduced-motion one.
   **Status:** → Codex round 3.
2. **Focus replays the nav and hero load animations** (`direction-motion.css` nav and hero copy rules): with
   `:not(:has(:focus-visible))`, focus removes the animation and blur re-applies it from the start: the nav fades from
   0 again, the hero buttons hide for 270 ms. Fix: `@starting-style` transitions (run once at first style), and an
   e2e test that tabbing through the nav keeps opacity 1. **Status:** → Codex round 3.

## Nits
3. `overflow: clip` without a `hidden` fallback outside the guards (old Safari would stop clipping the beta and hero
   screens). Fix: `overflow: hidden; overflow: clip;`. → round 3.
4. `Words` splits on `\s`, which includes U+00A0. Fix: split on ASCII whitespace. → round 3.
5. The mobile score cards' 110 px sideways entrance widens the row's scrollable area while they enter. **Accepted**
   (the film's "come in from the right"; CLS stays 0; the row snaps once they are at rest).
6. Tests: add 768 (two-column scores with each card's own timeline); keyboard test also on a FAQ `summary` and a
   `.dl-score-link`, and the no-replay check; `expectStill`'s `> 50` should count only measured (boxed) elements.
   → round 3.
7. Docs: the D33 paragraph doesn't say the blur is dropped; the status fragment's "Open" is stale. → the lead.

## Re-verification (code-reviewer, read-only, after Codex rounds 3–5)
Items 1, 2, 3, 4 and 6 **resolved**. Item 1: the mask rect is inside both guards. At rest, with reduced motion, and
with no timeline support it has no transform, so the whole line shows. Its box is 4 user units wider than the line on
every side. There is one mask id, and its fill is a token (`mask-type: alpha`). Item 2: `@starting-style` is inside
both guards and applies only at first style, so neither focus nor a resize replays or hides anything. Item 3: the
fallback survives the build. Item 6: the focus test first asserts opacity 0, so it can't pass vacuously, and no flake
was found. Nits left open:
- `.dl-page { overflow-x: clip }` has no fallback, on purpose: `hidden` would break the sticky navigation.
- `readRest` may skip the mask rect when it has no client rects. The dedicated trend test covers it.
- The no-replay test runs at 1440 only.

## Checked and sound
Every keyframe and animation is inside both guards (source test proves the nesting, e2e proves both fallbacks; the
no-timeline rewrite cannot pass vacuously). No timeline binds to a non-scrolling container; a missing named timeline
leaves an element static, never hidden. Footer, beta card and its screen finish at maximum scroll. Load (`translate`/
`scale`) and parallax (`transform`) don't collide; the parallax sits on the image, not on the phone with
`translateX(-50%)`. The hidden Sleep phone doesn't animate. Accessible name and spaces of the headline are kept. Glow
contrast unchanged. No new D-number.
