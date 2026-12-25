// firebase.json for Firebase Hosting (web D19): what scripts/firebase-json.mjs writes after the
// build, from the export's script hashes and the policies of ./csp.mjs, so the CSP stays one
// source. Pure and dependency-free: tests/hosting.test.ts calls it
// with fixture hashes, and scripts/check-hosting.mjs reads the header values from here.
//
// Hosting has no locations. Every `headers` rule whose pattern matches the REQUEST PATH applies, on
// every status (a 404 gets the headers of its path, not those of 404.html). How Hosting combines two
// matching rules that set the same header is not documented, so:
//  - the CSP rules are disjoint: marketing excludes exactly /admin and, only while collecting,
//    /beta and /de/beta (written without lookaround, which RE2 lacks);
//  - every other header except Cache-Control is set by one rule only;
//  - the Cache-Control rules go from general to specific (reported: the last matching rule wins).
// Every pattern is a `regex` in RE2's syntax, anchored ^…$, so it means the same whether Hosting
// matches the whole path or searches it. ANY is any character, a line break included: `.` stops at
// \n in RE2 and in JavaScript, and a decoded path may hold one.
import { adminPolicy, policy } from './csp.mjs';
import { resolve } from 'node:path';
import { readGermanPaths } from './german-paths.mjs';

const german = readGermanPaths(resolve(import.meta.dirname, '../..'));
/** The paths under /de that Hosting serves itself: the home, /about, /beta, every permalink, the published aliases. */
export const germanServed = german.served;
/** The subset that links, the sitemap and hreflang may point to (web D27, #312 r1). */
export const germanPublished = german.published;
/** The aliases (/privacy, …) whose German page is a draft: Hosting still 301s them to English. */
export const germanDraftAliases = [
  ...new Set(germanServed.filter((path) => /^\/[^/]+\/[^/]+$/.test(path)).map((path) => path.split('/')[1])),
]
  .map((doc) => `/${doc}`)
  .filter((alias) => !germanServed.includes(alias));

const ANY = '[\\s\\S]';
// #156: what a redirect may put into Location. It starts with a letter or digit, so Location never
// begins with "//" or "/\" (another host to a browser), and holds no backslash, space or control
// character.
const SAFE = '[A-Za-z0-9][A-Za-z0-9/._-]*';

const LETTERS_AND_DIGITS = ['ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz', '0123456789'];
const NON_SLASH = [...LETTERS_AND_DIGITS, '.', '_', '-'];
const SAFE_END = `[A-Za-z0-9/._-]*[A-Za-z0-9._-]`;

// Keep the pattern compact by emitting runs of allowed characters as ranges.
function characterClass(alphabet, excluded) {
  const ranges = alphabet.flatMap((run) =>
    run.split('').reduce((ranges, char, index) => {
      if (excluded.has(char)) return ranges;
      if (index && !excluded.has(run[index - 1])) ranges.at(-1).push(char);
      else ranges.push([char]);
      return ranges;
    }, []),
  );
  return ranges.map((chars) => (chars.length > 2 ? `${chars[0]}-${chars.at(-1)}` : chars.join(''))).join('');
}

// Walk the prefixes of the German paths. A safe English-only path either ends
// at a non-German prefix or departs from the tree at the next character. Slash
// endings are handled by the preceding trailing-slash redirect.
function englishOnly(paths, prefix = '') {
  const next = new Set(paths.filter(Boolean).map((path) => path[0]));
  const other = characterClass(prefix ? NON_SLASH : LETTERS_AND_DIGITS, next);
  const alternatives = [];
  if (prefix && !prefix.endsWith('/') && !paths.includes('')) alternatives.push('');
  if (other) alternatives.push(`[${other}](?:${SAFE_END})?`);
  if (prefix && !next.has('/')) alternatives.push(`/${SAFE_END}`);
  for (const character of next) {
    const suffixes = paths.filter((path) => path.startsWith(character)).map((path) => path.slice(1));
    const literal = character === '.' ? '[.]' : character;
    alternatives.push(`${literal}${englishOnly(suffixes, prefix + character)}`);
  }
  return `(?:${alternatives.join('|')})`;
}

/** The RE2 pattern of every safe /de/<path> that is not served: those 301 to the English page. */
export const englishOnlyPattern = (served) => englishOnly(served.map((path) => path.slice(1)));

