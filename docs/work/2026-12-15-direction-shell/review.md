# Step 3 review

## Code review (code-reviewer, 2026-12-15): no blockers

Should-fix:
1. D36 says the root layout carries the skip link; it was in the page. → fixed: `SkipLink` moved into the `(direction)` layout.
2. The first "On this page" item always had `aria-current="location"`, with no script to move it. → fixed: dropped.
3. `web/test-results-*.log` not git-ignored. → kept out of the commit.

Nits:
4. D36's "about 1.3 times the size" didn't match the values (1.27–1.47). → reworded.
5. D36 named Lighthouse as a no-script check; that check is the postbuild and `tests/output.test.ts`. → reworded.
6. The wordmark's home link was named only "RYFT". → `aria-label` "RYFT, home".
7. The Carbon-ground test matched class names as substrings. → matches whole class names.
8. `order: 3` on the mobile copyright line: visual order ≠ DOM order, text only. → left.
9. The built-page test didn't prove `openGraph`/`twitter` are absent. → added.

## Reference comparison (1440 and 390)

Screenshots: `web/test-results/direction/parts-{1440,390}.png` from `e2e/direction-preview.spec.ts`, set next to
`reference/document-privacy-{desktop,mobile}.png` and `landing-desktop.png`, which draw the same nav, page header,
"On this page" card and footer.

Matches: the nav (wordmark left, three links centred, Volt button right; on mobile wordmark and button only), the
page header (pill, title, lead), the 280-wide "On this page" card beside the content from 960px up, the footer
(wordmark and tagline, three link groups, three legal lines in a row on desktop and stacked on mobile), the
card radii, the Volt button with Carbon text, and the content width with its 120 and 16 margins.

Still different, and why:
- **Typeface.** The system stack instead of Inter (D33), so the glyphs are a little narrower and lines break in
  other places.
- **The nav's shadow.** The reference shows a soft drop shadow under the bar. The site draws a Hairline ring,
  because the app's shadow ink isn't a token (D35). It gets decided with the landing step, which needs shadows on
  the app pictures anyway.
- **Body size on the parts page.** The sample paragraphs use Body (16/24). The document reference sets its text in
  Body large (18/28); the documents step picks that.
- **The table card's mobile width.** On mobile it scrolls sideways inside its card (a 440px minimum). The
  reference has no mobile table.
- **The "On this page" dot** marks the first item as drawn. It is decoration only: there is no script to follow
  the reader, and no `aria-current`.
- **Not drawn in the reference:** the 61-icon grid and the button/pill set as a sheet; they follow `icons.json` and
  the handover's sizes.

## Found by e2e
- At 390 the page scrolled sideways by 114px: `.dx-sections` and `.dx-section` used implicit `auto` columns, so
  the table's minimum width widened them. → fixed with `grid-template-columns: minmax(0, 1fr)`; the e2e check
  (`scrollWidth ≤ innerWidth`) passes.
