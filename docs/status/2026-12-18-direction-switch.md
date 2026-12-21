## The site switches to the Direction design (2026-12-18, web D38)

- **PR.** #439 (`web/direction-switch`)
- **Done.** The owner's go of 18 Dec: the Direction pages moved from `/preview/…` to their final paths (`/`, `/de`
  and every subpage); the Signal Atlas landing and the old pages left routing; `/preview` and `/preview/<p>` are
  301s; `/de` is the German home (it was a 301 to `/`). Every path the app, App Store Connect and e-mails use keeps
  answering 200 (privacy, terms, Impressum, support, Open in RYFT and the app links, Sticker and `/h/<id>`, the
  AASA); German draft aliases still 301 to English. No legal text and no policy version changed. Local
  `make web-test web-build`, `make lint` and `make web-e2e` (Playwright, check-hosting, links, Lighthouse) are
  green. Plan and review: `docs/work/2026-12-18-direction-switch/`.
- **Open.** #431 (privacy 2026-12-22) conflicts with this PR in two test files only (`e2e/routes.spec.ts`,
  `tests/output.test.ts`); the PR body gives the resolution. Satoshi's removal is the owner's call (D33); the old
  views are unrouted and wait for a clean-up PR. `e2e/direction-documents.spec.ts` still visits two `/preview/…`
  paths (through the 301) until #431 merges.
- **Deploy.** Nothing to deploy by hand: the merge ships it. `deploy.yml` applies no migration, re-rolls the
  services unchanged and its `site` job deploys ryftlab.de and runs `check-hosting.mjs` live. Afterwards the owner
  runs the `curl` loop in the PR body.