/** The first path segments of the app's universal links (the AASA); a device without the app gets open.html. */
export const APP_LINKS = ['day', 'sleep', 'insights', 'journal', 'train', 'auth', 'invite'];

/** Stable names in public/ (icons, screenshots, OG images, manifest, sitemap, robots.txt): a day. */
export const DAY_EXTENSIONS = ['png', 'svg', 'avif', 'webp', 'ico', 'webmanifest', 'xml', 'txt'];

const PERMISSIONS = [
  'accelerometer',
  'camera',
  'geolocation',
  'gyroscope',
  'microphone',
  'payment',
  'usb',
  'browsing-topics',
];

/** Default headers. D45 overrides only the referrer policy of the two collecting pages. */
export const SHARED_HEADERS = [
  { key: 'X-Content-Type-Options', value: 'nosniff' },
  { key: 'Referrer-Policy', value: 'no-referrer' },
  { key: 'X-Frame-Options', value: 'DENY' },
  { key: 'Strict-Transport-Security', value: 'max-age=31536000; includeSubDomains' },
  { key: 'Cross-Origin-Opener-Policy', value: 'same-origin' },
  { key: 'Cross-Origin-Resource-Policy', value: 'same-origin' },
  { key: 'Permissions-Policy', value: PERMISSIONS.map((p) => `${p}=()`).join(', ') },
];

/** Cache-Control per path class, as nginx sent it. */
export const CACHE = {
  // Every other path: the pages (and the 404 page under the path that was asked for).
  pages: 'public, max-age=300',
  // Content-hashed CSS and fonts.
  hashed: 'public, max-age=31536000, immutable',
  files: 'public, max-age=86400',
  // The old German URLs' 301s (web D18) and the /preview paths' (web D38): an hour, not forever, so the
  // paths stay free.
  german: 'public, max-age=3600',
  aasa: 'public, max-age=3600',
  // /privacy shows the text in force: revalidated after every deploy.
  inForce: 'no-cache',
  // The app links (auth callbacks carry tokens, invite links a code) and /admin.
  never: 'no-store',
};

// RE2 has no lookaround. Match a string ending before, differing within, or
// continuing past any excluded literal. Paths share prefixes until they branch.
export function allExcept(...words) {
  if (words.some((word) => !/^[a-z/]+$/.test(word))) throw new Error('Invalid path literal');
  function exclude(paths) {
    const next = [...new Set(paths.filter(Boolean).map((p) => p[0]))];
    if (!next.length) return `${ANY}+`;
    const alternatives = paths.includes('') ? [] : [''];
    alternatives.push(`[^${next.join('')}]${ANY}*`);
    for (const c of next) {
      const tails = paths.filter((p) => p.startsWith(c)).map((p) => p.slice(1));
      alternatives.push(c + exclude(tails));
    }
    return `(?:${alternatives.join('|')})`;
  }
  return exclude(words);
}

// D463: exact matches only. No path supplied by a visitor is interpolated into an external URL.
export const marketingPaths = [
  '/',
  '/about',
  '/beta',
  '/faq',
  '/science',
  '/de',
  '/de/about',
  '/de/beta',
  '/de/faq',
  '/de/science',
];

export const WAITLIST_RULE = '^/(?:beta|de/beta)$';
export const marketingRule = (waitlist) =>
  `^/${waitlist ? allExcept('admin', 'beta', 'de/beta') : allExcept('admin')}$`;

/** A RE2 pattern of this file as a JavaScript RegExp (RE2's (?P<name>…) is JavaScript's (?<name>…)). */
export function jsRegExp(pattern) {
  return new RegExp(pattern.replaceAll('(?P<', '(?<'));
}

const header = (key, value) => ({ key, value });
const cache = (regex, value) => ({ regex, headers: [header('Cache-Control', value)] });

/**
 * firebase.json. `hashes`: the marketing pages' inline-script hashes (none since web D20, so their
 * policy is script-src 'none'); `adminHashes`: the admin page's one; `config`: config/admin.json
 * (the admin policy's connect-src).
 */
