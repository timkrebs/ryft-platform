## Signal Atlas public website (2026-12-09)

- **PR.** `web/signal-atlas`
- **Done.** The English homepage implements the approved Ryft layout with five animated health topics, a pixel logo, score and app-view selectors, and mobile navigation. The public subpages share the landing typography, pixel mark and light palette. Support and legal documents have a resource index, and /faq exposes the existing questions directly. The static export supports reduced motion and the existing marketing CSP.
- **Open.** Review the local implementation. The backend smoke test still needs the local compose stack (ingest and API on ports 8081 and 8082). The homepage's topic and rotation keys are 28–39 px on desktop and 42×44 px on a phone. They meet WCAG 2.2 AA's 24 px but not 44 px, and 44 px needs a wider console: an owner decision (`e2e/atlas.spec.ts`). The two entries in `web/docs/DECISIONS.md` wait for their numbers from the head architect.
- **Deploy.** The `site` job in `deploy.yml` publishes the static export on merge to main when `SITE_DEPLOY` is on.
