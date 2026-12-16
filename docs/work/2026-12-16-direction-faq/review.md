# Step 9: reference comparison and review

## Reference comparison (e2e screenshots at 390 × 844 and 1440 × 900, reduced motion, against `reference/*.png`)

| Page | Matches | Differs, and why |
|---|---|---|
| FAQ 1440 | header, pill, title, 280 px contents card, topic titles, white rows with the plus/minus mark, "Visit support", footer | The contents card says "On this page" (site string; the drawing's "Topics" is not site copy). Ten rows, not nine: "How do I join?" sits under Getting started. The open answer is the full live text; the drawing shortens it. |
| FAQ 390 | closed contents row, rows, mark, footer | Same three as above. |
| Open 1440 / 390 | centred 560 px card, Volt icon tile with the link icon, title, two paragraphs | One button, "About RYFT", in the primary style: the beta is closed in the build, so the TestFlight button is absent as on live `/open`. Straight apostrophes: the site's strings, the drawing uses curly ones. |
| Sticker (not drawn) | the Open card with the drop icon, EN title and text, DE section with `lang="de"` | — |
| 404 1440 / 390 | card, search icon tile, title, text, "Go to the home page" and "Support" | Straight apostrophe as above. |

## Code review (code-reviewer, scoped, on 385e4cc0)

No blocker. Clean: FAQ copy (equal length + `arrayContaining` over ten distinct items is a bijection; `brand()`
leaves `support@ryftlab.de` alone; the withdrawal answer is pinned on its own), Open/Sticker (no script,
`no-referrer`, the TestFlight condition as `Open.tsx`), CSS (no colour literal, no Volt text, shell focus outline),
the pinned motion values.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | should fix | `attr(data-entrance-order type(<number>), 0)`: where `view()` works but typed `attr()` doesn't, the range is invalid at computed-value time, falls back to `normal`, and rows in the lower half sit half-faded. | Fixed: the stagger comes from `:nth-child` selectors; the `data-` attribute is gone. |
| 2 | should fix | The icon pop is an animation on `:not(:focus-within)`, so it replays when focus leaves the card. | Fixed: a `@starting-style` transition, which runs once. |
| 3 | should fix | Every e2e test runs with reduced motion; the end states with motion on and the open answers' contrast are unproven. | Fixed: a motion-on test scrolls each page and asserts every entrance at rest; axe runs again with every answer open. |
| 4 | nit | "`aria-current` is static." | No change: the contents list sets no `aria-current`; the dot is `aria-hidden` (D36). |
| 5 | nit | The guard test doesn't require `:not(:focus-within)` on `@starting-style` selectors. | No change: a start state applies only to the first style, so focus can't replay it. |
