## The homes' scroll moment, tighter and smoother (2026-12-21, web D33)

- **PR.** #450 (`web/scroll-moment-tighten` into `main`), a draft. The owner merges after a look on the iPhone and
  the Mac.
- **Done.** The runner is 170svh (desktop) / 140svh (phone); heading and body are on the stage from its first frame,
  and on desktop time, heading, body and rings read as one block. The ink steps from Pure to Carbon with the sky at
  p ≈ 47.5 % (every stage text ≥ 4.5:1). Every beat is linear with overlapping windows; the bar drops its blur while
  the stage is pinned. Static state unchanged. Shots before and after in
  `web/docs/screenshots/scroll-moment-tighten/`, measurements in `docs/work/2026-12-21-scroll-moment-tighten/`.
- **Checks.** Web tests passed (777, 16 skipped). Hosting e2e passed (575), as did check-hosting (57), links,
  Lighthouse (both homes 1.00 performance, accessibility, best practices; CLS 0) and science-docs (32). Go vet, Go
  tests, lint and cloudrun-check passed. `make smoke` could not start the stack (no container runtime); CI's smoke
  job is the proof.
- **Open.** Safari 26 on an iPhone and a real wheel/trackpad on the Mac; WebKit could not be measured locally (the
  CSP's `upgrade-insecure-requests` leaves the emulator page unstyled in WebKit).
- **Deploy.** No manual commands. Merging to main runs the site job in `deploy.yml` when it is enabled. No service,
  infrastructure, migration, privacy version or site flag changes.
