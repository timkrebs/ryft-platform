# Step 5 review: the reference comparison and the gate (lead, 2026-12-16)

## Reference comparison (at rest, 1440 and 390)
Motion changes nothing at rest. The at-rest screenshots from `e2e/direction-landing.spec.ts` (reduced motion) at
1440, 1024, 768 and 390 were compared with `reference/landing-desktop.png` and `landing-mobile.png`, and with
step 4's `docs/work/2026-12-16-direction-landing/screens/`. The layout, sections, cards, rings, bars and pictures
are step 4's. The only change at rest is in the markup: the headline words are now inline-block `span`s, with the
same text, line breaks and accessible name (a unit test pins this).

What still differs from the reference. All of it comes from step 4 and is kept on purpose:
- The copy. The site's own copy wins (step 4's review): "Insights", not "Trends"; the site's step sentences, privacy
  tiles and FAQ items; "Beta details" and the `/beta` sentence before the launch; the long forms of the score inputs.
  The page is 6041 px tall at 1440, the reference 5737, because the site's copy is longer.
- The glow is 25 % Volt, not the drawn 55 %, so the hero's muted text keeps 4.5:1.
- The hero lead wraps differently in the system font, which stands in for Inter (D33).

## Motion against the films
Built per section: the navigation fades in on load (0.5 s). The hero headline words rise 44 px and fade (1.0 s,
55 % overlap). The pill, lead, buttons and facts rise 24 px, 0.65 s, 90 ms apart. These run as `@starting-style`
transitions, so focus can't replay them. The hero screens rise 140 px in 1.2 s (mobile 90 px in 1.1 s). On scroll,
Today moves 170 px and Sleep 120 px ahead over the first 820 px (mobile 70 px inside the crop). The glow grows
0.6 → 1 in 1.4 s and moves 160 px behind (mobile 90). Section headline words rise 28 px; pills, leads and notes
24 px. Score cards rise 64 px with scale 0.95, 110 ms apart; below 640 px they come in 110 px from the right on
the row's own timeline. Rings pop 0.3 → 1 with overshoot and a 120° turn, 0.3 s after their card. Score numbers rise
22 px, 0.25 s after their card. Train comes from the left 72 px (mobile rises 56 px, scale 0.96). Journal and
Insights come from the right 72 px (mobile rise). Journal bars and the Science weight bars grow with scaleX, 120 ms
apart. The trend line is drawn by a mask that scales X over 1.2 s, then the area fades in over 0.7 s. Steps and
privacy tiles rise 52 px with scale 0.96, 90 ms apart, and their icon tiles pop 0.4 → 1. The Science and beta cards
rise 44 px with scale 0.94. The beta screen rises 160 px inside its card. FAQ rows come from the right 56 px
(mobile rise 36 px). The footer rises 14 px.

Differences from the films, and why:
- **No blur on the headline words.** Only transform and opacity may move.
- **The trend line uses a mask, not dashes.** A `pathLength` dash on a non-scaling stroke drew only part of the line
  (review item 1). The mask is a transform.
- **The mobile swipe is not built.** It is the visitor's gesture.
- **Scroll pace.** On scroll, timing is distance: 1 s of film is 200 px of scroll.
- **The score row keeps its tab stop from 640 px up.** CSS can't change `tabIndex` by width (step 4's nit). It stays
  open.

## Gate on the final tree
`make web-test web-build` and `make web-e2e`, `make lint`, `go vet ./...`, `go test ./...`, `make cloudrun-check`
and `make smoke`. The final-run lines are in the status fragment and the PR body.
