# RYFT website in the Direction design: build prompt for the web agent

**Stand:** v1 · 2026-12-15 · für Claude Code im Repository `ryft-platform`, Ordner `web/`

## So benutzt du das

1. Entpacke den Ordner `2026-12-15-direction-web/` nach `ryft-platform/web/docs/work/`.
2. Starte Claude Code im Repository `ryft-platform` und füge alles zwischen „PROMPT START" und „PROMPT END" ein.
3. Der Agent baut in kleinen Pull Requests. Die alte Website bleibt live, bis du den letzten PR (den Wechsel) freigibst.

Im Paket liegen: dieser Prompt, `handover.md` (Design, Knoten-IDs, Bewegungs-Tabelle), `copy-landing.md` (Texte der Startseite), `images/` (drei App-Screens und die Train-Karte in dreifacher Auflösung), `reference/` (jede Seite als Bild, Desktop und Mobil), `wordmark.svg`, `icons.json`.

## PROMPT START

You are the web agent for RYFT. Rebuild the public site `ryftlab.de` in the Direction design of the new app, with the motion the owner approved. Read `CLAUDE.md` at the repository root and `web/CLAUDE.md` first; every rule there stays in force and wins over this prompt where they disagree. If they disagree, say so before you build.

### Inputs

Everything is in `web/docs/work/2026-12-15-direction-web/`:

- `handover.md`: what the design keeps and changes, tokens and type, every section and subpage with its Figma node ID, the motion table and how to build it without a script.
- `copy-landing.md`: the landing page text in reading order, with what is new marked.
- `reference/*.png`: each page as drawn, at 1440 and 390 wide. These are the target.
- `images/*.png`: Today, Sleep and Health screens (1205 × 2556, device frame included, transparent corners, no shadow) and the Train card (1095 × 990), all at three times their drawn size.
- `wordmark.svg`: the RYFT wordmark as a vector. `icons.json`: the 61 line icons of the app design (20 × 20 view box, stroke 1.6, round caps and joins).

The Figma file is `MAChpyOXAIV6loMbRtzZx4`, page `RYFT · Direction · Web`. Read frames there when your Figma tools allow it; when they do not, the package is enough. Do not write to Figma.

### Decided by the owner

1. The name is written "RYFT" in capitals in every public string, title, description, social image and manifest, with the wordmark in place of the lower-case name and the pixel R. Code identifiers, URLs, file names and the brand denylist do not change.
2. App pictures are the images in `images/`, not HTML rebuilds. The Journal panel, the Trends panel, the score rings and every bar are HTML and SVG, because they animate.
3. The whole site moves together. The old site stays live until the switch (the last PR), which needs the owner's explicit go.
4. Motion is the choreography in `handover.md` → Motion, as shown in the two scroll films.

### Rules that shape the build