export function firebaseJson({ hashes, adminHashes, config, served = germanServed, waitlist = false }) {
  // A native cross-origin POST under no-referrer sends Origin: null. Give
  // only these two documents strict-origin so the API can reject null origins.
  const referrer = SHARED_HEADERS.filter((h) => waitlist && h.key === 'Referrer-Policy');
  const shared = SHARED_HEADERS.filter((h) => !referrer.includes(h));
  const ENGLISH_ONLY = englishOnlyPattern(served);
  return {
    hosting: {
      public: 'out',
      cleanUrls: true,
      // Only precompressed copies: the build makes none (Hosting compresses on its own, web D19),
      // and a stray *.gz is never uploaded. Never "**/.*", firebase init's default: it would drop
      // .well-known/ and the AASA with it. science/docs/: the guide's export, which ships only to
      // the ryftlab-docs site (docs.ryftlab.de, web D32), never to ryftlab.de.
      ignore: ['**/*.gz', 'science/docs/**'],
      // Before any file is looked up. 1: #156's trailing slash, the only one (trailingSlash is
      // unset, so Hosting redirects no other). 2, 3: the Direction preview's paths (web D33, D38),
      // which the switch moved to the final ones: bare /preview as an exact rule, so it never
      // depends on how Hosting fills a capture that did not match, and /preview/<path> (so
      // /preview/de is /de and /preview/de/beta is /de/beta). Send marketing pages to Framer
      // before falling back to English for unpublished German documents.
      redirects: [
        { regex: `^/(?P<p>${SAFE})/$`, destination: '/:p', type: 301 },
        { source: '/preview', destination: '/', type: 301 },
        { regex: `^/preview/(?P<p>${SAFE})$`, destination: '/:p', type: 301 },
        ...marketingPaths.map((source) => ({
          source,
          destination: `https://www.ryftlab.de${source}`,
          type: 301,
        })),
        { regex: `^/de/(?P<p>${ENGLISH_ONLY})$`, destination: '/:p', type: 301 },
      ],
      rewrites: [
        { regex: `^/(${APP_LINKS.join('|')})(/.*)?$`, destination: '/open.html' },
        // D393 / web D28: the bilingual hydration sticker fallback.
        { regex: '^/h(/.*)?$', destination: '/sticker.html' },
      ],
      headers: [
        { regex: `^/${ANY}*$`, headers: shared.map((h) => ({ ...h })) },
        {
          regex: marketingRule(waitlist),
          headers: [header('Content-Security-Policy', policy(hashes)), ...referrer],
        },
        ...(waitlist
          ? [
              {
                regex: WAITLIST_RULE,
                headers: [
                  header('Content-Security-Policy', policy([], true)),
                  header('Referrer-Policy', 'strict-origin'),
                ],
              },
            ]
          : []),
        cache(`^/${ANY}*$`, CACHE.pages),
        cache(`^/_next/static/${ANY}*$`, CACHE.hashed),
        // After /_next/static/ and before /de and the app links, as nginx's locations ranked them.
        cache(`^/${ANY}*\\.(?:${DAY_EXTENSIONS.join('|')})$`, CACHE.files),
        // German aliases and former preview paths.
        cache(`^/de/${ENGLISH_ONLY}$`, CACHE.german),
        cache(`^/preview(?:/${SAFE})?$`, CACHE.german),
        cache(`^/(?:${APP_LINKS.join('|')})(?:/${ANY}*)?$`, CACHE.never),
        cache('^/h(/.*)?$', CACHE.never),
        cache('^/sticker(?:\\.html)?$', CACHE.never),
        cache('^/privacy$', CACHE.inForce),
        {
          regex: '^/\\.well-known/apple-app-site-association$',
          headers: [header('Content-Type', 'application/json'), header('Cache-Control', CACHE.aasa)],
        },
        // The operator's page (web D15): its own policy, never cached, never indexed. Last, so
        // its Cache-Control is the one that wins.
        {
          regex: '^/admin$',
          headers: [
            header('Content-Security-Policy', adminPolicy(adminHashes, config)),
            ...referrer,
            header('Cache-Control', CACHE.never),
            header('X-Robots-Tag', 'noindex, nofollow'),
          ],
        },
      ],
    },
    emulators: {
      // localhost: what Playwright, linkinator and Lighthouse ask for (http://localhost:8080).
      hosting: { host: 'localhost', port: 8080 },
      ui: { enabled: false },
    },
  };
}
