# Decisions

Judgement calls for `ryftapp.de`, newest last. Each one says what was decided, why, and
what would change it.

## D1 — CSS Modules, not Tailwind (2026-10-20)

Styling is CSS Modules plus two global files (`src/styles/tokens.css`, generated, and
`globals.css`). Every value is a `var(--…)` from the tokens.

- The tokens already are the design system: 23 colours, six metrics, a type scale and three
  durations, generated from the app. Tailwind would need a config that mirrors them (a
  second place to keep in sync) or arbitrary values (`bg-[var(--surface)]`) everywhere.
- The site has a dozen components. Scoped class names are enough, and the CSS stays
  readable next to the app's SwiftUI (`radius 18, padding 18` reads the same in both).
- No build plugin, no PostCSS config, nothing to purge. The CSP allows styles only from
  files, which CSS Modules produce.

Would change if the site grows into many one-off layouts written by several people.

## D2 — Next renders, but no Next runtime ships (2026-10-20)

_Amended by D20: the theme scripts and `src/lib/inline-scripts.ts` are gone; no page but `/admin` runs a script, and the marketing CSP is `script-src 'none'`._

Next.js (App Router, `output: 'export'`) renders every page to HTML at build time. Then
`scripts/postbuild.mjs` removes the client runtime: every `<script>` without `data-ryft`,
the script preloads, the RSC payload files (`*.txt`, `__next.*`) and the JavaScript under
`_next/`. The only client JavaScript is `src/lib/inline-scripts.ts` (theme: 0.3 KB + 1.1 KB),
inline and hashed into the CSP.

Measured on 2026-10-20 with Next 16.4.2 and React 19.3.1: an empty App Router page ships
**170 KB of gzipped JavaScript** (six chunks), more than twice the budget of 80 KB on `/`.
The site needs none of it: no client state, no client navigation, no forms. The FAQ is
`<details>`, the language switch a link, the theme switch twelve lines of plain JS.

Consequences:
- No client components (`'use client'`) — they would render but never hydrate.
  `tests/static.test.ts` fails if one appears.
- Links are plain `<a>`; every navigation is a full page load of ~6–15 KB of HTML.
- The CSP is tiny: two script hashes, the same on every page.
- `/auth/callback` runs no script at all, so nothing can read the URL's fragment or query.

Would change if a page needs real interactivity; then that page keeps the runtime and the
budget is measured again.

## D3 — The wordmark uses Satoshi Medium, as in the app (2026-10-20)

_Amended by D20: the app's wordmark is Satoshi Light now, so `--type-wordmark-weight` is 300; the tracking (0.32 em) is `Wordmark.tracking`._

The brief said "Satoshi Bold with the app's letter spacing". The app's `Wordmark`
(`RyftHeader.swift`) uses `.medium` with tracking `size × 0.32`, and the brand board's
wordmark is a light geometric cut. The web follows the app: `--type-wordmark-weight` (500)
and `--tracking-wordmark` (0.32 em) come from the app through `tokens.mjs`. Changing the
app's weight changes the site's on the next `npm run tokens`.

## D4 — Fonts: static Satoshi files, not preloaded (2026-10-20)

_Amended by D20: Satoshi Light joins them, and a page now fetches three files (Light, Regular, Medium)._

Regular, Medium and Bold WOFF2 exactly as Fontshare supplies them (the ITF FFL forbids
subsetting and format conversion), pinned by SHA-256 in `scripts/fetch-fonts.mjs`, through
`next/font/local` (hashed names under `/_next/static/media/`, long cache, a metric-matched
Arial fallback against layout shift). Not preloaded: text paints at once in the fallback and
swaps when the font arrives, which keeps the LCP independent of 80 KB of fonts on a slow
connection. `tests/output.test.ts` checks the served files are byte-identical to the pins.
Emphasis uses Medium (500), as the app does, so no page fetches Bold: two font files per
page kept the LCP at 1.35 s where a third pushed it to 1.5 s (Lighthouse, mobile).

## D5 — Theme: system by default, a three-way switch in the footer (2026-10-20)

_Superseded by D20: the site is dark-only, like the app; the switch, its scripts and `ryft.theme` are gone._

Dark first (the default without a system preference), light from the light tokens.
System / Light / Dark like the app's Appearance setting, stored in `localStorage` under
`ryft.theme` (nothing else is stored; no cookie). The switch is hidden without JavaScript.
It lives in the footer, not the header, to keep the header to logo, three links and the
language on a phone. Screenshots follow the choice by retargeting their `<source>` media.

## D6 — One nginx image, the platform's headers plus a hashed CSP (2026-10-20)

_Superseded by D19 and D25: Firebase Hosting serves the site, and the image, `nginx/` and `scripts/csp.mjs` are gone; the CSPs are written into `firebase.json` only._

`nginxinc/nginx-unprivileged` 1.30.6 (the stable line) on Alpine 3.24, pinned by its
multi-arch digest; Node 24.22.0 (LTS) only in the build stage. `nginx/default.conf` ports
the platform's `base/web/default.conf` (same routes, `/healthz`, AASA as `application/json`
without redirect, the app-link fallback) and adds trailing-slash normalisation (301 to the
slashless path, relative `Location`), `/de/…`, cache rules (immutable for
`/_next/static/`, a day for `public/` files, five minutes for HTML, `no-store` for the
app-link fallback because auth callbacks carry tokens) and precompressed gzip.

The CSP drops `style-src 'unsafe-inline'` (the old pages had inline `<style>`) and lists the
SHA-256 of each inline script (`scripts/csp.mjs` → `nginx/csp.conf`). Because of D2 there
are two, the same on every page, so one global header is enough. `require-trusted-types-for
'script'` is on: neither script uses a DOM sink. nginx doesn't merge `add_header` across
levels, so every location that sets its own header includes `snippets/headers.conf`.

## D7 — Precompressed gzip, no brotli module (2026-10-20)

_Superseded by D19 and D25: Hosting compresses on its own; `scripts/precompress.mjs` went with the image._

The official unprivileged image has `gzip_static` but no brotli. Building `ngx_brotli`
against the exact nginx version needs a compiler stage, and the multi-arch build would
compile it again under QEMU on every change. For pages of 3–15 KB gzipped (the licences
page is the largest at 46 KB) brotli would save a few kilobytes. So: every text file over
1 KB is gzipped at build time (`scripts/precompress.mjs`), anything else on the fly. If
brotli matters later, Traefik's `compress` middleware can add it in front (HANDOFF.md).

## D8 — Legal content: MDX per language, versioned folders, ported text guarded (2026-10-20)

`content/legal/<locale>/{privacy,terms}/<version>.mdx` and `{impressum,support}.mdx`, front
matter `title`, `version`, `effective`, `status`, plus `draftNote` (the draft's own banner
text), `versionNote` (privacy: that the app asks for consent to this version) and
`portedFrom`. A folder per versioned document keeps every published version at
`/privacy/<version>`; the newest is `/privacy`, and its permalink's canonical is `/privacy`.
The drafts were converted mechanically from the platform's HTML (one-off, not committed);
`tests/legal.test.ts` compares the readable text with the source word for word while
`portedFrom` is set. Support's extra parts (export and delete steps with the app's
Account card, contact, response time) sit outside the ported text, in the page.

## D9 — The hero draws Today natively; screenshots elsewhere (2026-10-20)

The brief asked for the Today screenshot in the hero. The available Today captures are
Preview captures with the readiness number missing (dark) or two digits overlapping
mid-animation (light), and a canvas artefact top right. So the hero rebuilds Today in SVG
and HTML (gauge, tiles, a 7-day trend after CHART_STYLE.md) with sample numbers, labelled
"Sample data". Real captures carry the rest: Sleep and Strain (full screens, in a CSS
phone outline), the Train session and the Insights cards (crops clear of the artefact),
the Profile account card on /support. The journal has no capture yet, so it shows a
sample card in the app's style. HANDOFF.md asks the app session for new captures.

## D10 — Checks against the sibling repositories run in CI (2026-10-20)

_Since the move into `plattform/web` (platform D107) the platform is this repository itself and only the app is a sibling (`../../app`); the rest of this entry is the two-repository record._

`web/` is its own repository, but tokens, Swift licences, the AASA, the legal drafts, the
model version and the policy version come from `ryft-app` and `ryft-platform`. Both are
public, so CI checks them out next to `web/` (as locally) and the drift checks and tests
run there with `REQUIRE_SIBLINGS=1`; without that flag they skip when a sibling is missing.
What the build itself needs is committed (tokens, screenshots, the Swift package snapshot),
so the Docker build needs neither sibling.

## D11 — The brand guard (2026-10-20)

Two hard patterns: the name with leetspeak and look-alike letters anywhere, also inside
words, and the name with one repeated separator between every letter. Allowing *any*
separators between letters would flag "who operates". Text is normalised first (NFKD,
accents and zero-width characters removed, entities and escapes decoded), HTML is also
checked with its tags stripped. Test fixtures are ROT13 so the repository passes its own
check; findings are printed masked. The session prompt (`CLAUDE_PROMPT.md`) names the
brand and is git-ignored. Warnings (comparisons, borrowed feature names) don't fail; the
two files that must contain such phrases (the denylist, the tests) are excluded from them.

## D12 — Trivy and gitleaks as pinned images, not actions (2026-10-20)

_Amended by D25: the Dockerfile is gone, so there is no base image of ours for Dependabot to update._

Security tools run as their official container images pinned by digest
(`aquasec/trivy:0.76.0`, `zricethezav/gitleaks:v8.30.1`) instead of third-party actions,
so a moved tag can't change what runs. Every action is pinned by commit SHA; Dependabot
updates actions, npm and the Dockerfile's base images weekly.

## D13 — A fallback font that exists everywhere (2026-10-20)

