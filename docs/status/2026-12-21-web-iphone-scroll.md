## Today and Sleep on the English and German homes (2026-12-21, web D41)

- **PR.** `web/iphone-scroll` into `main`, based on #448.
- **Done.** Both homes reuse the hero's Today picture for a reversible Sleep close-up. The screen
  moves inside the phone. The chapter links, score selector and following morning sequence retain
  their anchors. Reduced motion, print, short screens and unsupported browsers keep the static layout.
  The tab icons show a Carbon R on Volt. Touch and install artwork is unchanged.
- **Checks.** The static export and web tests passed (785 passed, 18 skipped). All 11 focused Chromium
  cases passed, including a single mobile Today variant, wide screens, keyboard focus and a failed image request.
  The generator and app checks used the pin in `web/.app-ref`. The head architect confirmed matching HTTPS and
  offline renders after optimization, including 13 edge sizes in Chromium and WebKit.
  The main Hosting suite passed 588 tests, 57 header and route checks, and 106 links. The emulator
  used isolated ports because another local run occupied 8080. All 32 science guide tests and
  54 Lighthouse runs passed. Median LCP was 1.219 s on `/` and 1.236 s on `/de`, with CLS 0 on both.
  Go vet, Go tests, platform lint, Cloud Run checks and `make smoke` passed. With no container
  runtime, smoke used a disposable PostgreSQL cluster, the Pub/Sub emulator and local service
  binaries with a build overlay restricting listeners to loopback. No backend files changed.
- **Open.** Confirm the toolbar transition on a physical iPhone.
- **Deploy.** No manual commands. Merging to main runs the site job in `deploy.yml` when enabled.
  No infrastructure, migration, legal text or policy version change.
