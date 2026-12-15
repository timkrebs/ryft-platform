# RYFT · Direction: the website ryftlab.de (design handover)

**Status:** v3 · 2026-12-15 · owner: Tim Krebs
**Figma:** https://www.figma.com/design/MAChpyOXAIV6loMbRtzZx4 · page `RYFT · Direction · Web`
**Frames:** `Landing · Desktop` (`185:2017`, 1440 × 5737) and `Landing · Mobile` (`185:2431`, 390 × 8033)
**Motion:** `Motion · Desktop (scroll film)` (`195:627`, 20.5 s) and `Motion · Mobile (scroll film)` (`195:1959`, 24.7 s)
**Subpages:** section `Subpages` (`201:2854`), 14 frames
**Build:** `docs/DIRECTION_WEB_BUILD_PROMPT.md` and the package `2026-12-15-direction-web`
**Belongs to:** `docs/DIRECTION_HANDOVER.md` (the app design this page follows)

The whole public site in the design of the new app: the homepage with its motion, and every subpage. It replaces the look of the current site (Signal Atlas, web D30, and the document layout, web D31).

v2 added the motion concept. v3 adds the subpages and the owner's decisions.

## Decided by the owner (2026-12-15)

1. **Name:** "RYFT" in capitals everywhere on the site, with the app's wordmark.
2. **App pictures:** images exported from Figma (in the package under `images/`), not rebuilt in HTML.
3. **Order:** everything is designed first, then built together; the old site stays live until the switch.
4. **Motion:** as in the two scroll films.
5. **Builder:** the web agent, from the build prompt.

## What it keeps from the current site

Read from `web/CLAUDE.md` and `web/messages/en.json` on 2026-12-15:

- Static page: nothing in the design needs a script. The FAQ is open/closed content (`details`), the mobile score cards scroll sideways with CSS only, the navigation is a plain bar. The motion below is CSS only as well.
- No form: both calls to action are links ("Join the beta" and "How to join" lead to `/beta`, "Explore the scores" to the scores section, "Read the science" to `/science`).
- No tracking, no third-party request. The footer line says so.
- English homepage. German is not drawn (web D27 keeps the homepage English).
- Brand rule: no other wearable brand as a comparison. Apple Watch, Garmin and Oura appear once, as data sources, in the first FAQ answer.
- No medical claim; the wellness line stands under the scores and in the footer.
- The headlines, the lead, the three facts, the section titles and the score inputs and weights are the current `home.redesign.*` and `home.scores.*` copy.

## What changes

| Topic | Now | In this design |
|---|---|---|
| Name and mark | "ryft" in lower case with the pixel R | "RYFT", the app's wordmark (Unbounded Bold, as a vector) |
| Shape | square, flat, 1 px lines | rounded cards (radius 32, mobile 28), one glass navigation bar, no lines around cards |
| Colour | paper palette with topic tints | the app's tokens: Cloud ground, Pure cards, Carbon text, Volt for the main action, Recovery, Sleep and Strain only in rings, bars and dots |
| Pictures | isometric boxes, drawn samples | the real app screens and parts from the Direction design, with sample data |
| Type | system stack | Inter in Figma; see open points |
| Motion | section slide-in, photo parallax, button sheen | the choreography below |

The name in running text is written "RYFT" throughout. That is a change to every string that says "ryft" today.

## Tokens and type

Colours are the collection `RYFT Direction` of the app design (`docs/DIRECTION_HANDOVER.md` §1). The site's rule "tokens come from the app" still fits: the values exist in the app under `Ryft/Direction/Design`.

Text styles `Direction Web/*` (Inter):

| Style | Desktop | Mobile |
|---|---|---|
| Display | 96 / 96 Semibold, −3.5 % | 52 / 54 |
| H2 | 56 / 60 Semibold, −2.5 % | 36 / 40 |
| H2 on dark, call to action | 52 / 56, 64 / 68 | 36 / 40, 44 / 46 |
| H3, card title | 28, 22 Semibold | 24, 20 |
| Score | 72 Semibold, −3 % | 72 |
| Lead | 20 / 30 Regular | 17 / 26 |
| Body large, body, body small | 18 / 28, 16 / 24, 15 / 22 | 15 / 22 |
| Button, link, label, caption | 17 and 16 Semibold, 15 Medium, 14 Medium, 13 | same |

Layout: desktop content width 1200 with 120 margins; mobile 358 with 16. Section gap 128 (mobile 80). Card gap 20 (mobile 12).

## Sections

