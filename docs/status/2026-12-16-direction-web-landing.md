## The site in the Direction design: the landing page, still (2026-12-16, web D33 step 4)

- **PR.** Branch `web/direction-landing`, base `main` (#389 and #408 are merged; the branch started on #408's head
  and merged `origin/main` after it).
- **Done.** `/preview` is the whole landing page without motion: navigation, hero (Today in front and Sleep behind
  from 1180 px, one screen cut at the bottom below), four scores (ring, range, sample value, what it measures, inputs
  with weights, "How we calculate it" to its `/science` anchor; a CSS scroll-snap row below 640 px, a labelled
  keyboard-focusable region), In the app (Train as the picture, Journal and Insights as HTML and SVG panels), how it
  works, the Science card (Recovery's weights as bars), privacy, five native `details` (the first open), the beta
  card (Volt, the Health screen cut at the bottom), footer. Breakpoints: 640 (scores leave the row, two columns),
  960 (the shell's: desktop frames, three-column grids, two-column app grid), 1180 (four score columns, two phones).
  No script, no client component, no inline style, marketing CSP unchanged; `noindex`, not in the sitemap or
  `robots.txt`, linked from no live page. App pictures: `<picture>` AVIF and WebP in three widths
  (`web/public/direction/`), the hero's Today screen eager with `fetchpriority="high"`, the others lazy; the shadow
  and `border-radius` are CSS, on the radius measured on the files (160 px of 1205 on the phone screens, 72 px of 1095
  on the Train card). `tests/direction-landing.test.ts` (source, CSS and built page; added to CI's "Tests on the built
  site") and `e2e/direction-landing.spec.ts` (390, 768, 1024, 1440) pin it. `/preview` is in `lighthouserc.json` and
  the `links` script.
- **Shell changes.** `DirectionNav` and `DirectionFooter` take an optional `how` (the landing page points "How it
  works" at its own `#how`; the default stays `/#how`). The shell footer's columns were squeezed between 960 and
  1180 px (the third link group got no width, the legal lines overlapped): `direction.css` now gives the groups
  their 220 px each and the wordmark the rest, and the legal lines wrap. The 1440 layout is the drawn one.
  `direction-shell.test.ts` no longer counts `preview.html` among the live pages.
- **Copy decisions.** The site's copy wins; every line the design marks new stays only where the site already says it.
  Kept, with their source: the hero label, headline, lead, facts, the section titles and leads (`home.redesign.*`);
  the score names, ranges, texts, inputs and weights (`home.scores.items`: so "Last night's sleep performance",
  "Heart-rate reserve, minute by minute / TRIMP" and "Your need: learned base + strain + debt − naps / need" are
  the site's, not the drawn short forms; "actual" and "+ load" are the site's own); the wellness note
  (`home.scores.disclaimer`); Train, Journal and Insights texts (`home.features.*`); the step titles
  (`home.redesign.howSteps`) with the site's own sentences from `home.how.steps` under them; the privacy tiles
  "Hosted in the EU" and "No ads, analytics only if you agree" from `home.privacy.items`, and "Export and delete"
  with the clause of `home.redesign.privacyIntro`; the five FAQ items; the beta label "Public beta · opens 1 January
  2027" and the sentence "It will be free, places will be limited, and the app will change often." (`beta.preLaunch`);
  after the launch the label is `beta.title`, the lead `home.redesign.betaIntro`, and the button "How to join". Left
  out: "Trends" (the site says Insights), the drawn step texts, the drawn privacy tiles ("Services run in Belgium, the
  database in Frankfurt", "Export or delete", "No tracking" and their sentences), "Places are limited." as written (the
  site says it in `/beta`'s sentence above), and the short forms "learned" and "by the minute". The sample panels'
  labels "With" and "Without" are new labels of an illustration, no claim; the owner may want to look at them.
- **Judgement calls.** The hero button reads "Beta details" before the beta opens and "Join the beta" after, as the
  live homepage's does (`BETA_OPEN`, a build-time switch); the navigation button stays "Join the beta" as the live
  header's does. The Science weights are checked against `ARCHITECTURE.md` (all four, and Readiness 60 / 40) and
  `SCORING.md` (the 0.45 and 0.25, and the model version), because `SCORING.md` states only those two; the model is
  `content/science/en.mdx`'s (the brief's `meta.json` does not exist). Bars are drawn at their width (a class per
  value), not `scaleX`, because a scaled rounded end distorts; step 5 moves them. No `D<n>` entry.
- **Pictures are built, not committed (the lead's call).** The headless session could not run a separate image script
  (`make web-direction-images` and `npm run direction-images` need approval there), so `prebuild` runs
  `scripts/direction-images.mjs --if-missing`: from the committed sources in the package, with pinned sharp, into the
  git-ignored `web/public/direction/` (24 files, 4–42 KB AVIF each). A stamp in `node_modules/.cache` skips the work
  when sources, widths and encoder settings are unchanged. Unlike `public/screenshots/` nothing binary is committed
  twice; CI and `deploy.yml` build the same files. To move to committed files later, run the script once, commit the
  output and drop the prebuild step and the ignore line.
- **Open.** The review's reference
  comparison is `docs/work/2026-12-16-direction-landing/review.md`. The footer links "Support", "FAQ" and the
  legal pages still lead to the live pages; "How it works" leads to the landing's own section.
- **Next.** Step 5, the motion: the on-load hero animations, the scroll-driven section animations, the parallax,
  the bars and rings, all inside `@supports (animation-timeline: view())` and `prefers-reduced-motion: no-preference`.
- **Deploy.** Merging deploys the site through `deploy.yml`'s `site` job: `/preview` can be reached by its URL, and no
  live page changes.
