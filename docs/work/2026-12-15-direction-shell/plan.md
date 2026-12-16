# Direction web, step 3: the shell and parts on a preview page

Branch `web/direction-shell`, based on #389 (`web/direction-tokens`, head `c254d6ec`, not merged yet). Merges after #389.

## Ticket (web-engineer)
Navigation (glass, sticky, solid fallback), footer, wordmark, icon set (all 61), buttons, pills, cards, icon tiles,
page header, "On this page" card, table cards, on one page at `/preview/parts`.

Acceptance:
- `/preview/…` has its own root layout, system font stack, `direction-*` tokens only, `noindex`, absent from the
  sitemap and `robots.txt`, linked from no live page, served under the marketing CSP unchanged.
- Visible focus on every link, button and summary; skip link; text contrast at least 4.5:1, checked on the page.
- Tests cover the above; links, Lighthouse and the no-script check include `/preview/parts`.
- `make web-test web-build` and `make web-e2e` pass.
- Reference comparison at 1440 and 390 in `review.md`.

## Review
code-reviewer (scoped to the diff). The lead adds the CSP, robots and privacy checks.

## Risks
- Hosting rule for `/preview` must not add a second CSP match (web D19).
- Lighthouse budgets on a page with 61 inline icons.

## Rollback
Revert the PR; no live page changes.
