# Direction web step 8: Documents and Support (web D33, RFT-236, package W)

**Base:** `origin/main` at d4f02440 (#413). #420 (Science) is still open, so this branch does not stand on it,
which the brief allows: the pages are different. It also leaves the files #420 changes alone (Shell, content.ts,
prose.tsx, package.json, the shell/beta/landing tests). Two files take an edit from both PRs, `lighthouserc.json`
and `web/docs/DECISIONS.md`, and each edit is placed so the two merge without a conflict.

## Ticket

Build Privacy, Terms, Legal notice, Licences and Support in the Direction design on the preview path, in
English and German where German exists. The legal text is ported, not edited.

| Route | Source | Notes |
|---|---|---|
| `/preview/privacy`, `/preview/privacy/<v>` (every EN version) | `content/legal/en/privacy/*.mdx` | alias = current published (2026-12-17) |
| `/preview/terms`, `/preview/terms/<v>` | `content/legal/en/terms/*.mdx` | |
| `/preview/impressum` | `content/legal/en/impressum.mdx` | |
| `/preview/support` | `content/legal/en/support.mdx` + `legal.steps`, `legal.contact` | |
| `/preview/licenses` | `src/generated/licenses.json` + `licenses.*` | English only (web D27) |
| `/preview/de/privacy/<v>`, `/preview/de/terms/<v>` | `content/legal/de/…` | drafts: banner, permalink only |
| `/preview/de/impressum/<v>`, `/preview/de/support/<v>` | `content/legal/de/…` | drafts: banner, permalink only |

## Acceptance criteria

1. The text of every preview document equals the live page's text for the same file: a built-site test compares
   the rendered text of the document body, version, status, effective date, draft note and TODO(user) markers.
2. Every preview page is noindex, `lang` right, has the skip link and one `h1`, no script, form, inline style or
   foreign URL, and is absent from the sitemap and robots.txt. No live page links to it. One CSP rule (the
   marketing rule) matches it.
3. The layout follows `reference/document-privacy-*.png` and `reference/support-*.png`: pill, title, draft
   banner card, meta card (version, status, earlier versions), "On this page" card, the text; Support's topics as
   cards, the two step cards, the Volt "Write to us" card.
4. The motion has guards. Start states sit only inside `@supports (animation-timeline: view())` and
   `prefers-reduced-motion: no-preference`. Long text does not move.
5. e2e at 390, 768, 1024 and 1440: axe, no horizontal overflow, the skip link, the CSP, no storage, no cookie, no
   foreign request, still with reduced motion and without scroll timelines, every link on the page answers 200.
6. `make web-test web-build`, `make web-e2e` (Lighthouse on `/preview/privacy` and `/preview/support`) are green.

## Owner and order

Codex writes the code (the owner's rule of 2026-12-08); the lead runs the gate, compares with the references, and
does the review (code-reviewer, read-only). No backend, no infra, no migration.

## Risks

- A legal word changing through a transform: no text transform runs on legal MDX; the test compares against the
  live page.
- #420 merging first: possible text conflicts in `lighthouserc.json` and `DECISIONS.md`, each placed to avoid one.
- The footer keeps linking to the live documents until the shell is touched again (after #420), so these previews
  are reached by URL and from each other.

## Rollback

Revert the PR: new routes, one component file, one CSS file, tests. The live pages are unchanged.

## Needs the owner

Nothing for this step. The switch (step 10) needs his go.
