## One scroll moment on the homes, night into morning (2026-12-21, web D33)

- **PR.** #444 (`web/scroll-moment` into `main`), a draft. The owner merges after looking at the screenshots.
- **Done.** The top of `#how` on `/` and `/de` is a pinned stage. The sky goes from night to Cloud, the time from
  23:38 over 03:00 to 07:10, and the Recovery, Sleep and Strain rings draw to the page's sample values. It uses CSS
  scroll timelines and no script (the marketing CSP stays `script-src 'none'`). Reduced motion and browsers without
  scroll timelines get the static final state with no pin. The screenshots are in `web/docs/screenshots/scroll-moment/`.
- **Checks.** Web tests passed (766, 16 skipped). Hosting e2e passed (577), as did check-hosting, links, Lighthouse
  and science-docs (32). On both homes Lighthouse scored performance 1.00, accessibility 1.00 and CLS 0, with LCP
  about 1.23 s (main about 1.33 s). Go vet, Go tests, lint and cloudrun-check passed. `make smoke` was not run (no
  container runtime). No backend code changed.
- **Open.** Safari 26 on an iPhone (scroll timelines, collapsed toolbar) has not been checked on a device.
- **Deploy.** No manual commands. Merging to main runs the site job in `deploy.yml` when it is enabled.
  No service, infrastructure, migration, privacy version or site flag changes.
