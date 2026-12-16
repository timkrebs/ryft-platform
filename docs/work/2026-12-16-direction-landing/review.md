# Direction web, step 4: review of the landing page, still

Scope: `/preview` against `reference/landing-desktop.png` (1440) and `reference/landing-mobile.png` (390) of the package
`web/docs/work/2026-12-15-direction-web/`. Screenshots are the full-page ones of `e2e/direction-landing.spec.ts`
(`testInfo.outputPath('landing-<w>.png')`), with the pictures built by `prebuild`, copied by the lead to
`docs/work/2026-12-16-direction-landing/screens/landing-{390,768,1024,1440}.png`. The owner's look at 768 and 1024:
`screens/landing-768.png` and `screens/landing-1024.png`.

## Reference comparison

"Step 5" means the motion step; "choice" means deliberate and staying.

| # | Where | Reference | Build | Why | Waits for step 5, or choice |
|---|---|---|---|---|---|
| 1 | Hero buttons, before 1 Jan 2027 | "Join the beta" | "Beta details" | `/beta` before the launch has no steps to join; the live homepage's hero switches the same way (`BETA_OPEN`) | choice (follows `/beta`) |
| 2 | Hero, 960 to 1179 px | not drawn | one screen (Today) below the text; two phones from 1180 | the two phones need 520 px beside a 540 px text column | choice |
| 3 | Hero glow | a soft Volt radial from the top right | the same, `color-mix` of the Volt token, 640 px tall; static | no alpha token exists | choice; parallax and the grow-in are step 5 |
| 4 | Score cards: inputs | short forms ("Sleep performance", "learned", "by the minute") | the site's own labels, which wrap to two lines on narrow cards ("Last night's sleep performance", "Heart-rate reserve, minute by minute", "Your need: learned base + strain + debt − naps") | the site's copy wins | choice |
| 5 | Score cards: the first line | Readiness text "How ready you are for today's strain." | the site's longer sentence ("…: the number at the top of Today.") | the site's copy wins | choice |
| 6 | Score cards: ring | an open ring of about 36 px with a round cap | a 40 px circle track and an arc at the sample's share (78 %, 82 %, 91 %, 12.4 of 21) | the design draws the arc, not its exact angle | choice |
| 7 | Wellness note | "Illustrative data. RYFT is a wellness app, not a medical device. Its scores are estimates, not a diagnosis." | the same, plus the site's last sentence "Talk to a doctor about symptoms." | the site's disclaimer is one string | choice |
| 8 | In the app: third card | "Trends" with a new sentence | "Insights" with the site's text | "Trends" is new copy | choice, until the owner decides |
| 9 | Journal text | two sentences | the site's longer paragraph (habits, the 90 % interval, "not proof of a cause") | the site's copy wins; it carries the honest-uncertainty line | choice |
| 10 | Journal on mobile | a card listing five habits (Alcohol, Stress, Late meal, Caffeine, Screen before bed) with their sample effects | the desktop panel (Alcohol only), at every width | the extra rows are sample numbers the site does not state; one panel keeps the markup single | choice; the owner may want the five rows |
| 11 | Train card | the picture in a Cloud panel inside the card | the same; the picture is drawn at most 365 px wide, centred in the panel | as drawn | none |
| 12 | How it works: texts | three new sentences | the site's own sentences (the first clause of the step 1 and 2 texts, the whole step 3 text) | the three step texts are new copy | choice |
| 13 | Privacy tiles | "Hosted in the EU / Export or delete / No tracking" with new sentences | the site's three: "Hosted in the EU", "Export and delete", "No ads, analytics only if you agree" with their sentences | the drawn tiles are new copy; "No tracking" would over-state what the app does (usage analytics only with consent) | choice |
| 14 | Privacy title | two lines | two lines (the title is limited to 11 em) | | none |
| 15 | FAQ | five drawn questions | the five of `home.faq.items`, the first one open, full answers | as the brief says; the first answer is long, so the first row is taller | choice |
| 16 | FAQ mark | circled plus and minus | a 28 px circle with two bars, the upright bar gone when open | no minus icon in the set | choice |
| 17 | Beta card: label, lead | "Public beta · opens 1 January 2027", "Try RYFT for iPhone in the free beta on TestFlight. Places are limited." | before the launch: the label and "It will be free, places will be limited, and the app will change often." (`/beta`'s sentence); after: "Public beta", the site's "Try RYFT for iPhone in the free, invite-only beta.", "How to join" | `/beta` does not invite anyone before the launch | choice |
| 18 | Footer | wellness line centred, three columns at 620, 840 and 1060 | the same positions at 1440 (the wordmark column is the rest); the legal lines are a wrapping row | the shell's columns squeezed between 960 and 1180 px | choice |
| 19 | Pictures | the real screens | the same files in three widths, shadow in CSS on the measured radius; not visible in this run's screenshots | the generation was refused here | **open: run the script, regenerate the screenshots** |
| 20 | Everything that moves | the scroll films | still | step 4 is still | **step 5** |

Not compared to the pixel: the font (the system stack; the references are drawn in Inter), so line breaks differ by a
few characters, most visibly in the 96 px headline and the card texts.

## Widths between the drawings

- 768: one column for the app grid, the steps and the privacy tiles; the scores are two columns; the hero stacks.
- 1024: the app grid has two columns, steps and privacy three; the scores are two; the hero stacks with the desktop type.
- 1440: as drawn.

`e2e/direction-landing.spec.ts` checks `scrollWidth <= clientWidth`, that no box passes the right edge, a minimum card
width (220 for a score, 240 for a step), the column counts and that no text overflows its box, at all four widths.

## Notes for the code review

- The footer change is in `direction.css` (#408's file); the other new code is `direction-landing.css`, `Landing.tsx`,
  `Picture.tsx` and `copy.ts`.
- The hero glow is paler than drawn (Volt at 25 %, not 55 %): at the drawn strength the muted lead drops below
  4.5:1 where it overlaps the glow at narrow widths (code review finding 3). Choice.
- Weights: `content/science/en.mdx`'s model is checked against `SCORING.md`; the Recovery and Readiness weights against
  `ARCHITECTURE.md`, `SCORING.md` (the two largest) and the science page's table.