| Section | Desktop node | Mobile node | Notes |
|---|---|---|---|
| Navigation | `185:2019` | `185:2433` | Glass bar: wordmark, three links (desktop), "Join the beta" |
| Hero | texts and buttons at the top of the frame; screens `185:2206`, `185:2048` | screen in `185:2457` | Today in front, Sleep detail behind; on mobile one screen, cut at the bottom |
| Four scores | `185:2350` | `185:2602` | Four cards: ring, name, range, sample value, what it measures, inputs, "How we calculate it". Mobile: one row that scrolls sideways |
| In the app | `186:2073`, `186:2127`, `186:2160` | `186:2237`, `186:2291`, `186:2324` | Train, Journal, Trends |
| How it works | `186:2177`, `186:2186`, `186:2194` | `186:2341`, `186:2350`, `186:2358` | Three steps |
| Science | `186:2203` | `186:2367` | Carbon card with the Recovery inputs and weights |
| Privacy | `187:2070`, `187:2078`, `187:2085` | `187:2306`, `187:2314`, `187:2321` | Hosted in the EU, export or delete, no tracking |
| FAQ | `187:2095` to `187:2118` | `187:2331` to `187:2354` | Five questions, the first one open |
| Beta | `187:2124` | `187:2360` | Volt card with the Health screen |
| Footer | texts at the bottom of the frame | same | Three link groups, three legal lines |

## Subpages

Section `Subpages` (`201:2854`) on the same Figma page. Every frame has the navigation and footer of the landing page.

| Page | Desktop | Mobile | Serves |
|---|---|---|---|
| Beta | `199:2196` | `199:2381` | `/beta`, `/de/beta`. The block `199:2562` shows what replaces the button and the four steps until 1 January 2027 |
| Science | `200:2195` | `200:2298` | `/science` |
| Document (drawn as Privacy) | `201:2195` | `201:2257` | `/privacy`, `/terms`, `/impressum`, `/licenses`, their versions and the German pages |
| Support | `201:2315` | `201:2404` | `/support`, `/de/support` |
| FAQ | `201:2483` | `201:2579` | `/faq` |
| Open in RYFT | `201:2670` | `201:2709` | `/open`; `/sticker` uses the same card |
| Page not found | `201:2744` | `201:2783` | the 404 page |

Shared parts: a page header (small pill, title in 64 / 68, mobile 44 / 46), section titles in 36 / 40, a card of links "On this page" (280 wide on desktop, a closed row on mobile), white cards with radius 32, 28 or 24, icon tiles (52, radius 16, Volt at 50 %), tables as cards with hairlines, and one Volt card per page at most.

What the mock-ups shorten, and the build must not:

- **Privacy:** three sections, shortened, and the controller line without the address. The build renders the complete legal text unchanged.
- **Support:** four of the eight topics, and the first sentence of each step. The build renders all topics and the full steps.
- **Science:** the first three of nine sections. The others use the same parts (paragraph, list, table card, formula card, weights table).
- **FAQ:** nine questions with one answer open. The build renders every item of the site's list.
- **Beta:** the table shows one source (Apple Watch). The build renders every source from `src/content/trackers.json`, chosen with native inputs as today.

The copy on the subpages is the site's own (`messages/en.json`, `content/`), with "RYFT" in capitals. Nothing was written new for them.

Motion on the subpages follows the landing page; there is no film for them. The page header comes in on load like the hero text. Cards, tiles, table cards and FAQ rows rise as they enter (52 px, 0.8 s, 90 ms apart in a row), icon tiles pop, bars grow from the left. Long text (legal, science paragraphs) does not move.

## Motion

### What is in Figma

Two frames to the right of the landing frames, built with Figma's timeline:

- `Motion · Desktop (scroll film)`, `195:627`: a 1440 × 900 window, 20.5 s.
- `Motion · Mobile (scroll film)`, `195:1959`: a 390 × 844 window, 24.7 s.

Each holds a copy of the landing page that scrolls in stages while the sections animate in. Play them on the timeline, or export them as video. They are copies: when the landing frames change, rebuild the films with the function stored as `libMotion` on the `_build` page.

A film runs on time; the site runs on scroll. In the film an element starts when its top edge is 100 px inside the window (bars: 150 px). On the site the same point is the start of its scroll range.

### Choreography

Movement uses `cubic-bezier(0.16, 1, 0.3, 1)`. Opacity uses ease-out and finishes in about two thirds of the movement. "Overshoot" is ease-out-back.

