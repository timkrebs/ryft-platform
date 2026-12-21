# Measurements: before (origin/main cfa05880) and after (this branch)

`web/e2e/scroll-moment-perf.spec.ts` inside `make web-e2e` (Hosting emulator, headless Chromium, 4x CPU throttle,
`/` only). Pass = from one screen above the runner to its end. Wheel = 100 px notches 120 ms apart; smooth = one
`scrollTo({behavior: 'smooth'})`. Frames = rAF intervals; main = main-thread ms summed over the pass (trace).

| size | mode | runner px | frames (n / p95 / max / >20 ms) | Paint ms (count) | style + prepaint ms |
|---|---|---|---|---|---|
| 1440×900 before | wheel | 2340 | 310 / 16.8 / 50.0 / 1 | 10.3 (53) | 28.8 + 30.0 |
| 1440×900 after | wheel | 1530 | 226 / 16.7 / 66.6 / 1 | 14.7 (30) | 26.0 + 26.9 |
| 1440×900 before | smooth | 2340 | 67 / 16.7 / 16.8 / 0 | 9.1 (26) | 10.0 + 12.8 |
| 1440×900 after | smooth | 1530 | 59 / 16.8 / 16.8 / 0 | 6.9 (26) | 13.3 + 10.5 |
| 390×844 before | wheel | 1688 | 233 / 16.8 / 66.6 / 5 | 16.2 (47) | 21.2 + 21.8 |
| 390×844 after | wheel | 1182 | 184 / 16.8 / 50.0 / 4 | 9.5 (32) | 34.1 + 25.2 |
| 390×844 before | smooth | 1688 | 61 / 16.8 / 16.8 / 0 | 7.2 (27) | 3.4 + 8.7 |
| 390×844 after | smooth | 1182 | 55 / 16.7 / 16.8 / 0 | 6.3 (27) | 7.9 + 9.2 |

Reading: neither build drops frames in a smooth scroll; the single 50–67 ms frame per wheel pass is the first wheel
event in both. Paint on the main thread is 6–16 ms over a whole pass (well under 0.1 ms a frame), so the rings'
`stroke-dashoffset` is not the cost, and it stays. The roughness was the mapping from scroll to progress, not the
frame rate: the old rings ran `cubic-bezier(0.16, 1, 0.3, 1)` over 30 % of 160svh (432 px at 900 px high), and the
first 100 px notch of a ring's window drew 80 % of it. Now each ring is linear over 40 % of 70svh (252 px): 40 % per
notch, and the windows overlap so the eye follows three moving parts, not one jump. The sky moves a little faster per
notch than before (26 % of its fade per notch, was ≤ 19 % at the steepest point of its ease-in-out) because the
runner is 35 % shorter.

Hypotheses from the brief, at the source:
1. Wheel notches jump: confirmed by the timing functions (above); fixed with linear, overlapping windows.
2. `stroke-dashoffset` paints on the main thread: true, but measured at ≤ 0.1 ms a frame; kept.
3. The bar's `backdrop-filter: blur(20px)` over a changing full-screen layer: plausible on a GPU, not measurable in
   headless Chromium (the blur runs in the compositor, outside the main-thread trace; frame times did not move). The
   blur is now off while the stage is pinned (only flat sky under the bar, so it looks the same).
4. `bottom: calc(100svh - 100lvh)` on iOS: `svh` and `lvh` are fixed per viewport, so the toolbar collapsing doesn't
   relayout the sky. Whether Safari repositions the sticky pin smoothly as the toolbar collapses needs the iPhone.

WebKit: not measurable locally. The marketing CSP's `upgrade-insecure-requests` makes WebKit fetch the emulator's
`http://localhost` stylesheets over https, so it renders the page unstyled (Chromium exempts localhost). The WebKit
lines in the logs measured that unstyled page and are discarded. WebKit numbers need the https site (live = before).
Lighthouse after: `/` and `/de` performance, accessibility, best practices 1.00, CLS 0 (SEO 0.92 is the local
`robots-txt` audit against the emulator, as on main).
