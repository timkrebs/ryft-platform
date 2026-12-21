# Review: the scroll moment (2026-12-21)

code-reviewer, read-only, on the uncommitted diff over origin/main c64f6627 (before the lead's fixes). No blockers.

## Should-fix

1. **03:00 in light text ends up over a light sky.** 03:00's window (`contain 25–55 %`, full between p ≈ 0.31 and
   0.46) overlaps the sky fade (`0–70 %`, ease-in-out): about 2.7:1 at p ≈ 0.40, 1.9:1 at 0.46, then it fades on
   Cloud. The e2e checks dark text over night, never light text over Cloud.
   → lead: the sky fades over `15–75 %`, 03:00 over `22–48 %`, and the e2e checks both directions.
2. **Phone sky gradient on the pin.** The 48 px transparent-to-carbon fade sits on the pinned element, so a band
   shows at the top of the screen for the whole night, not only at the hand-over from the hero.
   → lead: decided from the phone screenshots (see the PR).
3. **iOS Safari 26, `height: 100svh`.** With the toolbar collapsed the visible area is `lvh`, and a Cloud strip shows
   under the night. → lead: the sky and the light reach `calc(100svh - 100lvh)` below the pin. Needs a device check.

## Nits

- Short phones: `align-content: center` spills up and down when the content is taller than 100svh. → `safe center`.
- The D33 paragraph was missing from `web/docs/DECISIONS.md`. → lead adds it.
- The screenshot spec writes to `outputPath`; the lead copies to `web/docs/screenshots/scroll-moment/`. The dark-scheme
  shots equal the light ones (the Direction palette is fixed light). → kept, as the brief asks for both.
- The Tab-order e2e is close to vacuous (15 stops never reach `#how`); the "nothing focusable in the runner" check
  carries the weight. → kept; noted in the PR.

## Found sound

No ancestor overflow or transform blocks the pin; removing `.dl-how > div` from the rise entrance touched only the
stage. Negative margins cancel the gutter exactly (no horizontal overflow). The negative `scroll-margin-top` lands
the Morning link at p = 1; `#scores` unchanged. Static, reduced-motion and short-screen states are the old page plus
the drawn rings, with no pin. The guard unit tests fail without the guards. Every string exists in EN and DE.

## Review classes

7 (flags/config: the `@supports` and media fallbacks) and 10 (what the user reads) apply; 1–6, 8, 9 not applicable
(no health data, account, queue, outside call, secret or version number).

## Not verified without a browser (reviewer)

Contrast frames, Safari scroll timelines and `pathLength` on `<circle>`, fit at 320×568 and 375×548, the iOS toolbar
strip, motion on without scroll timelines.
