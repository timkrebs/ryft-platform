## The site in the Direction design: the Beta page (2026-12-16, web D33 step 6)

- **PR.** Branch `web/direction-beta`, base `main`. It was built on #415's head (2f707693), and #415 was merged
  during the run (25fdca4e), so main was merged in: the diff against main is only this step. The plan, the review
  and the lead's decisions are in `docs/work/2026-12-16-direction-beta/`.
- **Done.** `/preview/beta` and `/preview/de/beta` in the Direction design, noindex, absent from the sitemap and
  robots.txt, linked from no page outside `/preview/`, no script, the marketing CSP unchanged.
  - **Two states, the live page's switch.** The launch state needs both repository variables, `BETA_OPEN=1` and
    `TESTFLIGHT_URL` (web D27). It shows "Open in TestFlight" (the link), four step cards and every Apple Health
    step from `trackers.json`. Otherwise the page is in the before state: the pill "Public beta · opens January
    2027", the Support button, and one "When it opens" card. With the switch on and no link the page stays in
    the before state, so there is no dead link.
  - **German.** A second root layout `(direction-de)` with `lang="de"`. The nav, footer and skip link take a locale.
    The shell labels German lacked are translations of the English labels.
  - **Sources.** Every source of `trackers.json` behind native radio inputs in a fieldset. Without `:has()` or
    without CSS, every panel shows in order.
  - **Copy (live too).** "1 January 2027" became "January 2027" in the Beta strings (en, de) and the landing label.
    "on that day" became "when it opens". This changes live `/beta` and `/de/beta`.
- **Decided under D9** (web D33, "Settled in step 6"): the switch is unchanged, the date and "when it opens", the
  before-state layout (the Figma block `199:2562` could not be read headless), and the German root layout.
- **Differences from the references** (1440 and 390):
  - 12 source pills wrap onto two rows (three are drawn).
  - Each panel shows its form, its capability notes and its full limits.
  - Card 3 of "How to join" holds the Apple Health steps.
  - The Support card adds the support e-mail.
  - The before state is not drawn.
  - The open state was compared only as rendered markup, because no browser build ran with the variables set.
- **Tests.** `web/tests/direction-beta.test.ts` covers both states in both languages, the switch on without a link,
  every tracker and signal row, the German strings, and the built-site isolation. `web/e2e/direction-beta.spec.ts`
  covers both pages at 390, 768, 1024 and 1440 (axe, overflow, the keyboard picker, the skip link, the CSP, the
  fallbacks without scroll timelines and without CSS). The existing Beta and landing tests pin the new date.
- **Open.**
  - The privacy texts (en, de 2026-12-17) still say the beta is "planned for 1 January 2027". That is legal text,
    for the owner and the lawyer.
  - "Just my iPhone" (a tracker name in `trackers.json`) is English on the German pages, as on live `/de/beta`.
  - The open state has no browser run. CI builds with the repository variables, which are unset.
- **Next.** Step 7, Science, after the owner merges this PR. The owner sets the link on 11 January 2027 and
  the switch on 12 January (below).
- **Deploy.** A merge deploys the site through `deploy.yml`'s `site` job (when `SITE_DEPLOY` is on). The previews
  are new, and the live `/beta` and `/de/beta` change their date wording. No service changes.
- **Owner, 11 and 12 January 2027.** Every site deploy builds with both variables, so once both are set, any
  merge opens the page. On 11 January set only the link: alone it keeps the before state.

  ```bash
  gh variable set TESTFLIGHT_URL --body '<public TestFlight URL>' -R timkrebs/ryft-platform
  ```

  On 12 January turn on the switch and run CI on `main`. Once CI is green, run the deploy (`docs/OPERATIONS.md`
  → The site):

  ```bash
  gh variable set BETA_OPEN --body 1 -R timkrebs/ryft-platform
  gh workflow run ci.yml --ref main -R timkrebs/ryft-platform
  gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform
  ```
