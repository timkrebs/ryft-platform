**Draft: the owner merges after a look on the iPhone and the Mac. The merge deploys the site.**

The owner's finding after #444: "the header animation and the rings below are much too far apart, and the motion
isn't smooth." CSS only; no script, copy, media or dependency. Static state (reduced motion, no scroll timelines,
screens under 520 px high) unchanged.

## Tighter

- Runner **170svh** from 760 px, **140svh** below (was 260 / 200): p runs over 70svh / 40svh.
- Heading and body are on the stage from its **first frame** (light on the night). Desktop is one block: time row
  across, heading and body stacked left, rings right (was: body alone in the right column, rings in a row below).

| p | what moves (all linear) |
|---|---|
| 0–30 % | 23:38 fades out |
| 14–44 % | 03:00 in and out, over a dark sky |
| 10–50 / 25–65 / 40–80 % | Recovery, Sleep, Strain rings draw (overlapping); each label rises at its ring's start |
| 20–80 % | the night fades to Cloud; **at 47.5 %** the ink steps Pure → Carbon and the sky steps 56.5 → 51.5 % with it |
| 48–78 % | 07:10 and "Morning" |
| 48–100 % | horizon light (after the step) |
| 80–100 % | the finished morning holds |

Two fixed inks can't both reach 4.5:1 on one grey (4.27:1 at the crossover), hence the joint step: every visible
text on the stage is ≥ 4.5:1 at every 1/40 of p (e2e).

## Smoother

- **Linear, overlapping windows.** The film's ease-move has a start slope of ~6: on a scroll timeline the first
  100 px wheel notch drew **80 %** of a ring; now **40 %**.
- **`stroke-dashoffset` stays**: main-thread paint is 6–16 ms over a whole pass (< 0.1 ms a frame).
- **The bar drops its blur while the stage is pinned** (`timeline-scope` on `.dl-page`), keeping its tint, so it
  looks the same over the flat sky.

Frame times (headless Chromium, 4× throttle, `docs/work/2026-12-21-scroll-moment-tighten/measurements.md`): no
dropped frames in a smooth scroll before or after; one 50–67 ms frame per wheel pass in both (the first event).
The roughness was the scroll-to-progress mapping, not the frame rate. **WebKit could not be measured locally**:
the CSP's `upgrade-insecure-requests` makes it fetch the emulator's http stylesheets over https (unstyled page).

## Shots

`web/docs/screenshots/scroll-moment-tighten/{before,after}/`: 1440 and 390, EN and DE, entry, p 0/25/50/75/100,
end, reduced motion. Look at: `after/en-desktop-100.jpg` (one block), `after/de-phone-050.jpg` (mid-moment, after
the step), `after/en-desktop-000.jpg` (the night with the heading present).

## Tests

`tests/direction-motion.test.ts`: `color` only in `dl-ink`, `backdrop-filter` only in `dl-glass`, both steps at
45.8 %. `e2e/direction-landing.spec.ts`: heading and body in view at p = 0, ring order at p = 0.5, contrast ≥ 4.5:1
per 1/40 of p, the bar's blur off while pinned and back at the top.

## On merge

`deploy.yml` runs its `deploy` job as on every merge to main; this PR has no migration and no service code. The
`site` job deploys `out/` to Firebase Hosting (while `SITE_DEPLOY` is `on`) and checks ryftlab.de live. Nothing for
the owner to run.

## Only a device can show

Safari 26 on the iPhone: scroll timelines with the toolbar collapsing (the sticky pin, `svh`/`lvh`), the ink step
in sync with the sky (`color` on the main thread, opacity on the compositor), and how a real wheel and trackpad
feel on the Mac.
