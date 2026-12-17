# Web D33 step 9: FAQ, Open in RYFT, Sticker, Page not found (2026-12-16)

Brief: head architect, package W (RFT-236). Base `origin/main` at `d4f02440` (#413). #420 (Science) and #421
(documents and support) are still open, so this branch starts from `main` (different pages) and leaves their files
alone.

## Ticket (one PR, implementer Codex, lead verifies)
Four preview pages in the `(direction)` group, noindex, absent from the sitemap, linked from nowhere live:

| Path | Live page it ports | Drawn |
|---|---|---|
| `/preview/faq` | `/faq` | `201:2483` / `201:2579` |
| `/preview/open` | `/open` (universal-link fallback) | `201:2670` / `201:2709` |
| `/preview/sticker` | `/sticker` (EN + DE on one page) | uses the Open card |
| `/preview/not-found` | `global-not-found.tsx` (404) | `201:2744` / `201:2783` |

## Acceptance
- Every item of `home.faq.items` (10) renders; question, answer and link label are `brand()` of the live string,
  proven word for word against the built live `/faq`; the withdrawal answer equals the pinned text (#413).
- Open and Sticker keep `referrer: no-referrer` and noindex/nofollow; the TestFlight button follows
  `BETA_OPEN && TESTFLIGHT_URL` as live.
- No script, no colour literal, contrast ≥ 4.5:1, visible focus, skip link, no overflow at 390, axe clean.
- Motion: header and cards on load, FAQ rows on scroll, all start states inside both guards; reduced motion and
  engines without scroll timelines show the complete page.
- `make web-test web-build`, `make web-e2e` (Lighthouse on the three new URLs), reference comparison at 390/1440.

## Not touched (open siblings #420, #421)
`Shell.tsx`, `Landing.tsx`, `direction-motion.css`, `output.test.ts`, `ci.yml`, `messages/*.json`, `i18n.ts`,
`content.ts`, `web/docs/DECISIONS.md` hunks near theirs. Built-site assertions are appended at the end of
`tests/direction-shell.test.ts` (already in CI's built-site step), Lighthouse URLs after the `/beta` line.

## Decided under D9 (owner's rule of 2026-12-15)
1. **Open and Sticker get the navigation and footer as drawn.** The live `/open` has no links into the site;
   the design has them. Safe because the page reads nothing from the URL and keeps `referrer: no-referrer`, so a
   click never forwards an auth callback's query.
2. **"On this page" instead of "Topics"** on the FAQ's contents card: the site's own string; subpages use the
   site's text only.
3. **Topics in the drawn order** (Getting started, Scores and signals, Privacy and data), items in the order of
   `messages/en.json`. The live `/faq` is one flat list; grouping changes layout, not text.
4. **"How do I join?" renders** under Getting started though the drawing shows nine: the build renders every item.
5. **The 404 preview is a page** (`/preview/not-found`, 200, noindex); the real 404 stays `global-not-found.tsx`
   until the switch.
6. **Subpage motion values are copied into `direction-pages.css`** (`.dp-page`) and pinned equal to
   `direction-motion.css` by a test, because #420 edits that file; the switch folds them together.

## Risks / rollback
Preview-only: a revert of the merge removes four noindex pages. No live page, CSP, header or redirect changes.

## Needs the owner
Nothing for this PR. The switch (step 10) needs the owner's go.
