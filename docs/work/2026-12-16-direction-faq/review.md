# Step 9: reference comparison and review

## Reference comparison (e2e screenshots at 390 × 844 and 1440 × 900, reduced motion, against `reference/*.png`)

| Page | Matches | Differs, and why |
|---|---|---|
| FAQ 1440 | header, pill, title, 280 px contents card, topic titles, white rows with the plus/minus mark, "Visit support", footer | The contents card says "On this page" (site string; the drawing's "Topics" is not site copy). Ten rows, not nine: "How do I join?" sits under Getting started. The open answer is the full live text; the drawing shortens it. |
| FAQ 390 | closed contents row, rows, mark, footer | Same three as above. |
| Open 1440 / 390 | centred 560 px card, Volt icon tile with the link icon, title, two paragraphs | One button, "About RYFT", in the primary style: the beta is closed in the build, so the TestFlight button is absent as on live `/open`. Straight apostrophes: the site's strings, the drawing uses curly ones. |
| Sticker (not drawn) | the Open card with the drop icon, EN title and text, DE section with `lang="de"` | — |
| 404 1440 / 390 | card, search icon tile, title, text, "Go to the home page" and "Support" | Straight apostrophe as above. |

## Code review
(Filled in below after the scoped review.)