next/font's metric-matched fallback is `local(Arial)` only. Linux and Android have no Arial,
so there the fallback face failed, text painted in whatever `system-ui` is, and reflowed
when Satoshi arrived: CLS 0.17 on `/` and 0.19 on `/privacy` in CI's Lighthouse (Ubuntu),
against 0.001 on macOS. `globals.css` now declares `Satoshi Fallback` itself, with the same
overrides next/font computed (ascent 102.23 %, descent 24.29 %, line gap 10.12 %, size
98.8 %) over Arial, Helvetica, Liberation Sans and Arimo (Arial's metric clones on Linux)
and Roboto (Android, the same average width); `adjustFontFallback` is off.

## D14 — The image is public (2026-10-21)

_Superseded by D25: there is no image any more, and the pull-secret variant this entry names (the handoff's section 2 and its patches) went with it._

The user chose to make `ghcr.io/timkrebs/ryft/web` public so that the site can go live
without a pull secret in the cluster ("just deploy the website, we care about that stuff
later"). The image contains the Satoshi WOFF2 files, and the ITF Free Font License allows
self-hosting them but not making them available through publicly accessible servers; a
public image lets anyone pull it and take the files out. That risk is accepted for now. The
way back is ready: set the package private again and apply the platform's pull-secret
variant (`docs/HANDOFF.md` → 2, `docs/handoff/platform-web-image.patch`: a
`kubernetes.io/dockerconfigjson` Secret synced by the Vault Secrets Operator).

## D15 — The admin page is one hashed inline script in its own document (2026-11-05; amends D2)

`/admin` is the operator's page (invites, beta access, feedback, flags, audit; root D162). It
has its own root layout, `src/app/(admin)`, a server component that inlines ONE script,
`data-ryft="admin"`, built by esbuild (a pinned dev dependency; nothing of it ships) from
`src/admin`. No React runtime, no supabase-js (the GoTrue calls are plain `fetch` in
`gotrue.ts`), no third-party code: about 25 KB, under 10 KB gzipped for the whole page. The
DOM is built only through `dom.ts` (`createElement`, text nodes, an attribute allow-list);
ESLint, `tests/admin-source.test.ts`, the bundle step and `trusted-types 'none'` at run time
keep HTML sinks out.

It has its own nginx location and CSP (`nginx/headers-admin.conf`): one script hash,
`connect-src` path-scoped to `<supabase>/auth/v1/` and `<api>/v1/admin/` from
`config/admin.json` (so the user routes, PostgREST and storage cannot be reached from the
page), `img-src 'self' data:` for the TOTP QR code, `form-action 'none'`, `frame-ancestors
'none'`. Every other page keeps `connect-src 'none'` and the two theme hashes. The shared
security headers live in `headers-common.conf`, so a location with its own CSP does not
lose them; a location includes exactly one of the two CSP snippets, never both (two CSPs
intersect). The postbuild allows the admin script on `admin.html` only, and no other page may
carry it. `noindex` by header and meta tag; not linked, not in the sitemap or `robots.txt`.

Would change if the site gets more dynamic pages: then the admin page moves to its own
subdomain.

## D16 — `sessionStorage` on `/admin` holds the operator's session (2026-11-05; amends D5)

D5's "nothing else is stored" no longer holds for `/admin`: the operator's session (access
and refresh token) is kept in `sessionStorage['ryft.admin.session']`, never in
`localStorage` and never in a cookie. `sessionStorage` is per tab and per origin: it is gone
when the tab closes and is not shared with other tabs, but every page of `ryftapp.de` loaded
in the same tab (and a tab made with "Duplicate tab") can read it. So `src/admin/leave.ts`
clears it on `pagehide` unless the Navigation API announced a navigation to `/admin` itself.
A browser reload, pull to refresh and a URL typed in the address bar fire no `navigate`
event, so they cannot be told apart from leaving and sign the operator out: the safe
direction, chosen over keeping the token readable by the next page. Changing section
(`#users`) is a same-document navigation and keeps the session.

What makes the remaining exposure acceptable: the marketing pages run no dynamic code (two
hashed scripts, Trusted Types) and are served under a CSP with `connect-src 'none'`. The operator signs in again (password manager and TOTP) after closing the tab or
reloading. The v2 hardening is a subdomain.

## D17 — The admin page has forms, talks to two origins, and its strings are English-only (2026-11-05)

Amends the site's "no forms", "no third-party requests" and two-language rules for this page
only. The sign-in and TOTP forms exist for password-manager autofill (`form-action 'none'`;
the script handles submission). The page connects to the api and to the project's Supabase
Auth, both named in its footer; every other page still makes no request beyond the site. Its
strings are for one operator, live in the bundle, outside `messages/{en,de}.json`, and there
is no `/de/admin`: the page sits outside `[locale]`, so the two-language checks do not apply
to it.

## D18 — English only; the German pages are gone (2026-11-05, kept 2026-11-14; amends D8; amended by D27)

The user's decision of 2026-11-05, kept on 2026-11-14 when the restyle it was made for (light
only, Inter; platform #142) was dropped: the site is English only, the same as the app. The
theme switch, the dark appearance and Satoshi stay as they are. German goes because every
page, legal text, string and OG image existed twice. So: `src/app/[locale]`, `messages/de.json`,
`content/legal/de`, `content/science/de.mdx` and `public/og/de.png` are deleted, with the
language switch, the hreflang alternates, the German sitemap entries and
`scripts/check-messages.mjs` (parity has nothing to compare; `tests/messages.test.ts`
keeps the empty-string check). `src/lib/i18n.ts` keeps `Locale`, `messages()`,
`localePath()` (now the identity) and `intlLocale()` (`en-GB`), so the views compile
unchanged and a second language can come back without touching them.

Consequences:
- Older builds of the app link to `/de/privacy`, `/de/terms` and `/de/impressum`; nginx
  answers every `/de/…` with a 301 to the English page (`e2e/routes.spec.ts`), cached for an
  hour. The redirect's capture is the decoded path, so it is held to the trailing-slash rule's
  safe characters (platform #156): it starts with a letter or digit and holds only letters,
  digits and `/ . _ -`, so Location is never `//host`, `/\host` or a header with a control
  character; any other `/de/…` path is a 404 (`tests/nginx.test.ts`). The move to Firebase
  Hosting (C1) must carry the same 301 in `firebase.json` (the C1 spec, platform
  `docs/work/2026-11-14-gcp/design.md` §8, says so).
- The English legal notice carried the VAT and consumer-dispute statements only by linking
  to the German page; they are ported into `content/legal/en/impressum.mdx` as they were.
- `scripts/lib/policy.mjs` checks the English privacy page only. The repository's own guards
  (`scripts/check_policy_in_force.sh`, `scripts/pin_images.sh`) looked for both languages
  and are changed with this (platform D230).
- `content/legal/privacy-versions.json` keeps every version (2026-10-20, 2026-10-26); each
  keeps its English page. The version in force does not change with this.

Would change if the user wants German back: `messages/de.json`, `content/legal/de` and a
`[locale]` segment again, from this PR's parent commit.

## D19 — Firebase Hosting serves the site, not nginx (2026-11-16; C1, platform D233)

_Amended by D25: the nginx image is gone, so the last paragraph's check of its headers against `firebase.json` is gone too; `tests/hosting.test.ts` pins the shared headers itself, and `tests/output.test.ts` reads the policies from the built `firebase.json`._

The export moves from the nginx image on EKS to Firebase Hosting in the project `ryftlab-site`
(Spark plan, no billing account; platform `docs/work/2026-11-14-gcp/design.md` §8). The pages
are unchanged. nginx's config becomes `firebase.json`:
- The build writes it (`scripts/firebase-json.mjs`, postbuild, after `csp.mjs`). The rules are
  the pure `firebaseJson()` in `scripts/lib/hosting.mjs`, from the same CSP sources as the nginx
  snippets. It is git-ignored, like `nginx/csp.conf`.
- firebase-tools is one exact version, in `.firebase-tools-version` and nowhere else, always
  with npm's install scripts off. `deploy.yml`'s `site` job (once `SITE_DEPLOY` is `on`) runs
  it as `npx --yes firebase-tools@<it>`. The emulator (`npm run e2e:hosting`, `npm run hosting`,
  project `demo-ryft`, no login) installs it once into `node_modules/.cache/firebase-tools-<it>`
  (`npm ci` clears it). There one package gets its install script, `re2` (`npm rebuild re2`),
  and `scripts/hosting.mjs` stops unless `re2` loads. The deploy doesn't serve, so it needs no
  `re2`.
- `scripts/check-hosting.mjs` holds runbook step 10's assertions. It runs against the emulator
  in CI and live after every deploy.

What `firebase.json` says:
- `public: out`, `cleanUrls: true`, `trailingSlash` unset, and no logging keys.
- `ignore: ["**/*.gz"]` and nothing else: `firebase init`'s `**/.*` would drop `.well-known/`.
- Redirects, all 301, in this order:
  1. #156's trailing-slash rule, `^/(?P<p>[A-Za-z0-9][A-Za-z0-9/._-]*)/$` → `/:p`.
  2. `/de` → `/`, an exact `source`, so it never depends on how Hosting fills a capture that did
     not match.
  3. `^/de/(?P<p>…)$` → `/:p`, with the same safe capture (D18).
- One rewrite: the app-link paths go to `/open.html`.
- The headers are written as `regex` only, in RE2's syntax and anchored.
  - The shared set (nginx's `headers-common.conf`, value for value) is on every path.
  - The marketing CSP is on every path except exactly `/admin`. RE2 has no lookaround, so this
    is a complement (`allExcept('admin')`).
  - Cache-Control goes from general to specific.
  - The AASA gets `Content-Type: application/json` and an hour's cache.
  - `/admin` is last, with the admin CSP, `no-store` and `X-Robots-Tag`.
- `tests/hosting.test.ts` pins every rule. For a table of paths, and for every path of up to
  seven characters over a small alphabet, exactly one CSP rule matches and it is the right one.
  The last matching Cache-Control rule is checked per path class, every Location stays on the
  site, and #156's capture tables are kept. `tests/output.test.ts` checks that the built file is
  `firebaseJson()` of the build's hashes, with the same two policies as `nginx/csp*.conf`.

What Hosting's docs leave open: each point is tested against the emulator in CI's `web-e2e`
(`e2e/hosting.spec.ts`, which logs `observed: …` per case) and again live (`check-hosting.mjs`).
Where the emulator and the docs disagree, the emulator wins, but no Location may ever start with
`//` or `/\`. The session that wrote this couldn't run the emulator: its sandbox refused
`npx firebase-tools` and every Node run. **What it observed** comes from CI's `web-e2e` on
#194 (run 43857046841, firebase-tools 15.35.0 with `re2`, so RE2 matching): 195 Playwright tests
passed (5 skipped) and all 34 checks of `check-hosting` passed. Live Hosting is checked again
after every deploy.
- **(a) One CSP per response, the admin one on `/admin` only.** The two CSP rules are disjoint,
  so the result doesn't depend on how Hosting merges rules.
  - Observed: exactly one CSP on every response. The admin policy is on `/admin` only, and the
    marketing one is on `/`, `/privacy`, the 404s, `/administrator`, `/adm`, `/admin.html`'s 301,
    the AASA and the app links. (Live, `/admin.html`'s 301 has the admin one: web D21.)
  - Observed: `/%61dmin` → 200 with the **marketing** CSP. The emulator matches headers against
    the path as sent and finds files by the decoded path, so `admin.html` is served there under
    the stricter policy. Its script is blocked, the page does nothing, and nothing is widened.
    It also lacks `/admin`'s `X-Robots-Tag` and `no-store`. Nothing links that URL, and the page
    is static, with no data in it. Accepted.
- **(b) A `headers` rule sets the AASA's Content-Type.** The file has no extension.
  - Observed: 200, `Content-Type: application/json`, an hour's cache, no redirect.
  - The body is byte-identical to `public/.well-known/apple-app-site-association`.
- **(c) `/de` → `/`, `/de/` → `/de`, `/de/privacy` → `/privacy`.** Observed as expected. Bare
  `/de` is answered by its exact rule, not the capture rule, and `/de/privacy/2026-10-20` →
  `/privacy/2026-10-20`.
  - Observed: **the `redirects` rules' 301s carry no header rules** (0 of 8 security headers,
    no Cache-Control). That covers #156's trailing slash, `/de`, `/de/…` and `/admin/`.
  - Observed: **`cleanUrls`' 301s carry all of them** (`/privacy.html`, `/admin.html`: 8 of 8
    and the path's Cache-Control). (Live, `/admin.html`'s and `/admin/`'s 301s carry `/admin`'s
    headers: web D21.)
  - nginx sent them on every redirect. A bare 301 carries no content, so it's accepted. The
    tests allow none, fail on two, and `check-hosting` reports the count live.
  - One cost: the hour's Cache-Control meant for the `/de` 301s (D18) doesn't reach them. A
    browser may keep a 301 that has no Cache-Control for good. If German comes back under `/de`,
    visitors who followed one of these redirects may keep landing on the English page until their
    cache clears. Live Hosting may differ; `check-hosting` shows it.
- **(d) `//`, `/\` and `%5C`.** Observed: no Location ever left the site. (Live, Google's front
  end answers `//` first: web D21.)
  - `/privacy/` → `/privacy`.
  - `/%5Cevil.example/`, `/de/%5Cevil.example`, `/a/%5Cevil.example/`, `/%2F%2Fevil.example/`
    and `/de//evil.example` → 404.
  - `/x//` → 301 `/x/`, then `/x`. The capture may hold `/`, so it isn't the 404 that design §8
    expects. The Location stays on the site, so it's accepted.
  - `//evil.example/` → 404. The emulator doesn't merge slashes; live Hosting may answer 301
    `/evil.example`, which is accepted.
- **(e) Query strings on the redirects.** Observed: kept on every redirect, as nginx did
  (`/de?x=1` → `/?x=1`, `/privacy/?x=1` → `/privacy?x=1`, `/admin.html?x=1` → `/admin?x=1`).
- **(f) One Cache-Control per response.** The Cache-Control rules overlap on purpose. Observed:
  exactly one, the last matching rule's value:
  - `/privacy` `no-cache`;
  - the app links and `/admin` `no-store`;
  - the AASA an hour;
  - `/_next/static/` a year, immutable;
  - the day-long extensions a day;
  - every other path 300 s.

  If live Hosting sends two, `check-hosting` fails ("2 × Cache-Control"), and the classes must
  be made disjoint like the CSP rules.
- **Observed in C1's first CI run: the emulator needs the native `re2`.** Its static server
  (superstatic) loads `re2` as an optional module. Without it, superstatic falls back to
  JavaScript's `RegExp`, which can't parse RE2's `(?P<name>…)`, and the emulator died on the
  first request (ECONNRESET, then nothing listening). So only `re2` gets its install script
  (above). With `re2`, the emulator matches with RE2, as Hosting does.
- Also unchecked:
  - Whether live Hosting adds its own HSTS. If it does, `check-hosting` fails on two HSTS headers
    or on a different value.
  - Whether Location is relative or absolute. The tests accept both, on the same origin only.

Differences from nginx, accepted:
1. There is no `/healthz` (no pod, no probe).
2. A 404 carries its path's headers: 300 s and the marketing CSP, not `404.html`'s `no-cache`.
3. The `redirects` rules' 301s carry no security headers and no Cache-Control; `cleanUrls`' 301s
   carry them all (c).
4. There is no `merge_slashes`: `/x//` takes two hops (`/x/`, then `/x`), on the site.
5. An app-link path with a trailing slash (`/day/`) now goes 301 to `/day` first. nginx served
   `open.html` at once. The redirects run before the rewrite.
6. `/de/<file>.png` and similar now go 301 to `/<file>.png`. nginx's extension location
   answered 404.
7. The day-long cache matches extensions case-sensitively. Only 404s are affected: every file in
   `public/` is lowercase.
8. Hosting compresses. No precompressed copies are uploaded, and `*.gz` is a 404.
9. There is no access log of ours. nginx logged no address, and that test went with
   `tests/nginx.test.ts`. Google's edge sees the visitor's IP. The privacy text's paragraph on
   the site (`docs/LEGAL_CHECKLIST.md` S6) is the user's decision, in C2.
10. Location may be absolute; the tests compare paths on the origin (`sitePath`).
11. Percent-encoded paths may match headers as sent (`/%61dmin`; see (a)).
12. The `/admin` rule is now "exactly one CSP rule matches `/admin`". It was "a location
    includes exactly one header snippet".

The nginx image (`nginx/`, `Dockerfile`, `npm run image`, `make web-image`) stays until the
platform's PR D3 removes it. While it exists, its shared headers and CSPs are checked against
`firebase.json`'s.

Would change if the first emulator or live run disagrees with an expectation above. A doubled
header is fixed by making those rules disjoint. If headers do not reach redirects, browsers
keep the `/de` 301s without D18's one-hour limit. Whether that is acceptable, or the `/de` rules
become 302s, is then the user's decision.

## D20 — Nocturne: dark-only, Satoshi Light, sentence-case labels (2026-11-17; amends D2, D3, D4, D5)

The app's Nocturne PR 1 (app #112, the app's ADR 0016) gives every colour set one value, sets
titles and numbers in Satoshi Light, drops the label style's uppercase and tracking, and makes the
app icon the wordmark (M1). The user decided that the site takes the Nocturne look through the
tokens, with no design change beyond what they carry. `scripts/tokens.mjs` reads the app at the
commit in `web/.app-ref` (platform D234; the first pin is app main at #114), which CI checks out.

What the tokens carry now (old → new):
- **Colours, one value each** (25 sets; `signal` and `on-signal` are new, and nothing on the site
  uses them yet). Background (and Graphite, on-accent) `#0b0f0e` → `#0a0c0b`; surface (and Slate)
  `#1a2226` → `#121514`; surface-raised `#263137` → `#2f312f`; text (and Mist) `#e8e7e3` →
  `#f2f1ec`, secondary 60 → 62 %, tertiary 55 → 48 %; accent (and Teal) `#3fd1b4` → `#63d2b4`;
  sleep `#8f87f1` → `#9b8af0`; strain `#5b8def` → `#5e8bea`. Warning, alert, sage and the stages keep
  their dark values.
- **Type.** Display 56 → 52 pt, number-large 40 → 34, metric 22 → 26, headline 18 → 17, callout
  14 → 15, label 11 → 13, axis 10 → 11, wordmark 17 → 15. Display, number-large, title, metric and
  the wordmark are Light (300; they were Medium), the label is Regular (400; it was Medium). Button
  (16, Medium) and tab (11, Regular) are new.
- **Labels.** `--tracking-label` 0.1818em → 0em, and a new token, `--label-transform: none`
  (`tokens.mjs` reads `ryftLabelStyle`'s own body: `uppercase` if it has `.textCase(.uppercase)`
  again, 0 when it has no `.tracking`). The wordmark keeps 0.32 em, now read from `Wordmark.tracking`.
- **Metrics.** Seven new keys (neutral, glow and hero tile radii, circle button, minimum hit target,
  pill height, item spacing). The six the site uses are unchanged.

`tokens.json` keeps `{light, dark}` per colour (the scripts and tests read `.dark`); the two are
equal. `tokens.css` sets `color-scheme: dark` and has no light block. One would come back only if a
colour set has a light value again, and then `tests/contrast.test.ts` fails ("dark-only"), so the
site gets a decision of its own.

**Dark-only (supersedes D5).** With one palette, a System / Light / Dark switch would switch nothing.
- Removed: the footer's switch (`ThemeSwitch`, its CSS, `theme` and `a11y.theme` in
  `messages/en.json`), both theme scripts and `src/lib/inline-scripts.ts`, `localStorage['ryft.theme']`,
  the screenshots' light `<source>`s, and the light `theme-color`. The one `theme-color` is the
  background token. The footer keeps its three columns; the switch's column is empty.
- So no page but `/admin` runs a script (amends D2), and the marketing CSP tightens from two hashes
  to `script-src 'none'`. The postbuild fails when any page but `/admin` carries a `<script>`;
  `csp.mjs` and `firebase-json.mjs` fail on a marketing hash; `check-hosting.mjs` reads a marketing
  policy that allows a script as "other". The admin page's policy is unchanged.
- Nothing is stored in the browser on the marketing pages. `/admin` keeps its `sessionStorage` (D16).
- The light captures in `public/screenshots/` stay: `scripts/screenshots.mjs` still writes both
  appearances from the app's captures, and no page loads the light ones. Dropping them is a change
  to that script.
- Playwright still runs every page under a dark and a light system setting, and checks that the
  page stays dark under both (`color-scheme`, the background, the screenshot's source).

**Type (amends D3 and D4).**
- The wordmark is Satoshi Light, as the app's `Wordmark` (D3 said Medium).
- Satoshi Light joins Regular, Medium and Bold: the same Fontshare zip and the same ITF FFL
  (self-hosting allowed, the files git-ignored, no subsetting, no conversion), pinned by SHA-256 in
  `config/fonts.json`. Bold stays declared, and no page asks for it.
- **The LCP risk.** Headings and numbers are Light, text is Regular and emphasis Medium, so a page now
  fetches three font files. D4 measured a third file at 1.35 → 1.5 s against the 1.5 s budget
  (Lighthouse, mobile). If Lighthouse fails on it, which weights a page uses is a design decision
  for the user, not a fix inside this change.

**Labels.** Every label takes its case and tracking from the tokens: `Label`, the gauge's and the
Today tiles' labels, table heads, the lock-up's tagline, the styleguide's sample and the admin page's
"admin". The app's rule that a surface-raised fill carries text-primary or text-secondary, never
text-tertiary (its ADR 0016, 2.5), already holds here: the site puts only text-primary on that fill.
`tests/contrast.test.ts` checks primary and secondary on it.

**Icons keep the mark.** The favicon, touch icons and the OG image are drawn from the mark
(`src/lib/mark.ts`, geometry unchanged) in the token colours, and need regenerating for the new
Graphite and Mist (`npm run icons`, `npm run og`; the OG card now takes its weights, the wordmark's
tracking and the label's case from the tokens). Whether they follow the app's new wordmark icon (M1)
is the user's decision.

_This paragraph ("Icons keep the mark") is superseded by D22; the rest of D20 stands._

Would change if the app gets an appearance option again (its ADR 0016 says that needs an ADR of its
own); then the site decides separately whether to follow.

## D21 — check-hosting expects production; the emulator's answers need `--emulator` (2026-11-17; amends D19)

The first live check after a deploy (`deploy.yml`'s `site` job, run 44101115872, 2026-11-17)
failed 4 of its 36 checks. All four were expectations taken from the emulator (the firebase-tools
of `.firebase-tools-version`, D19's observations). Live Hosting answers differently in two places:
- **The admin redirects.** Live, `/admin.html` and `/admin/` → 301 `/admin` carry `/admin`'s
  headers: the admin CSP, `X-Robots-Tag: noindex, nofollow`, `X-Frame-Options: DENY`. On the
  emulator, `/admin.html`'s 301 (cleanUrls) carries the marketing headers, 8 of 8, and `/admin/`'s
  (a `redirects` rule) none (D19 (a), (c)).
- **`//`.** Live, Google's front end answers `/x//` and `//evil.example/` before Hosting does: 307
  to `/x/` and to `/evil.example/`, with `X-Frame-Options: SAMEORIGIN` and no CSP. The emulator
  answers 301 or 404 (D19 (d)).

The decision:
- `e2e/hosting.spec.ts` pins the emulator, because that is what CI can run. Its tests are
  unchanged; a comment at those paths points here.
- `scripts/check-hosting.mjs` pins production by default: `deploy.yml`'s live check runs it without
  a flag. With `--emulator` it pins the emulator: `scripts/hosting.mjs exec` (`npm run e2e:hosting`)
  passes it.
- The mode changes two things, and `--emulator` keeps exactly what was expected before:
  - `redirectWant()` gives a 301 to `/admin` the admin CSP and `X-Robots-Tag` live, and the
    marketing CSP with `--emulator`. Every other redirect wants the marketing CSP in both modes.
  - `slashWant()` lets the two `//` probes take 301, 307 or 404 live, with Location `/x/` or
    `/evil.example/` added, and sets `frontEnd`. With `--emulator` they take 301 or 404, as
    before.
- On a 307 under `frontEnd`, `responseProblems()` doesn't check the CSP's kind or the shared
  headers' values. A 307 on any other probe fails, as before. The `%5C` probes are unchanged.

Why nothing is weakened:
- The admin redirects get `/admin`'s own policy and `X-Robots-Tag`, as `/admin` does. A 301 has no
  content for a CSP to govern; what the check is for, one CSP and never two, still holds. The live
  check requires their `X-Robots-Tag`, and a CSP there must be the admin one (on a redirect, as
  before, a header may be missing but never doubled).
- A front-end 307 must still have its status in the list and exactly one Location. That Location
  must be a path of this site (`sitePath`: one `/`, then neither `/` nor `\`, no host, no other
  origin) and one of the listed ones. A header sent twice still fails.

The residual risk: on a front-end 307 the header values aren't checked. Its `X-Frame-Options` is
`SAMEORIGIN`, not `DENY`, and it has no CSP. These are redirects with nothing of the site in them;
the browser follows the Location to a page that carries the site's headers.

Would change if Hosting or its front end answers differently: the live check fails, and the new
expectation is recorded here first.

## D22 — Icons from the app's wordmark icon (M1) (2026-11-17; supersedes D20's "Icons keep the mark")

The user decided on 2026-11-17 that the site takes the app's new icon, M1 (app #112, the app's ADR
0016): "RYFT" in Satoshi Light on the near-black tile, no mark. It comes from the app at the pin
(`web/.app-ref` = `7358f0c99b7a6eb544521e87407b7d2c9bc09556`). The icons stop using the orbit mark,
and nothing else in the design changes beyond the mark and its colours.

**The source is the app's raster, at its largest size.** The app has no vector of M1. Its
`scripts/icon-spec.swift` and `scripts/render-icon.swift` set the word with CoreText (Satoshi-Light.otf
at 27.27 % of the tile, 0.02 em tracking, the tile the `Background` colour set, the word
`TextPrimary`) into `Ryft/Assets.xcassets/AppIcon.appiconset/AppIcon-{Light,Dark,Tinted}.png`: three
identical, opaque 1024 × 1024 PNGs, and 1024 is the set's only size. `scripts/lib/app-icon.mjs`
resolves the app as `tokens.mjs` does (`RYFT_APP_DIR`, absolute or relative to `web/`, default
`../../app`; `npm run icons -- --app <dir>` and the same for `og` override it), reads `Contents.json` and takes the largest image (points × scale; on a tie, the entry
without `appearances`, so `AppIcon-Light.png`). It exits 1 when the set or the file is missing, and
it never reads a copy. The site doesn't redraw the word from the spec with its own woff2: that would
be a second rendering (another rasteriser, the woff2 instead of the otf) that can drift from the icon
the app ships.

- **The icons.** `scripts/icons.mjs` scales the 1024 source with Lanczos (sharp) into
  `favicon-32.png`, `apple-touch-icon.png` (180, full bleed: iOS rounds it), `icon-192.png`,
  `icon-512.png` and `icon-maskable-512.png`, all opaque. `site.webmanifest` keeps its shape; its
  background and theme colour are the tokens' background. The orbit mark's composition constants
  and the `mark.ts` import are gone from the script.
- **Maskable.** The script measures the word's ink on the source (every pixel that differs from the
  tile's colour) and checks the ink box's four corners against the 80 % safe circle (radius 0.4 of
  the side, 409.6 px on 1024). If they lie inside, the maskable icon is the full-bleed icon. If not,
  it pads the source evenly with the tile colour until the farthest corner lies inside, and says so.
  At the pin the ink is x 209..815, y 412..611 (606 × 199 px). Its farthest corner is 319.1 px from
  the centre, 31.2 % of the side, so it sits 90.5 px inside the circle. The maskable icon is the
  full-bleed icon, with no padding. The tile is `#0a0c0b`, the tokens' background.
- **`favicon.svg` is gone.** A raster can't make a vector favicon without converting Satoshi into
  outlines, and the ITF FFL allows no conversion. A favicon can't load a web font either. The head
  links `favicon-32.png` and the touch icon, and browsers that took the SVG take the PNG.
- **The OG card** (`scripts/og.mjs`) shows the app icon where it showed the orbit mark, from the
  same helper, scaled by sharp (Lanczos) and inlined as data URLs. In the logo row it is a 52 px
  tile with an iOS-like corner (22.37 % of the side, drawn circular by CSS). The big decoration is a
  300 px tile, uncropped, on the right, between the card's top and the rule. The script measures
  the copy's ink in the page and fails when the tile comes closer than 48 px to it or reaches the
  rule. The tile is the card's own colour, so both tiles carry a 1 px `separator` border. The logo
  row drops the "RYFT" text next to the tile: the icon already says RYFT, so the two read as the
  name twice. The layout, the copy and the colours are otherwise unchanged, from the tokens.
- **The drift check.** `icons.mjs` records the source's app-relative path and SHA-256 in
  `config/app-icon.json`, and `og.mjs` adds its own (`ogSha256`). `tests/app-icon.test.ts` hashes the
  app's current largest AppIcon PNG and compares it with the record, so a bump of `.app-ref` that
  brings another icon fails until `npm run icons` and `npm run og` ran against that commit. Like the
  mark's drift test, `tokens:check` and `licenses:check`, it skips without the app outside CI and
  fails when `CI` is set. CI's `web-checks` runs it in its unit tests, with `RYFT_APP_DIR` pointing at
  the app checked out at `.app-ref`. The same file checks the five PNGs' sizes, that they are opaque,
  and that `favicon.svg` stays gone.

**The header keeps the orbit mark.** At the pin, the app's `RyftHeader`, `WordmarkLockup` and
`BrandLockup` (`Ryft/Design/RyftHeader.swift`) still draw the mark next to the wordmark, and
`src/lib/mark.ts` matches `RyftMark.swift` number for number (`tests/mark.test.ts`). So `Brand.tsx`,
`Mark.tsx`, `mark.ts`, Home, Science, the charts and the styleguide keep it. Only the icons'
composition was the old mark. If the user wants the word alone in the header, that is a follow-up in
`Brand.tsx`.

Would change if the app ships a vector of the icon (the site would take it instead of the raster) or
its header drops the mark (then the site's header follows, in its own PR).

_D23 amends D22 for the tab icon (`favicon.svg`, `favicon-32.png`); the rest of D22 stands. D34 amends its tile
check (the app's `volt`, no longer the tokens' background)._

## D23 — The tab icon goes back to the site's mark (2026-11-18; amends D22)

The user saw D22 live and decided on 2026-11-18 that only the browser tab icon goes back to the
site's orbit mark, the one the header draws. The apple-touch icon, the manifest icons and the OG card
stay as D22 made them, from the app's icon.

- **The files.** `public/favicon.svg` and `public/favicon-32.png` are the pre-D22 files, restored
  byte for byte from `c17ae21^`. The head links both again, the SVG first. They were drawn before
  Nocturne, so they carry the old Graphite `#0b0f0e` and Mist `#e8e7e3`, where the tokens now
  have `#0a0c0b` and `#f2f1ec`. The user asked for the old icon itself, so the colours stay.
- **No script writes them.** `scripts/icons.mjs` makes only the touch and manifest icons from the
  app's icon. The tab icon is a committed file of the site, and the D22 drift record
  (`config/app-icon.json`) and test (`tests/app-icon.test.ts`) leave it out. The test checks that
  `favicon.svg` exists and that `favicon-32.png` is 32 × 32 (D22 had it check that the SVG was gone).
- Nothing else changes: `Brand.tsx` and the header, the OG card, `.app-ref`.

Would change if the user wants the tab icon in today's colours (then it is drawn again from
`src/lib/mark.ts`, as before D22, in its own PR) or wants the app's icon there after all.

## D24 — Lighthouse budgets against the median of 3 runs (2026-11-18)

**The red run.** The merge of #205 (`f541d70`, CI run 44261694220, first attempt) failed `web-e2e` on
one assertion: `total-blocking-time` on `/`, "expected: <=100, found: 162, all values: 162". The same
code had passed on the PR, and the rerun (attempt 2) passed. Locally, LCP once missed by 4 ms (1504
against 1500). The marketing pages run no script (`script-src 'none'`, D20), so their blocking time
measures the runner's CPU, not the site. The rerun shows the spread: on `/`, one of the three runs had
TBT 1681 ms, TTI 3019 ms and a performance score of 0.73, and the other two had TBT 0 and a score of 1.

**What `median-run` does** (`@lhci/utils` 0.16.0, which the pinned `@lhci/cli` 0.16.0 installs:
`src/representative-runs.js`, `src/assertions.js`). It takes no median of anything we assert. For
each URL, LHCI picks one representative run: the run nearest the median first contentful paint and
the median time to interactive.

```js
// representative-runs.js, lines 17–22 and 64
function getMedianSortValue(lhr, medianFcp, medianInteractive) {
  const distanceFcp = medianFcp - getAuditValue(lhr, 'first-contentful-paint');
  const distanceInteractive = medianInteractive - getAuditValue(lhr, 'interactive');

  return distanceFcp * distanceFcp + distanceInteractive * distanceInteractive;
}
    representativeRuns.push(sortedByProximityToMedian[0][0]);
```

An assertion with `median-run` then reads that run alone:

```js
// assertions.js, lines 446–448 and 502–504
  const medianLhrs = computeRepresentativeRuns([
    lhrs.map(lhr => /** @type {[LH.Result, LH.Result]} */ ([lhr, lhr])),
  ]);
    const options = {aggregationMethod, ...assertionOptions};
    const lhrsToUseForAudit = options.aggregationMethod === 'median-run' ? medianLhrs : lhrs;
    const auditResults = lhrsToUseForAudit.map(lhr => lhr.audits[auditId]);
```

So LCP, CLS, TBT and the score were four readings of one run, picked by FCP and TTI, neither of
which has a budget here. "All values: 162" is that one run. The run is not the one with the median
performance score either: the score plays no part in the choice. The log doesn't show the other two
runs' TBT, so whether `median` would have passed that run isn't known: if two of its three were
over 100, it fails under `median` too, and that is right. What is known is the rerun: one `/` run
at 1681 ms and a score of 0.73, two at 0, the case `median` passes and `median-run` passes only
when it picks one of the two.

**What `median` does.** Every run's value goes in, and the middle one is asserted:

```js
// assertions.js, lines 85–91
function getValueForAggregationMethod(values, aggregationMethod, assertionType) {
  if (aggregationMethod === 'median') {
    const medianIndex = Math.floor((values.length - 1) / 2);
    const sorted = values.slice().sort((a, b) => a - b);
    if (values.length % 2 === 1) return sorted[medianIndex];
    return (sorted[medianIndex] + sorted[medianIndex + 1]) / 2;
  }
```

With 3 runs that is the second of the sorted values, for each metric on its own. A budget fails when
2 of the 3 runs miss it. A run that reports no value is dropped (lines 90 and 108): with two left,
the median is their mean.

**The decision.** LCP, CLS, TBT and `categories:performance` use `median`. `numberOfRuns` stays 3,
and every value stays: LCP 1500 ms, CLS 0.05, TBT 100 ms, performance 0.95, script 81 920 bytes,
accessibility 0.95, best practices 0.95 (warn), SEO 0.9. The method is set on each assertion, where
it is read: a top-level `aggregationMethod` next to `assertMatrix` throws (`assertions.js`, line
540), and one per matrix entry would set it for that entry's every assertion (lines 440, 502). The
other four keep LHCI's default, `optimistic` (line 168, `aggregationMethod = 'optimistic'`). That is
the best run: the lowest value for a maximum, the highest score for a minimum (lines 93–96). Their
values don't vary between runs, so `median` would assert the same number and change no verdict:
- `resource-summary:script:size` counts the bytes of one build, the same in every run.
- `categories:accessibility`, `categories:best-practices` and `categories:seo` audit the same static
  HTML. In the rerun, all twelve runs scored 1, 1 and 0.92. axe in Playwright (`e2e/site.spec.ts`,
  every page) is the accessibility gate that fails on a regression.

**Why the budgets stay.** Neither the slow CI run nor the 4 ms local miss means the site got slower.
The pages ship no script and three font files (D4, D20), and a normal CI run still has TBT 0 and LCP
about 0.9 s on `/`. A wider budget would let a real regression through on every run. The median keeps
each number meaning what it says, measured on most runs instead of one. It ignores one bad run, and
it fails a page whose runs mostly miss, which `median-run` passed whenever the run it picked was the
good one. `tests/lighthouse.test.ts` pins the 3 runs, the methods and the values. It also runs the
installed LHCI's `getAllAssertionResults` on synthetic runs: one run of three over a budget passes,
and two fail, at the middle value.

Would change if two of three runs miss on CI (a real regression, or a runner that stays slower): then
the page or the budget is a decision of its own, not the aggregation. An LHCI upgrade that moves
`assertions.js` fails the test until its aggregation is read again.

## D25 — The nginx image is gone (2026-11-19; platform D246, PR D3; supersedes D6, D7, D14; amends D12, D19)

The platform's PR D3 removes Kubernetes, Argo CD, Vault, the admission policies and AWS (platform
D246). The nginx image (D6) was kept until then (D19), and nothing shipped it after D19: Firebase
Hosting serves `out/` with the generated `firebase.json`. It goes in the same PR:
- Removed: `Dockerfile`, `.dockerignore`, `nginx/` (the server config, the header snippets and the
  generated `csp.conf` and `csp-admin.conf`), `scripts/container.mjs` (`npm run image`, `serve`,
  `serve:stop`), `scripts/precompress.mjs` (only the image build ran it, D7), `scripts/csp.mjs` (it
  only wrote the nginx snippets), and `docs/handoff/` (the patches that put the image on the
  cluster, D14). No dependency changes; `package-lock.json` is untouched.
- The CSPs have one output, `firebase.json`. `scripts/firebase-json.mjs` already made the checks
  `csp.mjs` made: the build stops when a marketing page carries a script (D20) or the admin page
  doesn't carry exactly one (D15). What `firebase.json` says is unchanged: `scripts/lib/hosting.mjs`
  changed in comments only, and the two policies of `scripts/lib/csp.mjs` not at all. `ignore:
  ["**/*.gz"]` stays, so a stray precompressed copy is never uploaded.
- Tests: `tests/output.test.ts` reads both policies from the built `firebase.json` and checks they
  are the marketing policy without a hash and the admin policy with the built one;
  `tests/hosting.test.ts` pins the shared headers value for value (the set `headers-common.conf`
  sent); `tests/csp.test.ts` checks that each policy is one header value, where it checked the
  nginx snippets.
- The policy check (`scripts/check-policy-version.mjs`, `scripts/lib/policy.mjs`) reads
  `deploy/run/config.env`, the published version, and `docker-compose.yml`, which must agree with
  it. The per-service copies went with the cluster's manifests. `--strict`, the warnings and
  problems, and the checks of the pages and `privacy-versions.json` are unchanged.
- Outside `web/`, in the same PR: the Makefile's targets for the image, Dependabot's Docker entry
  for `web/`, and CI's change paths for the image.

Would change if the site ever needs a server of its own again. Then it starts from Hosting's rules
in `scripts/lib/hosting.mjs`; the image is in the history before PR D3.

## D26 — The site in Nocturne; the pin moves with it (2026-11-26; amends D1, D9, D20, D22)

**What Nocturne means for the site.** D20 took the app's Nocturne tokens and left the design alone. This
takes the design: the app's components, drawn in static HTML, CSS and SVG, on every page. **No web spec
existed** (D20 said "no design change beyond what they carry"; no branch or document described one), so
`docs/NOCTURNE.md` is derived from the app at the pin: ADR 0016, the Nocturne brief and design documents
(`design.md`, `design-pr6-{a,b,c}`, `accent-map.md`), `Ryft/Design/*.swift` and the shots. Each of its
rules names the app file it comes from and what it becomes here, or why it doesn't apply. The spec is the
site's, not the app's: where the app's reason is a phone (a pinned tab bar, 11 pt labels) the site does
the web's thing and says so.

**The pin moves, in this PR (overrides `web/CLAUDE.md`'s "move the pin in its own PR").** `web/.app-ref`
goes from `7358f0c` to `ea52758e4eb26dd8b52ba9e6867d7a66d94cd145` (app main at #142, so it has PR 4 to 6 of
the Nocturne work and the gate that deleted the legacy names). The brief for this work allows it: the
design can't be taken from one commit and the tokens from another, and a separate token PR would leave the
site on tokens whose components (`card-radius`, `accent`) the app has since removed.
- **What the pin changes.** The legacy colour sets are gone (`accent`, `teal`, `on-accent`, `graphite`,
  `mist`, `slate`, `sage`, the four `stage-*`): 25 sets become 16, with `recovery` and `accent-color` new.
  `Theme.Metrics` has no `cardRadius`, `tileRadius` or `cardPadding`: the tokens now carry `neutral-tile-radius`
  22, `glow-tile-radius` 24, `hero-tile-radius` 28, `circle-button` 40, `min-hit-target` 44, `pill-height` 52,
  `item-spacing` 12, `control-outline` 1.5, `list-row-height` 46 and `card-padding` 16 (from
  `CardSpec.padding`). The glow tile's ellipse and stops are new tokens (`--glow-*`, from `GlowTileSpec`).
  `scripts/tokens.mjs` reads `Card.swift` and `GlowTile.swift` too and fails when any of that moves.
  Running `make web-tokens` twice gives no diff.
- **The icon did not move.** The app's `AppIcon-Light.png` is the file `config/app-icon.json` records
  (SHA-256 `dffc372e…`), so `tests/app-icon.test.ts` stays green and the touch and manifest icons need no
  regeneration. The OG card's script now takes `background`, `text-primary` and `text-secondary` (the
  tagline line was teal); **the OG PNG itself was not regenerated** (see "Left out").
- **The app's `/journal/<date>` link.** The pin's `AppRoute` has a `journal` case (the journal reminder's
  tap). `tests/aasa.test.ts` compares the AASA with it and failed, so the AASA, `APP_LINKS` (the `open.html`
  fallback and its no-store rule) and the tests and live probes that list the app links have `/journal/*`.
  That is a change to what the deployed AASA claims: the merge ships it.

**What was left out, and why.**
- **The screenshots on the pages.** `public/screenshots/`, `components/Screenshot.tsx` and
  `scripts/screenshots.mjs` stay, unused except for `DeviceFrame`. The captures are of the app before PR 4,
  and the script can't make new ones from the pin (the app dropped the light captures and the Train
  session). The home page and Support draw their figures instead (Today, rest timer and sets, the journal
  card, the insight cards): that is also what keeps the pages at no images, and the LCP budget unchanged.
  The strings those figures need are in `messages/en.json` (`home.today`, `home.features.train.sample`,
  `home.features.insights.cards`); the legal texts and every other UI string are as they were. Support's
  screenshot of the Account card is gone with the capture; its steps stay as text.
- **The OG card's PNG and the screenshot pipeline.** `npm run og` and `npm run screenshots` were refused in
  the session that made this PR, so `public/og/en.png` is the one D22 made. It needs `npm run og` with the
  app at the pin (the script is updated for the token names).
- **What doesn't apply to a website**: see `docs/NOCTURNE.md` §4 ("Left out"). In short: forms and every
  form control, circle buttons, the launch sequence and entrance animation (they need a script), a pinned
  tab bar, Dynamic Type tiers.
- **Admin.** Its CSS maps the removed names to `recovery`, `background`, `text-primary` and the neutral
  radius; its radii are 22 where they were 16 and 18. Nothing else about it changed.

**How it is held.** `tests/nocturne.test.ts` reads the app's Swift at the pin: every opacity in
`src/styles/nocturne.css`, the halo and flat border, the ruler's tick opacity and the dot numeral's glyph
table, row for row, and the lit dots per digit. `tests/contrast.test.ts` has the new pairs (recovery, Volt,
`on-signal` on `signal`). `e2e/visual.spec.ts` takes every page under a dark and a light setting at both
widths as JPEGs (`RYFT_SHOTS_DIR` or `test-results/`), with the operator's name, address and phone masked
(Playwright's `mask`, so the pixels never exist) and fails when a heading or table cell holds one the mask
would miss. `e2e/behaviour.spec.ts` no longer reads a screenshot's `currentSrc`.

Would change if the app's design moves again (the pin and `NOCTURNE.md` move together, in one PR) or if the
user wants the app's own captures back on the pages (then `screenshots.mjs` is rewritten for the app's
dark-only set, and the drawn figures stay or go).


## D27 — German legal pages and public beta (RFT-196, 2026-12-02; amends D18)

The owner's decision on 2026-12-02 for the public beta in Germany on 1 January 2027 restores
German for the privacy policy in force and its permalink, the current terms and their permalink,
Impressum, support and beta. The rest of the site stays English. The owner publishes the
German legal drafts after legal review. Translation uses the English document's version,
so the privacy version in force and recorded consent are unchanged.

The German content and the beta route determine the exceptions to Hosting's language redirect.
The generated RE2 pattern accepts the other safe paths, and its redirect and cache rules use
the same pattern. Bare `/de` redirects to `/`. The trailing-slash redirect runs first.
German pages get the marketing policy and normal page cache. Each pair gets language links.
Both pages must be indexable for hreflang metadata, so today only beta has it.

The tracker tables and Apple Health permission steps use a generated snapshot of
`Content/trackers.json` at the app pin. `npm run trackers` projects the fields the pages use,
and CI checks drift when it runs `npm run tokens:check`. The two beta pages show the opening
date until the public TestFlight URL is set at build time.

Which language binds is the lawyer's answer (RFT-156): no page says it. Each German legal page
carries a `TODO(user)` at the top, and its draft note says only that it is a draft under review.
A German page lists every earlier version, linking to the English permalinks (no German text
exists for them). `tests/legal.test.ts` holds each German file to its English page's version
and German privacy and terms to the newest English version: a new English version fails until
its German file moves with it or is removed, so `/de/privacy` never shows an outdated text as
the current one. While a German legal page is a draft, the English pages stay what the app links
to for consent.

Revisit when legal review clears publication, when English legal content changes and its
translation needs review, or when the app pin changes the tracker data.

**Amended 2026-12-02 (#312 r1): drafts are served at permalinks only.** The first version
linked every German path and exempted the aliases from Hosting's 301, so a draft was public
at `/de/privacy` and linked from the footer. Now `scripts/lib/german-paths.mjs` reads the
German front matter and returns `served` and `published`. `/beta` is both. A permalink
`/de/<doc>/<version>` (the file's name for privacy and terms, the front matter `version` for
Impressum and support, which got `[version]` routes) is always served and is published when its
file is. An alias `/de/<doc>` is served and published only when the file of the version it shows
(the newest German one for privacy and terms) is published; until then D18's 301 to the English
page and its `german` cache rule apply to it. The generated RE2 pattern is fed `served`, so
publishing is a change to `status` and nothing else. Every link (`localePath`, the footer,
the language link, links inside German content, the beta page), the sitemap and hreflang use
`published`: a draft is linked from nowhere and every link to it goes to the English page, and an
English legal page shows no "Deutsch" link. A draft stays `noindex`, with no hreflang, and its
canonical is its permalink. A draft never says the app asks for consent to it: `versionNote` is
shown on published pages only. `tests/german.test.ts` flips fixture front matter to published and
checks the alias is served and linked; `tests/output.test.ts` checks every exported page for links
to a draft.

**Amended 2026-12-02 (#312 r1): the beta pages do not advertise access before launch.** The
first version showed the join steps (install, "sign in with Apple or Google", the Apple Health
steps, consent) as soon as a build existed, and the TestFlight button once the link was set. Now
the pre-launch page is the default: the opening date (1 January 2027), "what you need", the
sources, support and privacy, and no join or sign-in instructions, no Apple Health steps, no
consent step and no button; its `description` and `lead` (`beta.preLaunch` in both message files)
invite nobody to join. The launch content shows only when the build has BOTH `NEXT_PUBLIC_BETA_OPEN=1`
(exactly "1"; the repository variable `BETA_OPEN`, passed in `ci.yml` and `deploy.yml` next to
`TESTFLIGHT_URL`) AND `NEXT_PUBLIC_TESTFLIGHT_URL`; either alone leaves the pre-launch page
(`isBetaOpen` in `src/lib/site.ts`, `tests/beta.test.ts`, `tests/output.test.ts` against the
export). The sources section stays: it names Google Health only as a data source in a limit of one
tracker, which is a fact about what reaches Apple Health, not an offer to sign in. The word
"Google" is therefore absent from the rest of the pre-launch page, not from the page. The
TestFlight button on `/open` (the universal-link fallback) follows the same predicate. Going live
is two repository variables and a deploy, but only after the legal texts allow it: privacy §2/§3
and terms §2/§4 (and support) still say the beta is by invitation and Sign in with Google is not
offered, so their new texts (for privacy, the owner's decision on a new version) merge first and
`BETA_OPEN` is set after (the owner's steps, platform `docs/STATUS.md`). No check ties the two
together; the home page is unchanged.

## D28 — A bilingual fallback for hydration stickers (2026-12-07, amends D27)

A hydration sticker links to `/h/{tag_id}`. The AASA includes `/h/*`, and Hosting rewrites the path to the
static `sticker.html` with `Cache-Control: no-store`. The page presents English and German together, with
`lang="de"` on the German section. It links home and offers TestFlight while the beta is open.

The fallback has `noindex` and `no-referrer`. It runs no script, reads no part of the link and uses no analytics.
The signed-in app resolves the sticker for the caller's account.

## D29 — A newer English privacy draft has a permalink (2026-12-08, amends D27)

The English `/privacy` alias and canonical URL follow the newest `status: published` page. The policy
check requires that version, the last entry in `privacy-versions.json` and `PRIVACY_POLICY_VERSION` to
agree. Any newer English privacy page must be a draft. The 2026-12-17 beta draft has no effective date.
Its English and German permalinks show the draft banner, use their own canonical URLs and carry `noindex`.
Version lists, language links and the sitemap omit the draft permalinks. The English draft links to the
policy in force, as does the language switch on its German translation.

The German alias still follows the newest German file and Hosting redirects it to English while that
file is a draft. Both German privacy permalinks remain available. The live Hosting check continues to
check the version supplied by deployment, and the platform's publish guard still guards a version bump.

## D30 — Signal Atlas homepage (2026-12-09)

The public homepage uses the approved light design and pixel R. A dedicated Next.js root layout
keeps its typography, palette and artwork local to this route. CSS animates the five topics and
implements the controls using native radio buttons, a pause checkbox and disclosure elements.
The static export and marketing CSP remain script-free. Nutrition is presented as a journal concept.
The existing score formula links, setup instructions and FAQ remain reachable from the homepage.

Homepage controls have a minimum target of 24 × 24 CSS px under WCAG 2.2 AA, SC 2.5.8.
The approved console has no room for 44 px topic keys. Score and app-view choices retain 44 × 44 px targets.

The visible “Rotate through all topics” radio is selected on entry. Arrow keys select a topic or return to
rotation. A separate, persistent “Pause topic rotation” checkbox keeps its state across those choices.
Reduced motion shows a static topic.

The existing `/#privacy` link reaches “Privacy at a glance”, with consent before upload, optional usage
analytics, the website's cookie and third-party statement, and a link to the full policy.

The focused skip link stacks above the header on desktop and phone so its label and focus ring are visible
on the first Tab press.

Both dark footers use the shared light `--atlas-focus-on-dark` token for keyboard focus outlines with
at least 3:1 contrast against the footer background.

## D31 — Public document layout (2026-12-09)

The public pages share the landing palette and pixel wordmark. Help, FAQ and legal documents use a common resource index. The FAQ uses the existing homepage answers. Published legal text, draft status, locale links and canonical versions keep their existing sources.

## D32 — The science guide has its own Hosting site (2026-12-09)

The guide lives at `docs.ryftlab.de` on the `ryftlab-docs` Hosting site with its own Content Security Policy.
With `SCIENCE_DOCS_DEPLOY=on`, the site workflow publishes the guide first, then the main site with Science
links to the guide's overview. Main-site Hosting ignores `science/docs/**` on every release.

With any other value or an unset switch, ryftlab.de keeps its Science links to `/science` and the reference
omits the documentation link. Turning the switch off requires a run by hand to put those links back.
A push skips the site deploy when `web/` is unchanged. The docs site's previous release stays live,
unlinked and no longer checked live; to take it down the owner runs
`firebase hosting:disable --site ryftlab-docs --project ryftlab-site` (the next deploy with the switch on
puts it back).

## D33 — The site in the Direction design (2026-12-15; replaces D30 and D31 at the switch)

The owner asked on 2026-12-15 for the whole public site to be rebuilt in the Direction design of the new app,
with the motion the owner approved. The spec is the package in `docs/work/2026-12-15-direction-web/`
(`owner-prompt.md` is the owner's text, `handover.md` the design handover, `copy-landing.md` the landing copy,
`reference/` the target pages at 1440 and 390 wide, `images/` the app pictures, `wordmark.svg`, `icons.json`).
The Figma file is `MAChpyOXAIV6loMbRtzZx4`, page `RYFT · Direction · Web`; it is read, never written.

**What it replaces.** At the switch (the last PR, after the owner's explicit go) the Direction pages replace
the Signal Atlas homepage (D30) and the public document layout (D31). Until then D30 and D31 stay in force for
the live paths, and so do the "Homepage" section and the "public pages use the shared fixed paper palette"
sentence of `web/CLAUDE.md`; the switch PR rewrites both. `/admin` is not part of this design and does not change.

**The owner's four decisions.**
1. **The name** is "RYFT" in capitals in every public string, title, description, social image and manifest,
   with the app's wordmark (`wordmark.svg`) in place of the lower-case name and the pixel R. Code identifiers,
   URLs, file names and the brand denylist do not change.
2. **App pictures** are the images in `images/` (Today, Sleep, Health, the Train card), not HTML rebuilds.
   The Journal panel, the Trends panel, the score rings and every bar are HTML and SVG, because they animate.
3. **The whole site moves together.** The old site stays live until the switch.
4. **Motion** is the choreography in `handover.md` → Motion, as in the two scroll films, in CSS only.

**The preview path.** The site had no way to stage unreleased pages (`scripts/preview.mjs` is a local server
for `out/`, not a staging path), so the new pages are built under `/preview/…` until the switch: `noindex`,
absent from the sitemap and from `robots.txt`, linked from nowhere but each other, served under the same
marketing CSP (`script-src 'none'`), and covered by the same brand, link, Lighthouse and no-script checks as
the live pages. A merge deploys them, so they are reachable by URL before the switch; they carry nothing that
is not public already (the site's own copy, sample data, the legal texts in force). The switch moves the routes
to the real paths and removes `/preview/`.

**The web type scale.** `handover.md` → Tokens and type (Display, H2, H3, Score, Lead, Body, Button and the
others, at desktop and mobile sizes) has no counterpart in the app: the app's type scale is for a phone. It
lives in one hand-written web file, next to the generated tokens, and nowhere else. That file holds sizes,
line heights, weights and tracking only: no colour, and no label's case or tracking that the app does define.
This amends the "type scale" part of `web/CLAUDE.md`'s rule "Tokens come from the app" for the Direction pages.

**Colours come from the app.** The Direction colours are the app's `Ryft/Direction/Design/` on the app's main.
The pin in `web/.app-ref` predates that folder: the pin moves in its own PR, then `scripts/tokens.mjs`
generates the Direction values next to the existing ones. No colour is typed by hand.

**Typeface.** The new pages use the system font stack and add no font file (the app's Direction layer uses the
system typeface; Figma shows Inter as a stand-in). Satoshi stays until the switch; the switch PR lists what its
removal changes (the font script, the licences page, the tests) and asks the owner first.

**Order.** One PR per step, each green before the next: this decision and the package; the pin, then the
tokens; the shell and parts; the landing page still, then its motion; Beta; Science; the documents and Support;
FAQ, Open in RYFT, Sticker and the 404 page; the switch.

**Open, for the owner before the motion step.** (Settled below.) The site's motion tokens come from the app (`--motion-quick`
250 ms, `--motion-standard` 400 ms, `--motion-slow` 600 ms), while the films use 0.5 to 1.2 s and one easing
curve (`handover.md` → Open points, 2). Either the app gains these values, or the scroll-driven ranges carry
the film's timings (a scroll range has no duration; only the load animations in the hero have one).

**Settled in step 5 (2026-12-16, by the lead under the owner's rule D9).**
1. *The film's values live in one hand-written web file*, `src/styles/direction-motion.css` (durations, distances,
   the move curve `cubic-bezier(0.16, 1, 0.3, 1)` and ease-out-back), next to `direction-type.css`. The generated
   `--motion-quick/standard/slow` (250/400/600 ms) keep their job, the transitions of controls. Why: only the
   hero's load entrances have a duration at all (everything else is scroll-driven, where a duration becomes a
   length of scroll); squeezing the hero's 1.0–1.4 s into 600 ms would no longer be the film the owner approved
   (decision 4 above); the app has no token for a web page's entrance, the same reason the web type scale is
   web-only; and asking the app for tokens it would never use couples two repositories for nothing.
2. *1 s of film is 200 px of scroll.* The desktop film scrolls about 236 px a second, in stages; 200 keeps every
   range short enough that nothing waits half-faded on screen, and turns the film's 90 ms stagger into the 18 px
   the site's existing scroll entrances already use. A range starts where the film starts an element, 100 px
   inside the window (bars 150 px), plus its stagger.
3. *No blur.* The film sharpens headline words from a blur; the owner's rule moves only transform and opacity (with
   `stroke-dashoffset` named for rings and the trend line), so the words rise and fade without it.
4. *Bars keep their drawn width* and scale from the left over it, so they rest at exactly the step-4 shape.
5. *Both guards hold the load entrances too*, so an engine without scroll timelines shows a still hero, as the
   owner's rule asks of every start state.

**Settled in step 9 (2026-12-16, by the lead under the owner's rule D9).** FAQ, Open in RYFT, Sticker and the
404 page are `/preview/faq`, `/preview/open`, `/preview/sticker` and `/preview/not-found` (a 200 page with
`noindex`; the real 404 stays `global-not-found.tsx` until the switch).
1. *Open and Sticker get the navigation and footer as drawn*, although the live `/open` links nowhere into the
   site. Nothing on the page reads the URL, and `referrer: no-referrer` stays, so a click never forwards an auth
   callback's query.
2. *The FAQ's contents card says "On this page"*, the site's own string; the drawing's "Topics" is not site copy.
3. *The FAQ is grouped by topic in the drawn order* (Getting started, Scores and signals, Privacy and data), the
   items in the order of `messages/en.json`, every item rendered ("How do I join?" too, which the drawing omits).
   Question, answer and link are the live strings with only the name in capitals; a built-site test compares
   them with `/faq` word for word.
4. *The subpage motion values are a pinned copy* in `src/styles/direction-pages.css` (`.dp-page`), equal to
   `direction-motion.css` by test, because an open sibling PR edits that file; the switch folds them together.

**Settled in step 6 (2026-12-16, by the lead under the owner's rule D9).**
The Direction previews use the live Beta build-time switch from web D27. The launch state requires both
`BETA_OPEN=1` and a configured `TESTFLIGHT_URL`. The before state shows the Support button and a single
“When it opens” card. The public Beta copy and preview landing label say January 2027, after the owner
moved the launch to 12 January, and "how to join will be on this page on that day" became "when it opens"
(no day to point to any more; live `/beta` and `/de/beta` change with it). The switch on without a link keeps the
before state, body and description alike: no button, no steps, no dead link. The dated statement in the privacy policy stays with the owner and legal
review. A second Direction root layout serves `/preview/de/beta` with `lang="de"` and the German skip
link. The Direction shell uses the existing locale link rules and translates the shell labels the German
page needs. Both previews follow D33's staging rules.

**Settled in step 7 (2026-12-16, by the lead under the owner's rule D9).**
`/preview/science` renders the live page's own `content/science/en.mdx`, so the two templates cannot drift; the
Direction route alone maps its tables, formulas and prose onto the Direction parts and writes the name as "RYFT".
The model version comes from that file's front matter (`content/science/meta.json`, named in the owner's text and
in `web/CLAUDE.md`, does not exist; `tests/science.test.ts` pins the front matter to `docs/SCORING.md`). The
Recovery weights table gets the drawn bars, sized from the table's own numbers. A check of every number against
`docs/SCORING.md` found seven sentences out of date or loose (the calibrating rule, sex for Strain now that
privacy 2026-12-17 names it, late data rescoring later days, "an early sign of illness", "curves" that are
partly published, the re-written workout copy); they were corrected in `en.mdx`, so live `/science` changes with
the next deploy. The usual range per driver (platform D437) is stated in "Baselines and calibration" as
`docs/SCORING.md` words it. The page is English only (web D27). The preview navigation, footer and landing link to
`/preview/science`; live pages do not.

Would change if the owner drops a step, moves the switch, or the app's Direction design moves (the pin and
the tokens move together, in their own PR).

**Settled in step 8 (2026-12-16, by the lead under the owner's rule D9).**
The Direction documents are staged at `/preview/privacy` and `/preview/terms` with all their English version
permalinks, plus `/preview/impressum`, `/preview/support` and `/preview/licenses`. German privacy, terms,
Impressum and Support are served only at their version permalinks under `/preview/de/`, so the drafts follow
the live publication rule. Licences are English only (web D27). The legal body renders the live MDX without
a text transform, and a built-site test compares it with the live pages. The meta card uses the live strings,
including the in-force line, without the reference's separate “Status” label. Every document has an “On this
page” card, which the references show only on Support. In-text links to staged documents point into the preview
after applying the live German link rules. The shared footer continues to link to the live documents until
the shell is next touched (#420 changes the shell). The licences page keeps the Satoshi and photograph lines
until the switch, when the owner decides whether to remove them.

**Settled for the scroll moment (2026-12-21, by the lead; the owner's "ja" to the head architect's proposal).**
The homes get one pinned scroll moment, night into morning, at the top of `#how` (`.dl-runner` with the sticky
`.dl-morning`; plan in `docs/work/2026-12-21-scroll-moment/`).
1. *CSS scroll timelines, not a script.* The brief asked for a small client component with one
   `requestAnimationFrame` loop; the site runs no script on any public page (D2, D20, `script-src 'none'`, the
   postbuild's check), and opening the marketing CSP for motion is the owner's call, not a side effect. A view
   timeline on the runner drives every beat as an `animation-range` window of `contain 0%`–`contain 100%`, as the
   rest of the Direction motion does; the browser runs it off the main thread.
2. *Only opacity, transform and `stroke-dashoffset` move* (the last one only in `dl-` keyframes, for the rings, as
   step 5 named it). The pin, the runner's height (260svh from 760px, 200svh below) and `#how`'s negative scroll
   margin (so the chapter track's "Morning" lands on the finished morning) sit inside both guards. Anywhere else
   (reduced motion, no scroll timelines, a screen under 520px high) the page is the static final state: today's
   text plus the three rings drawn to the sample values, no pin, no extra height.
3. *No new words or numbers.* 23:38 and 03:00 come from the sleep chart's axis, the rings from the score panels
   (Recovery 82 %, Sleep 91 %, Strain 12.4 of 21) under the page's "Sample data".
4. *Light text only over the night, dark text only over the light*, tested both ways in
   `e2e/direction-landing.spec.ts`; the light at the horizon is white, not the accent.

**Tightened (2026-12-21, by the lead; the owner's finding after #444: "much too far apart, and not smooth").**
Plan, shots and measurements in `docs/work/2026-12-21-scroll-moment-tighten/`. Amends points 2 and 4.
1. *Shorter, and no empty screen.* The runner is 170svh from 760px and 140svh below (p now runs over 70svh / 40svh).
   The heading and body are on the stage from its first frame; on desktop the time row spans, heading and body
   stack on the left and the rings sit on the right, one block. The static state is unchanged.
2. *One ink step instead of a late fade.* The stage's text is Pure over the night and Carbon over the morning and
   switches in one step at p ≈ 47.5 %. Two fixed inks can't both reach 4.5:1 at one sky (4.27:1 at the crossover),
   so the sky steps across the gap at the same moment (Carbon at 56.5 % to 51.5 %), and the horizon light starts
   only after the step. `color` is allowed in the `dl-ink` keyframes only; the e2e test checks every visible text
   on the stage against the composited sky at every 1/40 of p (≥ 4.5:1).
3. *Linear, overlapping windows.* Every beat on the stage is linear: the film's ease-move has a slope of about 6 at
   its start, so on a scroll timeline one wheel notch drew most of a ring. The rings overlap (10–50, 25–65,
   40–80 %); p 80–100 % holds the finished morning.
4. *`stroke-dashoffset` stays.* The only CSS-only alternatives that composite (rotating half-ring masks) need new
   markup per ring; three 150 px arcs cost little paint (the trace in the work folder).
5. *The bar drops its blur over the stage.* `timeline-scope: --dl-stage` on `.dl-page` lets the bar take the
   runner's timeline: while the stage is pinned (`contain 0%`–`contain 100%`, only the sky is under the bar) it has
   no `backdrop-filter` (allowed in `dl-glass` only) and keeps its tint, so its colour does not change. Without
   `timeline-scope` the bar keeps its glass; the e2e test checks both states.

## D34 — The touch icons take the app's Volt icon; the tile is checked against the app's `volt` (2026-12-15; amends D22)

The pin to app `903cc9a` (D33's step 2a, #388) brings the app's new icon (app #234): the RYFT wordmark in Carbon
`#151515` on a Volt `#d1fa38` tile, the Figma export `docs/work/2026-12-12-direction-ui/figma/app-icon/default-1024.png`,
pinned by the app's `AppIconTests`. The owner decided on 2026-12-15 to take it now (#388, option A), so the live
apple-touch icon, the manifest icons and the OG card change with this merge, before D33's switch. The tab icon
stays the site's mark (D23).

**The check, not the icon, changes.** D22 had `scripts/icons.mjs` require the tile to equal the tokens' background,
because the old icon's tile was the app's `Background` colour set. The new tile is Volt, a Direction colour, so
that check fails by design. The tile must still be one colour (the ink and edge checks stand), and that colour must
be the app's `DirectionColorToken.volt`, read from `Ryft/Direction/Design/DirectionColor.swift` (the only file
where the app spells a Direction colour as a literal) by `scripts/lib/direction-colors.mjs`. No hex is typed in
the site. `tileProblem()` in `scripts/lib/app-icon.mjs` holds the rule, and `tests/app-icon.test.ts` proves that the
old background, white and a one-step near miss fail.

**Why a parser and not a token yet.** The Direction colours aren't colour sets, so `scripts/tokens.mjs` doesn't
produce them at this pin. Teaching it now means regenerating `tokens.{css,json}` and `swatches.css`, which is step
2b. The parser is the smaller change, and step 2b's `tokens.mjs` reuses it, so the tile and the token can't come
from two readings of the app.

- **The record.** `config/app-icon.json` gains `tile`, the colour `icons.mjs` measured. The test checks that the
  four committed icons' corner pixel is that colour (the maskable one too: full bleed, or padded with the tile
  colour, as before), and, with the app present, that it is the app's `volt`.
- **The manifest keeps the tokens' background** for `background_color` and `theme_color`. D33 doesn't move them, and
  the live pages are still Nocturne until the switch. The switch PR decides them again with the Direction tokens.
- **The OG card** is redrawn from the same icon by `npm run og`, unchanged in method.

Would change if the app's icon moves off Volt (the check names another Direction colour, by the owner's
decision), or the app makes Volt a colour set (then the tile is checked against the generated token).

## D35 — The Direction tokens: generated colours, one hand-written type file (2026-12-15; D33 step 2b)

**Colours.** `scripts/tokens.mjs` reads `Ryft/Direction/Design/DirectionColor.swift` at the pin with D34's parser
(`scripts/lib/direction-colors.mjs`), so the icon's tile and the tokens are one reading of the app. It writes the
app's ten `DirectionColorToken` values (cloud, pure, carbon, volt, recovery, sleep, strain, muted, hairline,
inactive) and the one tint `handover.md` names (icon tiles, "Volt at 50 %": `volt-50`) next to the old palette:
`--direction-*` in `tokens.css`, `direction.{colors,tints}` in `tokens.json`, `.swatch-direction-*` in
`swatches.css`. Nothing old is renamed or removed; no page uses them before the switch. The tint's opacity is the
only number the web adds; a new tint is a line in `DIRECTION_TINTS` with the handover's words beside it. The
app's shadow ink (`shadowInkHex`) is not a token: the web handover names no shadow. `tokens.mjs` now also takes
`--app <dir>`, like `icons.mjs`.

**Contrast.** `tests/direction.test.ts` holds the text tokens (carbon, muted) to 4.5:1 on Pure and Cloud, and the
owner's rule: Volt, Recovery and Strain are never text on Pure or Cloud, so the test fails if one of them joins
the text list, and it pins why (each is under 4.5:1 on a ground). The list is a contract, not a scan: no page
uses the tokens yet, so the page steps set text only in its colours, and a page-level check comes with the first
page. The test also fails when the generated values differ from the app (with the app present; in CI it is at
the pin), alongside `tokens:check`; a missing app skips outside CI, a file the parser can't read always fails.

**Type.** The web type scale has no counterpart in the app (D33): it lives in `src/styles/direction-type.css` only,
typed from `handover.md` → Tokens and type and → Subpages, as `--direction-type-*` with a desktop and a `-mobile`
value per style. It picks no breakpoint and sets no colour. Where the handover gives no line height (H3, card
title, score, the small styles) or no weight (H2 on dark, call to action, the page and section titles, body,
caption), the property is absent, not guessed: the page step decides it and amends this entry. The handover's
one mobile value for the three body sizes (15 / 22) is read as all three.

Would change if the app adds a Direction type scale or colour sets (then both are generated), or the handover
names another tint.

## D36 — The Direction shell and parts, on `/preview/parts` (2026-12-15; D33 step 3)

**The page.** `/preview/parts` shows the navigation, the footer, the wordmark, the 61 icons with their names, the
buttons, pills, cards (radius 32, 28, 24), icon tiles, the page header, the "On this page" card and table cards.
`/preview/` itself is left for the landing step. The parts are server components in `src/components/direction/`
(`Shell.tsx`, `Parts.tsx`, `Icon.tsx`, `Wordmark.tsx`) with one stylesheet, `src/styles/direction.css`.

**The route group.** `src/app/(direction)/` has its own root layout (like `(atlas)`, D30): the system font stack,
`tokens.css`, `direction-type.css`, one light theme, and the skip link to `#main` for every preview page (each
page's `main` carries that id). The browser's `theme-color` is the generated Cloud. No font file is loaded.

**Kept out of the index (D33's staging rule).** Each preview page sets `noindex` through `pageMetadata` (as
`/styleguide` does). `sitemap.ts` doesn't list it, and `robots.txt` is unchanged: a `Disallow: /preview/` line
would announce the path. No `X-Robots-Tag` rule was added to `hosting.mjs`, so the marketing CSP rule is still the
only header rule that matches `/preview/parts` (web D19). The preview links out to live pages (`/science`, `/beta`,
`/#how`, the documents), and no page outside `/preview/` links in. `npm run links` and Lighthouse take
`/preview/parts` as an extra entry, because the crawl starts at `/` and would never reach it; the no-script check
(the postbuild and `tests/output.test.ts`) covers every built page already.

**The icons and the wordmark** are copied into `src/components/direction/` (`icons.json` as is, kept out of
Prettier; the wordmark's paths in `wordmark-paths.ts`), and `tests/direction-shell.test.ts` fails when they
differ from the package. They draw in `currentColor`: neither file carries a colour.

**Values the handover leaves open.** One breakpoint, 960px: below it the 390 frames, from it the 1440 frames
(the in-between widths reflow; the landing step shows 768 and 1024). The type values D35 left absent are set in
`direction-type.css`, in its own block: weights and tracking from the nearest drawn style (page title as H2, 600,
−2.5 %), and line heights between 1.27 and 1.47 times the size, tighter for the larger styles, as the drawn
styles run (Lead 1.5, H2 1.07). This amends D35's "absent, not guessed" for those values only.

**The glass bar.** Solid Pure with a Hairline ring by default; inside `@supports (backdrop-filter)` it becomes
Pure at 70 % opacity on its own layer, blurred. That opacity is a number, not a new colour. The test holds Carbon
text on that layer above 4.5:1 over Carbon, the darkest thing that can scroll under it.

**Accessibility.** Text is Carbon or Muted on Pure and Cloud, Pure on Carbon; never Volt, Recovery, Sleep or
Strain. Every link, button and summary has a `:focus-visible` outline. The mobile "On this page" row is a native
`details`. No motion in this step.

Would change if the handover draws the in-between widths, or the landing step needs a second breakpoint.

## D37 — Direction studio in English and German (2026-12-17, RFT-236 W)

`/preview` and `/preview/de` share one static landing and the Direction shell. Both pages support
language changes on narrow screens. The navigation uses the same beta state as the landing.
The English Science page and published English documents are shared while German documents
remain drafts. The Direction Science prose transform removes the old Today placement claim
from Readiness. The MDX, scoring model, public pages and legal copy stay unchanged.

The preview’s German route sits below the preview prefix. The metadata helper therefore takes
both home paths explicitly. Each page names its own canonical, the other language, English
as x-default and a localized runner card. Visible footer text supplies MobileApplication
microdata without a script. Noindex stays in the HTML. Robots, sitemap and public pages do
not advertise either preview route. This lets us verify the final HTML while the current site
remains live.

The owner-supplied photographs have responsive derivatives in `public/studio/`. Source filenames,
Pexels IDs and widths live in `config/direction-landing.json`. Both 1200 × 630 social cards use
the dawn runner from Pexels 10168171. A white sans-serif headline ends in an italic serif
phrase, matching the hero. The full-width hero uses the original 3:2 frame on wide screens
and a 4:5 crop below 760px. That crop keeps the runner two thirds across the image with
the complete stride visible. The 800px portrait AVIF has its own encoder settings so
we can meet the mobile LCP budget without reducing desktop quality. The closing beta
invitation loads Pexels 33995259 lazily.

On both preview homes, postbuild joins the exported tokens, type and accessibility sheets in
source order under a shared content hash. It leaves them separate if a source contains an import
or URL, or if the expected sequence changes. The export tests check the hash and original bytes.
The larger sheets stay separate. Both hero images load eagerly. The full-bleed runner receives
high fetch priority and the Today illustration receives low priority.

On both homes a sticky navigation bar floats over the full-width photograph. White links
and focus outlines sit on dark frosted glass with a solid Carbon fallback. Below 760px the
three links move to a visible second row. The page reserves the height of the bar, its top
inset and another 16px when scrolling to anchors or focused controls. Other preview pages
keep their existing navigation.

After the hero action, four time links lead to the morning scores, journal, workout and
sleep sections in reading order. Both languages use the same local targets. The Today
screen is the only device in the hero. The hero, charts and score panels use CSS motion.
Scroll effects require browser support for view timelines. Reduced motion keeps the page
static and anchor jumps immediate. Native links, radio buttons and disclosure controls work
without JavaScript. Inactive score links leave the tab order as soon as the selection changes.

The hero uses the original Figma Today screen (`app-today@3x.png`) in Apple’s official black
iPhone 18 Pro portrait frame. The owner supplied the mounted Apple package. Keep the frame
outside Git and the export. Ship only finished responsive Today composites. Both languages
label the screen as illustrative sample data. The percentage shown for Strain and the Fuel
label belong to the design sample. The interactive explanation uses the 0–21 Strain scale.
Before public release, compare the artwork with the shipping app and resolve both discrepancies.

See [review and switch checks](../README.md#direction-design-the-site-since-the-switch) before changing any public URL.

## D38 — The switch: the Direction design is the site (2026-12-18; D33 step 10)

The owner gave the go on 2026-12-18 ("go, starte die Umschaltung"). The plan is
`docs/work/2026-12-18-direction-switch/plan.md` (the platform repository's `docs/`). The Direction pages
(D33–D37) moved from `/preview/…` to the paths of the site they replace, the old pages left routing, and
`/preview` became a 301. **D30 (Signal Atlas) and D31 (the public document layout) are superseded**; the
"Homepage" section and the paper-palette sentence of `web/CLAUDE.md` are rewritten in this PR, as D33 said.

**The paths.**

| Path | Now |
|---|---|
| `/`, `/beta`, `/faq`, `/science`, `/open`, `/sticker`, `/support`, `/impressum`, `/licenses` | 200 Direction page |
| `/privacy` (in force, `no-cache`), `/privacy/<v>`, `/terms`, `/terms/<v>` | 200 Direction page, same cache as before |
| `/day…`, `/sleep…`, `/insights…`, `/journal…`, `/train…`, `/auth…`, `/invite…` | 200 `open.html`, now the Direction Open page, `no-store` |
| `/h/<id>` | 200 `sticker.html`, now the Direction Sticker page, `no-store` |
| `/.well-known/apple-app-site-association` | unchanged |
| `/de`, `/de/beta`, `/de/<doc>/<version>` | 200 Direction German page; `/de` was a 301 to `/` |
| `/de/privacy`, `/de/terms`, `/de/impressum`, `/de/support` | the alias page is exported; Hosting serves it once its German file is published, until then 301 to English (unchanged) |
| other `/de/<p>` | 301 to `/<p>` (unchanged) |
| `/preview`, `/preview/<p>` (`/preview/de/<p>`) | 301 to `/`, `/<p>` (`/de/<p>`), one hop, cached an hour (`CACHE.german`) |
| `/parts` | the shared parts on one page, `noindex`, in no sitemap and linked from nowhere |
| `/styleguide`, `/admin` | unchanged |
| unknown path | 404 with the Direction 404 (`global-not-found.tsx`) |

**Calls.**
1. *Indexing.* Every promoted page is indexable except the app-link pages (`/open`, `/sticker`), the 404, and
   the drafts (a legal text with `status: draft`, as before). `/parts` and `/styleguide` stay `noindex` dev
   pages. Both homes are in the sitemap; `/` and `/de` are each other's hreflang, `x-default` is `/`; the Beta
   pair is the same (`/beta`, `/de/beta`).
2. *One metadata helper.* `src/components/direction/metadata.ts` wraps `pageMetadata`: canonical, hreflang,
   Open Graph and Twitter as the site always had them, an absolute title, the name in capitals (`pageMetadata`
   takes a `siteName`). The pages other than the homes keep the shared `/og/en.png` card; the homes keep their
   own runner cards (D37). The legal pages use the rules of the former `legalMetadata`, ported: the alias is
   the canonical of the newest version it shows (English always, German once published), a draft's permalink is
   its own canonical and `noindex`, hreflang only between two published texts.
3. *German aliases.* `/de/privacy|terms|impressum|support` pages are exported whether or not the German file
   is published, as the old `(de)` aliases were; `scripts/lib/german-paths.mjs` and Hosting decide whether they
   are served. Static export cannot skip a page, and a draft alias that Hosting 301s is never seen.
4. *The language link returns to the document pages.* The old document pages had one (English on German pages,
   German on English pages once published); the Direction documents had none in the preview. The navigation's
   EN/DE link is back on them, with the old rules (`alternatePath` in `Documents.tsx`).
5. *Hosting.* Bare `/de` is a page: its exact 301 is gone and the `german` cache rule is `^/de/<english-only>$`.
   `/preview` and `/preview/<safe path>` are 301s after the trailing-slash rule, with the same safe capture as
   every other redirect (a Location starts with a letter or digit). `tests/hosting.test.ts`, `check-hosting.mjs`
   (and so `deploy.yml`'s live check) and `e2e/switch.spec.ts` walk the table.
6. *The policy gate reads the new page.* `check-hosting.mjs --policy-only` took the effective date from the
   second span of the version paragraph; the Direction meta card puts it in the paragraph after the version
   line. The gate accepts both. Without this the gate fails on the switch.
7. *`/styleguide` stays*, a `noindex` developer page on the old tokens in its own root layout (`(en)`). Nothing
   links to it.
8. *Satoshi stays.* D33 asks the owner first; this PR does not remove the font script, the font files in the
   export or the Satoshi lines on `/licenses`. The photographs, their provenance line (AI-generated, no real
   people) and the German line stay as D37 left them.
9. *Left in the tree.* The old views (`src/views`, `src/components` outside `direction/`, the Atlas CSS) are
   no longer routed. Some still serve the science guide's own site (`scripts/science-docs.mjs`, web D32) and
   `tests/beta.test.ts`; removing the rest is a clean-up PR, not part of a switch that must stay easy to
   revert. The subpage motion copy in `direction-pages.css` (step 9, item 4) is also still there.
10. *The preview tests* compare against the content (the MDX source, `messages/`, `docs/SCORING.md`) where
    they compared the Direction page with the old live page; the old page no longer exists.
11. *The homes' joined base sheet (D37) may carry url().* With fewer routes the bundler puts the shared
    `@font-face` rules into the first Direction chunk, so the join that skipped any sheet with a `url()` stopped
    joining. The joined file sits in the same directory as its sources, so a relative `url(../media/…)` resolves
    to the same file; the postbuild now refuses only `@import`, and the built-site test pins every `url()` to
    `../media/`. Those `@font-face` rules load nothing on a Direction page (no element uses Satoshi); they go
    with Satoshi (item 8).
12. *Two test files meet the open privacy PR #431* (`e2e/routes.spec.ts`, the sticker test; `tests/output.test.ts`,
    the privacy-alias block): both PRs change the same assertions, the switch for the Direction markup ("RYFT",
    hreflang on the home, the meta card's link). No legal text, `privacy-versions.json` or policy version
    conflicts. Whichever merges second keeps the other's text and applies its own change to those lines.

Rollback: revert the merge commit; `deploy.yml` redeploys the old site (OPERATIONS → The site). Browsers that
cached the old `/de` 301 (`max-age=3600`) reach `/` for up to an hour after the switch.

## D39 — A single mobile navigation row and the default iOS icon (2026-12-19)

Below 960px, every Direction page keeps the wordmark, beta link and a 44px menu control in a 56px
sticky bar. The dark menu holds the existing links and any available language switch. The panel scrolls
on short screens and fades in only when motion is enabled. At 960px and above, the homes use a grid to
center the links and reserve space for the language and beta controls. This keeps FAQ clear of the
language switch when readers increase German text spacing or use a wider font.

The home hero still switches at 760px. The shorter portrait cover brings the timeline and the original
Today picture up with the headline. The photo stays full bleed and section links clear the bar by 16px.

A native auto popover stays open after a same-document jump in Chrome. On the homes the menu therefore
uses the URL fragment. Opening it targets `#menu`, closing it targets `#navigation`, and choosing `#how`
or `#faq` closes it in the same tap. The two fixed targets preserve scroll position and add browser
history entries. On the homes below 960px, Escape leaves the menu open and Back after closing it reopens
it. Tabbing past the close link moves focus into the page and leaves the menu open. Use the close link or
tap outside the panel to dismiss it. Subpages use a native auto popover with Escape and light dismissal,
with fragment links as a fallback where popovers are unavailable.
Both layouts share a single set of destination links. The marketing CSP and static export stay unchanged.

The browser icons now come from the default iOS artwork in
`Ryft/Assets.xcassets/AppIcon.appiconset/AppIcon-Light.png`, also used for the Apple touch and install
icons. The source at app commit `6bd70fbb` matches the recorded source at the web pin. The site and
science guide use the 16, 32 and 48px PNGs and the 180px touch icon. The artwork hash versions icon URLs
so browsers can replace the old mark. The generator and export tests cover the references and assets.

## D40 — About RYFT and technology enquiries (2026-12-20)

About is a static Direction page in English at `/about` and German at `/de/about`. Both appear in
the sitemap and have their own canonical URL, reciprocal language links and localized social cards.
English is the default. The German path registry serves About directly and keeps draft legal aliases
pointing to English. Beta links to the localized `#partnerships` section. Current Apple Health data
sharing and planned direct connections are described separately. The contact is a mail link.

The fourth destination shares the same desktop grid on homes and subpages. At 960px and above the
link group stays centered while the language control and beta button have their own columns. This
prevents enlarged German text from intercepting a click on the language switch. Smaller screens
keep the home fragment menu and the native subpage popover from D39.

The cover uses Pexels 5036843 and the strength photograph uses Pexels 841131. The mobile cover has
a separate crop. Both photographs use local AVIF and WebP files. Run `node scripts/about-og.mjs`
from `web/` to regenerate the two About cards. Only the heading and strength photograph move, and
only when the reader allows motion. Both pages use the existing Lighthouse budgets and marketing CSP.

The owner-approved Pexels credit replaces only the last sentence of each imprint and appears in both
languages on Licences. The registry and effective date changes belong to #441, which must land first.
The German draft status, privacy version and beta configuration stay unchanged.

## D41 — A closer look at Sleep on both homes and a Volt tab icon (2026-12-21)

The Today image in the runner remains the single accessible phone. On supported screens, scrolling
centers it and moves the contents between the fixed status and tab bars. A crop of the Sleep card
moves with the screen, grows beyond the frame, then returns. The crop and the screen use the same
local Today artwork. Both are decorative. The original picture and its caption remain available
while the crop loads or if it fails. On phones up to 2× density, the crop uses the 640px asset.
At the mobile Lighthouse viewport the screen, masks and original picture use the same variant.
This keeps the larger artwork out of the runner's loading path. Denser phones and desktop layouts use 960px for the crop.

The shared home imports `direction-device.css` after the landing and motion styles. A named view
timeline inside the hero controls the phone independently of the following morning sequence. This
keeps the existing chapter links and lets the reader reverse the motion by scrolling back. Print,
reduced motion, unsupported browsers and screens too short for the sequence retain the original
layout. Public pages keep their script-free policy.

Browser tabs use the app's Carbon R on Volt at every size. The generator reads the glyph and colors
at `web/.app-ref`. Its content hash updates the icon and manifest URLs across both exports. The
Apple touch and install icons keep the full wordmark.

## D45 — Allow a native launch notification request on two beta pages (2026-12-21)

The owner requested an optional launch notification (platform D450). While the waitlist build
switch is exactly `1` and the beta is closed, only `/beta` and `/de/beta` can submit one form.
Both use the exact HTTPS action `https://api.ryftlab.de/waitlist/subscribe`. Postbuild checks the
method, destination, input names, locale and draft notice identifier. The web and API switches are
independent. Opening TestFlight takes precedence and removes the form and both header exceptions.

The RE2 rules are disjoint so each response has one CSP. The beta pages still forbid scripts and
connections. During collection only, they use `Referrer-Policy: strict-origin`. With
`no-referrer`, Chromium and WebKit send a null Origin on this cross-origin POST. Sending only
the origin lets the API enforce its allowlist without disclosing paths or query strings.
Other pages keep `no-referrer` and `form-action 'none'`, including the separate admin document.
