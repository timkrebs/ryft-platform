## The site in the Direction design: the Beta page (2026-12-16, web D33 step 6)

- **PR.** Branch `web/direction-beta`, stacked on #415 (`web/direction-motion`). The acceptance criteria are
  in `docs/work/2026-12-16-direction-beta/plan.md`.
- **Done.** `/preview/beta` and `/preview/de/beta` use the Direction shell and the live Beta build switch.
  The before state shows only the Support action and the opening information in the join section. The launch
  state adds the TestFlight link, four join steps and the full Apple Health instructions. Both states render
  the full tracker data in a native radio picker, tester instructions, support email, privacy link and wellness
  line. The German preview has its own document language and localized shell. Both paths ship with `noindex`
  and the marketing CSP. The shared Beta messages and the preview landing pill now say January 2027.
- **Verification.** `web/tests/direction-beta.test.ts` renders all four locale and state combinations and
  checks the static exports. The existing Beta and landing tests pin the revised date. `make web-test web-build`
  passed. The built-site suite passed in both enrollment states. The full suite against a closed export with
  the TestFlight URL still configured passed 651 tests, with 16 environment-dependent skips. The new Hosting
  spec covers both previews at 390, 768, 1024 and 1440 px, keyboard switching, axe, horizontal overflow, CSP and
  the motion and CSS fallbacks. The lead runs `make web-e2e` and `make smoke` with the local services available.
- **Open.** The owner and lawyer decide how to handle the privacy policy's “planned for 1 January 2027”.
  Compared with the references, the source pills wrap to fit all 12 sources. The panels include source form,
  capability notes and full limits. The Apple Health instructions lengthen the third join card, and the support
  card adds the email link. The before layout follows the lead's decision. The site's system font and shared
  glass navigation are used. The lead checks the rendered layouts against the two references.
- **Next.** Once #415 is in the base, run `make web-test web-build web-e2e` and `make smoke` before the push.
  On merge, `deploy.yml` builds and ships the site when `SITE_DEPLOY` is on. The live Beta copy changes to
  January 2027. The launch switch is the owner's step on 11 January 2027.
- **Owner on 11 January.** Set the public TestFlight URL and turn on the build switch, then run CI on
  `main`. See [The site](../OPERATIONS.md#deploy-roll-back-rotate).

  ```bash
  gh variable set TESTFLIGHT_URL --body '<public TestFlight URL>' -R timkrebs/ryft-platform
  gh variable set BETA_OPEN --body 1 -R timkrebs/ryft-platform
  gh workflow run ci.yml --ref main -R timkrebs/ryft-platform
  ```

  After that CI run is green, dispatch the deploy and check its result.

  ```bash
  gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform
  gh run list --workflow deploy.yml --branch main --limit 1 -R timkrebs/ryft-platform
  ```
