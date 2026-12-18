## The site switches to the Direction design (2026-12-18, web D38, PR #439)

- **Done.** The owner's go of 18 Dec: the Direction pages moved from `/preview/…` to their final paths (`/`, `/de`
  and every subpage); the Signal Atlas landing and the old pages left routing; `/preview` and `/preview/<p>` are
  301s; `/de` is the German home (it was a 301 to `/`). Every path the app, App Store Connect and e-mails use keeps
  answering 200 (privacy, terms, Impressum, support, Open in RYFT and the app links, Sticker and `/h/<id>`, the
  AASA); German draft aliases still 301 to English. No legal text and no policy version changed.
- **Checks.** `make web-test web-build`, `make lint` green locally; `make web-e2e` and CI on the PR (see the PR).
  Plan and review: `docs/work/2026-12-18-direction-switch/`.
- **Open.** #431 (privacy 2026-12-22) conflicts with this PR in two test files only (`e2e/routes.spec.ts`,
  `tests/output.test.ts`); the PR body gives the resolution. Satoshi's removal is the owner's call (D33); the old
  views are unrouted and wait for a clean-up PR. Follow-up: `e2e/direction-documents.spec.ts` still visits
  `/preview/…` paths (passing through the 301) until #431 merges.
- **On merge.** `deploy.yml`: no migration, the services re-roll unchanged, the `site` job deploys ryftlab.de and
  runs `check-hosting.mjs` live. **Owner after the deploy:** the `curl` loop in the PR body.