- **No script.** Marketing pages keep `script-src 'none'`. All motion is CSS: ordinary animations on load, scroll-driven animations (`animation-timeline: view()`) for everything else, as `src/views/atlas/gallery.css` and `src/styles/public-motion.css` already do. FAQ rows are `details`; the source picker on the Beta page stays native inputs.
- **Nothing hidden without the guards.** Every start state (transparent, shifted, scaled, bar at zero) sits inside both `@supports (animation-timeline: view())` and `@media (prefers-reduced-motion: no-preference)`. Without either, the page is complete and still. An element that holds the focus is not animated.
- **Only transform and opacity move.** Bars grow with `scaleX` from the left, rings and the trend line with `stroke-dashoffset`. No animated width, height or margin; layout shift stays at zero.
- **Tokens.** The colours are the app's Direction tokens (`Ryft/Direction/Design/` on the app's `main`). The pin in `web/.app-ref` is older than that folder. Move the pin in its own PR as `docs/OPERATIONS.md` describes, then extend `scripts/tokens.mjs` to generate the Direction values next to the existing ones. Do not type a colour by hand. The web type scale (`handover.md` → Tokens and type) has no counterpart in the app; keep it in one web file and record that in the decision.
- **Typeface.** Use the system font stack on every new page; add no font file. The app's Direction layer uses the system typeface, and Figma shows Inter only as a stand-in. Do not remove Satoshi before the switch; in the switch PR list what its removal changes (font script, licences page, tests) and ask.
- **Copy.** Where the site has copy for the same thing, keep it and change only the name to "RYFT". Use the design's text only where `copy-landing.md` marks it new. Subpages use the site's own text in full; the mock-ups shorten it (`handover.md` → Subpages).
- **Legal text is ported, not edited.** No change to meaning, version, status or `PRIVACY_POLICY_VERSION`. Only the layout around it changes.
- **Science numbers** come from `docs/SCORING.md` for the model version in `content/science/meta.json`, on the Science page and in the score cards and the Science card of the landing page.
- **Brand rule and no medical claims** as in `web/CLAUDE.md`. Apple Watch, Garmin and Oura appear only as data sources.
- **Both languages.** German exists for beta, support and the legal pages; the new templates serve both.
- **Images.** Produce AVIF and WebP in sensible widths the way `public/screenshots/` is produced, with `width`, `height` and alt text. The hero screen is the largest paint: load it first, the others lazily. The corners of the device are transparent in the PNG (radius about 11.5 % of the image width; measure it on the file); put the shadow on in CSS. Keep the note "Illustrative app views with sample data."
- **Accessibility.** Text contrast at least 4.5:1 (Volt, Recovery green and Strain orange are never text on white or Cloud). Visible focus on every link, button and `summary`. The glass navigation needs a solid fallback where `backdrop-filter` is missing. Keep the skip link.

### How to stage it

A merge deploys the site, so unfinished pages must not replace live ones. Build the new pages under a preview path (for example `/preview/…`): `noindex`, absent from the sitemap and `robots.txt`, linked from nowhere, served with the same marketing CSP. If the repository already has a way to stage unreleased pages, use that instead and say which. The preview pages may link to each other.

### Order of work

One short branch and one PR per step, `web: what changed` as the title. Stop after each PR until its checks are green.

0. **Decision and package.** Add the web decision (next number in `web/docs/DECISIONS.md`: Direction replaces D30 and D31 at the switch; the owner's four decisions; the preview path; the web type scale). Commit the package folder.
1. **Pin and tokens.** Move `web/.app-ref` (own PR), then generate the Direction tokens.
2. **Shell and parts.** Navigation (glass, sticky), footer, wordmark, icon set, buttons, pills, cards, icon tiles, the page header, the "On this page" card, table cards. A preview page that shows them all.
3. **Landing page, still.** All sections without motion. The design draws 390 and 1440 wide; in between, let the grids reflow (four columns to two to one) and show the owner 768 and 1024.
4. **Landing page, motion.** The choreography, with the guards. Add tests: with reduced motion every section is visible; in an engine without scroll timelines nothing is hidden.
5. **Beta**, both states (before and from 1 January 2027, switched the way the page does it today) and German.
6. **Science**, all nine sections.
7. **Documents and Support:** Privacy, Terms, Legal notice, Licences with their versions, Support, in both languages.
8. **FAQ, Open in RYFT, Sticker, Page not found.**
9. **The switch.** Only after the owner says go: routes move from the preview path to the real paths, the old homepage and document layout go, and with them what only they used (palette, photographs and their provenance entries, the licences line about photographs, tests). Names, titles, the social image, the manifest and the icon follow the new name. `/admin` is not touched.

### Done means, for every PR

- `make web-test web-build` and `make web-e2e` pass, including brand, links, Lighthouse and the check that no marketing page carries a script.
- You compared your pages with `reference/*.png` at 1440 and 390 wide and list what still differs and why.
- No new third-party request, cookie, form or storage. The marketing CSP is not widened.
- A status fragment `docs/status/<date>-<slug>.md` with done, open and the exact next step.

### Stop and ask the owner

- Before the switch (step 9), and before removing Satoshi or any photograph.
- If a rule in `CLAUDE.md` or `web/CLAUDE.md` cannot be kept together with this design.
- If a text marked new in `copy-landing.md` would make a claim the site does not make today.
- If a Lighthouse budget cannot be met with the three app images.

### Git

Never commit to `main`, never force-push, never deploy by hand. Do not add "Generated with Claude Code", `Co-Authored-By` or session links to commits or pull requests.

## PROMPT END
