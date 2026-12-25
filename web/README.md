# ryftlab.de

The RYFT website: landing page, science, beta, legal pages, licences, the app's
universal-link fallback and `/.well-known/apple-app-site-association`. Next.js (App Router)
renders it to static HTML; Firebase Hosting serves it (project `ryftlab-site`, D19), with the
routes and headers of a `firebase.json` the build generates. No cookies, no analytics, no
third-party requests. Rules for working here: `CLAUDE.md`. Why things are the way they are:
`docs/DECISIONS.md`. Where things stand: `docs/STATUS.md`.

The four photographs in `public/art/` have an operator provenance record in [config/photo-provenance.json](config/photo-provenance.json), including each crop and encoding.

## Set up

This is `web/` of the platform repository (`timkrebs/ryft-platform`). Node 24 (`.nvmrc`). The app
is a sibling of the platform checkout (`../../app` from here; `RYFT_APP_DIR` overrides it, absolute or relative to `web/`): the
drift checks and some tests read it, the build itself doesn't need it. The platform's own files
(`../docs/SCORING.md`, the `PRIVACY_POLICY_VERSION` in `deploy/run/config.env`) are one folder up.

```bash
make web-install   # from the repository root: npm ci in web/
make hooks         # once per clone: the brand guard on staged web/ files and on every commit message
```

Then, from `web/` (or with the `make web-*` targets from the root: `web-test`, `web-build`,
`web-e2e`, `web-hosting`, `web-tokens`):

```bash
npm run fonts      # Satoshi (Light, Regular, Medium, Bold) from Fontshare into src/fonts/, verified by SHA-256 (git-ignored)
npm run dev        # http://localhost:3000
npm run build      # static site in out/ (postbuild: runtime removed, CSP hashes, firebase.json, brand check)
```

`npm run dev` and `npm run build` fetch the fonts and the licence texts themselves when
they're missing.

## Direction design (the site, since the switch)

The Direction design became the site at the switch (web D38, 2026-12-18). It was reviewed under
`/preview` until then; that prefix is history: Hosting answers `/preview` and `/preview/<path>` with a
301 to the same path without it (`/preview/de` is `/de`). From `web/`, run `npm run build` then
`npm run preview`. Review [English](http://localhost:4321/) and [German](http://localhost:4321/de).
Use the Hosting emulator below to check headers and redirects. `/parts` (the shared parts on one
page) and `/styleguide` stay as noindex developer pages.

Check the sticky bar over the hero and the light sections. Below 760px, How it works, Science
and FAQ share a second row. Follow the How it works and FAQ links in each language and check
that the headings and keyboard focus clear the bar. With reduced motion enabled, anchor jumps
are immediate and the hero and score charts stay still. Tab from the hero action through the
four links for 07:10, 12:30, 18:00 and 23:38 to the score selector. Check that each link reaches
the matching section below the bar. Navigation works without JavaScript.

The [photo manifest](config/direction-landing.json) records the local originals. Regenerate the
derivatives with `node scripts/direction-landing.mjs /path/to/ryft-web-bilder` and the share
cards with `npm run og:direction` using Playwright Chromium. Keep originals outside the repo.
Use the same dawn photograph for both social cards and the hero. The portrait crop keeps the
runner’s feet in frame. The stride photograph belongs to the closing beta invitation.
Both languages use the model and calculation anchors from `content/science/en.mdx`.

### Today artwork handoff

The hero combines the original Figma screen in `docs/work/2026-12-15-direction-web/images/app-today@3x.png`
with Apple’s official iPhone 18 Pro frame in black, portrait orientation. Use the owner’s mounted
package locally. From `web/`, regenerate the finished responsive images with

```bash
node scripts/direction-today.mjs "/Volumes/Bezel-iPhone-18/PNG/iPhone 18 Pro/iPhone 18 Pro - Black - Portrait.png"
```

Keep the standalone frame and package outside Git, `public/` and `out/`. Check both languages
for a visible design-sample caption and an accessible description of the Today screen.

### The public switch (web D38)

What the switch did, for the next reader: the homes moved to `/` and `/de`, and bare `/de` is a page
(its 301 to `/` is gone; the `german` cache rule covers `/de/<path>` only). Both homes are
indexable with self canonicals, reciprocal English and German hreflang and an English x-default, and
both are in the sitemap. The `/preview` paths are 301s (`scripts/lib/hosting.mjs`, checked by
`scripts/check-hosting.mjs` and `e2e/switch.spec.ts`). Compare Today with the shipping app whenever the
app changes: the Strain percentage and Fuel label in the Figma sample are illustrative. A released
switch is rolled back through a reviewed revert.

### Marketing on www (D463)

Firebase Hosting redirects the home, about, beta, FAQ and science pages in both languages to
the same path on `https://www.ryftlab.de`. Only exact paths in `marketingPaths` move.
Keep the apex attached to Firebase for the legal documents, support, licences, admin,
the Apple association file and app links.

## Firebase Hosting, locally

The Hosting emulator of the pinned firebase-tools (`.firebase-tools-version`, the one place the
version lives) serves `out/` with the generated `firebase.json` at http://localhost:8080. The
first run installs it into `node_modules/.cache/firebase-tools-<version>` with npm's install
scripts off, then builds `re2` alone (the emulator needs it for the regex rules; web D19). The
project is `demo-ryft`, so no login and no Google project is involved. Build first.

The first emulator run checks the deployment configuration including each 301 and its exact
destination. The second runs Playwright, link checks and Lighthouse on a local copy with only
the www redirects removed. This keeps the static export testable without visiting production.

```bash
npm run e2e:hosting   # the emulator around Playwright, check:hosting, links and Lighthouse; exit 1 if any failed
npm run hosting       # the emulator until Ctrl-C
npm run e2e           # Playwright against an export without www redirects (set BASE_URL)
npm run check:hosting -- --base http://localhost:8080 --emulator   # the deploy's live checks, the emulator's answers (D21)
```

`firebase.json` is git-ignored: it carries this build's script hash (the admin page's; every other
page runs no script, D20). Its rules are
`scripts/lib/hosting.mjs` (`tests/hosting.test.ts` pins them; D19 says why they look the way
they do). The site goes live through CI only (`deploy.yml`, the `site` job, once the repository
variable `SITE_DEPLOY` is `on`); never `firebase deploy` by hand. `check:hosting` takes
`--base` (required), `--www <origin>`, `--policy-version YYYY-MM-DD`, `--apple-cdn` and
`--emulator` (the emulator's answers; production's are the default, D21), and runs from the
repository root too (`node web/scripts/check-hosting.mjs`, Node built-ins only). There is no
container image: Hosting serves `out/` itself (D25).

