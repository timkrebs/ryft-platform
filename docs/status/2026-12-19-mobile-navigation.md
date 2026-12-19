## Mobile navigation and browser icons (2026-12-19, web D39)

- **PR.** #440 (`web/mobile-navigation` into `main`).
- **Done.** The English and German Direction homes have a single sticky row, a dark menu and a shorter
  portrait hero. The website and science guide reference versioned icons from the default iOS artwork.
  The app pin, policy, hosting rules and CSP are unchanged.
- **Menu behavior.** The homepages add `#menu` and `#navigation` to browser history. Tap outside the
  panel, use the X or follow a section link to dismiss it. Escape closes the native popover on subpages.
- **Checks.** `make web-build` and `make web-test` passed (748 tests, 16 skipped). The local Hosting
  emulators passed 548 Playwright tests across the site and science guide, including navigation and axe.
  All 53 Hosting checks and 81 links passed. Lighthouse passed 48 runs across 16 URLs.
  Chrome and WebKit QA passed 48 of 48 English and German visual cases, 56 interaction assertions
  and 632 responsive layout checks. Go vet, Go tests,
  `make lint` and `make cloudrun-check` passed.
- **Open.** Verify on a physical iPhone. The local API and ingest services were unavailable for backend smoke.
  Below 960px on both homes, Escape leaves the menu open and Back after closing it reopens it.
- **Deploy.** No manual commands. Merging to main runs the site job in `deploy.yml`, including live checks.
  No migration or infrastructure change.