| Element | What it does | Values |
|---|---|---|
| Navigation | stays fixed at the top; fades in on load | 0.5 s |
| Hero headline | the words rise one after another and sharpen | 44 px, blur 10 px to 0, 1.0 s in total, words overlap by 55 % |
| Hero pill, lead, buttons, facts | rise and fade, one after another | 22 to 26 px, 0.65 s, 90 ms apart |
| Hero screens | rise from below on load; while scrolling they move faster than the page | 140 px in 1.2 s; 170 px (Today) and 120 px (Sleep) ahead over the first 820 px of scroll |
| Hero glow | grows on load; moves slower than the page | scale 0.6 to 1 in 1.4 s; 160 px behind (mobile 90) |
| Mobile hero screen | rises on load; moves inside its crop while scrolling | 90 px in 1.1 s; 70 px inside the crop |
| Section headlines | words rise and sharpen | 28 px, blur 6 px to 0, 0.8 s |
| Pills, leads, notes | rise and fade | 22 to 26 px, 0.65 s |
| Score cards | desktop: rise, grow slightly, fade; mobile: come in from the right | 64 px, scale 0.95 to 1, 0.85 s, 110 ms apart; mobile 110 px |
| Score ring | pops and turns into place | scale 0.3 to 1 with overshoot, 120°, starts 0.3 s after its card |
| Score number | rises and fades | 22 px, 0.6 s, starts 0.25 s after its card |
| Train card | desktop: from the left; mobile: rises | 72 px, 0.9 s; mobile 56 px, scale 0.96 |
| Journal and Trends cards | desktop: from the right; mobile: rise | 72 px, 0.9 s |
| Journal bars | grow from the left | 0.9 s, 120 ms apart |
| Trend line | draws from left to right, then the area fades in | 1.2 s, area 0.7 s |
| Steps, privacy tiles | rise, grow slightly, fade; the icon tile pops | 52 px, scale 0.96 to 1, 0.8 s, 90 ms apart; icon 0.4 to 1 with overshoot |
| Science card | rises and grows; the weight bars grow from the left | 44 px, scale 0.94 to 1, 0.9 s; bars 0.9 s, 120 ms apart |
| FAQ rows | desktop: from the right; mobile: rise | 56 px, 0.7 s; mobile 36 px |
| Beta card | rises and grows; its screen rises inside the card | 44 px, scale 0.94 to 1, 0.9 s; screen 160 px in 1.2 s |
| Footer | rises slightly and fades | 14 px, 0.5 s |

The mobile film also swipes the score cards one card to the left. That shows the sideways scroll; it is the visitor's gesture, not an animation to build.

### How the site builds it (no script)

The marketing pages may not carry a script (`script-src 'none'`), so everything is CSS:

- **On load (hero):** ordinary CSS animations with `animation-delay`. The headline words are separate `span`s written by the build.
- **On scroll (everything else):** scroll-driven animations, `animation-timeline: view()` with an `animation-range`, as the site already does in `src/views/atlas/gallery.css` (`.scroll-in`, `.scroll-sequence`, `--entrance-lag`). The delays in the table become that lag; the durations become the length of the range.
- **Parallax:** the same technique with a range over the whole pass (`entry 0% exit 100%`), as `photo-travel` does today.
- **Bars:** `transform: scaleX()` with `transform-origin: left`, not `width`. **Rings and the trend line:** `stroke-dashoffset`.
- **Guards, as today:** every start state (hidden, shifted) sits inside `@supports (animation-timeline: view())` and `@media (prefers-reduced-motion: no-preference)`. A browser without support, and a visitor who asked for less motion, gets the complete static page. Nothing may be hidden outside those two guards.
- **Keyboard:** an element that holds the focus is not animated (the site's `:not(:focus-visible)` rule).

Not in the films, because a film cannot show them: hover (cards lift 4 px, the button sheen the site already has), focus rings, the FAQ opening. Numbers do not count up; that would need a script.

## Copy that is new and needs your eye

Written for this design, not taken from the site:

- "Trends" as the third feature (the site says "Insights"), with its sentence.
- The step texts under "How it works", the three privacy tiles, the FAQ questions and the one answer shown.
- "Places are limited." in the beta card, and the label "Public beta · opens 1 January 2027". After that date the label and the button text must follow what `/beta` says.
- "Heart-rate reserve · by the minute" and "Your sleep need · learned" as short forms of the score inputs.

The numbers in the score cards and app pictures are sample data. The weights in the Science card (45, 25, 25, 5 %) are the ones the homepage publishes today; they must match `docs/SCORING.md` for the current model version, as the site's rule demands.

## Open points

1. **Typeface.** Figma shows Inter because the system typeface cannot be loaded there. The app's Direction layer uses the system typeface, so the build prompt assumes the system font stack on the site. Whether Satoshi then leaves the repository is a question for the switch (it touches the licences page and the font script).
2. **Motion tokens.** The site takes its motion values from the app (`--motion-quick` 250 ms, `--motion-standard` 400 ms, `--motion-slow` 600 ms). The films use 0.5 to 1.2 s and one easing curve. Either the app gains these values, or the site maps the table onto the three it has.
3. **Photos.** The site's three athletic pictures (runner, swimmer, cyclist; `config/photo-provenance.json`) are not used in this design. When the old homepage goes, the licences line about photographs and the provenance file go with it.
4. **Mobile navigation.** The mobile bar has the wordmark and "Join the beta" only; the other links are in the footer. There is no menu to open.

Not drawn: widths between 390 and 1440, hover and focus states, the closed FAQ answers, German, the Terms, Legal notice, Licences and Sticker pages (they use the templates above).