Build-time settings (public, baked into the HTML):

| Variable | Effect |
| --- | --- |
| `NEXT_PUBLIC_TESTFLIGHT_URL` | The TestFlight link. On its own it shows nothing: the TestFlight buttons on the beta pages and on `/open` (the app-link fallback) need `NEXT_PUBLIC_BETA_OPEN` too. |
| `NEXT_PUBLIC_BETA_OPEN` | Exactly `1`, together with `NEXT_PUBLIC_TESTFLIGHT_URL`, switches the beta pages from the pre-launch text (the planned January 2027 opening, no join steps) to the launch text (join steps, Apple Health steps, consent, the TestFlight button), and shows the TestFlight button on `/open`. Either alone leaves the pre-launch text and no button anywhere. |
| `NEXT_PUBLIC_WAITLIST_OPEN` | Exactly `1` enables the optional launch notification on the two beta pages until the beta opens. Unset by default. |
| `NEXT_PUBLIC_SUPPORT_EMAIL` | The contact `mailto:` links. The beta pages default to `support@ryftlab.de`. |

Pass them to `npm run build` from the environment. In CI they come from the repository variables
`TESTFLIGHT_URL`, `BETA_OPEN`, `WAITLIST_OPEN` and `SUPPORT_EMAIL`.

Keep `WAITLIST_OPEN` unset until the owner approves the notice, the [API and mail setup](../docs/WAITLIST.md)
is ready and the [deployment preflight](../docs/WAITLIST-DEPLOY.md) passes. The switches are independent. After approval, the owner sets `WAITLIST_OPEN=1` for collection.
For any flag-only change, including closure or switching to TestFlight, the owner must manually run
`gh workflow run deploy.yml --ref main` with the default inputs. A push can skip publication when
`web/` is unchanged. Normal dispatch publishes from green main even without a web diff, provided
`GCP_DEPLOY=on`, `SITE_DEPLOY=on` and the existing hold checks pass. It can also roll services.
A migration-only dispatch skips the site. Verify both beta pages and the live Hosting check.
A cached beta page can remain visible for five minutes after the switch, so close API intake separately.

For a local review, use `NEXT_PUBLIC_WAITLIST_OPEN=1 make web-e2e` at the repository root with the
beta switch unset. Keep the same environment for any separate Hosting checks. The action points
to the public API even in a preview. Intercept requests locally before any synthetic submission.
TestFlight takes precedence with `NEXT_PUBLIC_BETA_OPEN=1` and a configured TestFlight link.
A plain `make web-build` with the switches unset restores the default export.

## Checks

```bash
npm run typecheck && npm run lint && npm test && npm run build
```

| Script | What it checks |
| --- | --- |
| `npm run lint` | ESLint, Prettier, the brand check |
| `npm run brand` | The denylisted brand in every file tracked under `web/`, `out/` and the last commit message (the git hooks in `../.githooks` run it on staged `web/` files and every commit message) |
| `npm run tokens:check` | `src/styles/tokens.*` against `../../app/Ryft` (CI: the app at the commit in `.app-ref`, platform D234) |
| `npm run licenses:check` | `config/app-packages.json` against the app's `Package.resolved` |
| `npm run check:policy` | The privacy version against `PRIVACY_POLICY_VERSION` in `../deploy/run/config.env` (the published version; exact line `PRIVACY_POLICY_VERSION=YYYY-MM-DD`): the page exists, it is the newest, every listed version keeps its page, and `../docker-compose.yml` (the local stack) agrees (warns; `-- --strict` fails, and runs from the repository root as `node web/scripts/check-policy-version.mjs --strict`, Node built-ins only) |
| `npm test` | Vitest: brand matcher, contrast, mark, messages, legal ports, AASA, the app icon (`config/app-icon.json` against the app's `AppIcon.appiconset`), science version, CSP, `firebase.json`'s rules, the built site |
| `npm run e2e:hosting` | The Hosting emulator: Playwright (every page, axe, routes, headers), `check:hosting`, links, Lighthouse |

## Regenerating from the app

| Command | When |
| --- | --- |
| `npm run tokens` | A colour set, `Theme.swift` metrics, the type scale or the label style changed (from the app at the commit in `.app-ref`) |
| `npm run screenshots` | New captures in `../../app/docs/screenshots` |
| `npm run icons` | The app's icon, its wordmark's R, the onboarding tile or the tokens changed (Apple touch icon, manifest icons and `site.webmanifest` from the default iOS icon in `AppIcon.appiconset`; the tab icons `favicon.svg`, `favicon-{16,32,48}.png` and `favicon.ico` from the R of `DirectionWordmark.swift`; `config/app-icon.json`) |
| `npm run og` | The OG image's copy, the tokens or the app's icon changed (needs Playwright's Chromium) |
| `npm run licenses -- --sync` | The app's Swift packages changed |
| `npm run brand:report` | Refresh `docs/BRAND_CHECK.md` for the app, this repository outside `web/`, and the shared docs |

Commit what they write.

## Publishing a legal page

The texts are in `content/legal/en/` (English only, D18), ported from the platform's drafts. Each is a
draft until you publish it: a banner, `noindex`, `TODO(user)` markers.

1. Fill every `TODO(user)` and have the text reviewed.
2. In the front matter: delete `portedFrom`, set `status: published` and
   `effective: 'YYYY-MM-DD'`.
3. A new privacy text is a new file, `privacy/<version>.mdx`, named
   `YYYY-MM-DD.mdx` (the old one stays: `/privacy/<old-version>` is what earlier consents
   point at), the version is appended to `content/legal/privacy-versions.json`, and
   `PRIVACY_POLICY_VERSION` in `deploy/run/config.env` and `docker-compose.yml` changes to the
   same date in the same PR. So a policy PR is: the page, `privacy-versions.json`,
   `deploy/run/config.env` and `docker-compose.yml`. Only on the user's
   decision: the app asks every user to consent again. `check:policy --strict` fails otherwise.
4. Open a PR (`legal: publish privacy 2026-11-01`). The merge puts the version into force:
   `deploy.yml` deploys the services with it and the site with the page, and the `site` job's
   live check fails while ryftlab.de/privacy shows another version. The window is described in
   `docs/OPERATIONS.md`.

## Layout

```text
src/app/(en)/…        the site's routes (English only, D18; the app's URLs)
src/app/(admin)/…     /admin, its own root layout (the operator's page)
src/admin/            the admin page's script (TypeScript, bundled by esbuild into one inline script)
src/views/            page bodies
src/components/       mark, chrome, cards, charts, screenshots, prose
src/lib/              i18n, metadata, content loading, fonts, the mark's geometry
src/styles/           tokens.css (generated), globals.css
content/              science and legal texts (MDX)
messages/             UI strings (en.json)
public/               AASA, icons, the OG image, screenshots
scripts/              tokens, fonts, screenshots, licences, postbuild, CSP, firebase.json, Hosting checks, brand guard
scripts/lib/hosting.mjs  firebase.json's rules (redirects, rewrites, headers)
.firebase-tools-version  the pinned firebase-tools
tests/, e2e/          Vitest, Playwright
```
