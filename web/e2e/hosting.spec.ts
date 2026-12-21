import { readFileSync } from 'node:fs';
import { expect, test } from '@playwright/test';
import { germanDraftAliases, germanServed } from '../scripts/lib/hosting.mjs';
import { WAITLIST_OPEN } from '../src/lib/site';
import { cspKind, fetchRaw, sitePath, values } from '../scripts/check-hosting.mjs';

// What Firebase Hosting's docs leave open, settled against the emulator (web D19, design §8):
// (a) one CSP per response, the admin one on /admin only; (b) a headers rule sets the AASA's
// Content-Type; (c) the old German URLs, and what their redirects carry; (d) "//", "/\" and %5C
// never become a Location; (e) query strings on the redirects; (f) one Cache-Control per response.
// Requests go through check-hosting.mjs's fetchRaw: the path exactly as written (a URL parser turns
// "//evil.example/" into another host) and every header as sent, a duplicate counted twice. Each
// test logs what it saw ("observed: …", also an annotation in the report); D19 keeps the results.
// The rules themselves are pinned in tests/hosting.test.ts.

// No browser involved: the desktop project is enough.
test.skip(({ isMobile }) => isMobile, 'HTTP only');

const PAGES = 'public, max-age=300';
const HOUR = 'public, max-age=3600';
const NO_STORE = 'no-store';

type Raw = Awaited<ReturnType<typeof fetchRaw>>;

function observed(text: string) {
  console.log(`observed: ${text}`);
  test.info().annotations.push({ type: 'observed', description: text });
}

const isRedirect = (res: Raw) => res.status >= 300 && res.status < 400;
const origin = (baseURL: string | undefined) => (baseURL ?? 'http://localhost:8080').replace(/\/$/, '');
const shown = (list: string[]) => list.join(' | ') || 'none';

// The path classes of firebase.json: path → its Cache-Control.
const CLASSES: [string, string][] = [
  ['/', PAGES],
  ['/beta', PAGES],
  ['/h', NO_STORE],
  ['/h/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33', NO_STORE],
  ['/sticker', NO_STORE],
  ['/privacy', 'no-cache'],
  ['/privacy/2026-10-26', PAGES],
  ['/admin', NO_STORE],
  // These two pin the emulator (the marketing headers or none); live Hosting gives the admin
  // redirects /admin's headers (web D21).
  ['/admin/', PAGES],
  ['/admin.html', PAGES],
  ['/administrator', PAGES],
  ['/adm', PAGES],
  ['/_next/static/x.css', 'public, max-age=31536000, immutable'],
  ['/llms.txt', 'public, max-age=86400'],
  ['/icon-192.png', 'public, max-age=86400'],
  ['/.well-known/apple-app-site-association', HOUR],
  ['/invite/abc', NO_STORE],
  // The German home is a page; the /preview paths and the other /de paths are 301s (web D38).
  ['/de', PAGES],
  ['/de/science', HOUR],
  ['/preview', HOUR],
  ['/preview/privacy', HOUR],
  ['/preview/de/beta', HOUR],
  ...germanServed.map((path): [string, string] => [`/de${path}`, PAGES]),
  // The alias of a German draft is a 301 like any other /de path (web D27, #312 r1).
  ...germanDraftAliases.map((alias): [string, string] => [`/de${alias}`, HOUR]),
  // A 404 has the headers of the path it was asked for (nginx sent 404.html's no-cache).
  ['/x', PAGES],
];

test('(a) and (f): one CSP and one Cache-Control per response', async ({ baseURL }) => {
  const base = origin(baseURL);
  for (const [path, cache] of CLASSES) {
    const res = await fetchRaw(base, path);
    const csp = values(res, 'content-security-policy');
    const cc = values(res, 'cache-control');
    const form = WAITLIST_OPEN && (path === '/beta' || path === '/de/beta');
    const want = path === '/admin' ? 'admin' : form ? 'waitlist' : 'marketing';
    if (!isRedirect(res)) {
      expect.soft(values(res, 'referrer-policy'), path).toEqual([form ? 'strict-origin' : 'no-referrer']);
    }
    const kinds = shown(csp.map((c) => cspKind(c)));
    observed(`${path} → ${res.status}: CSP ${kinds}; Cache-Control ${shown(cc)}`);
    // On a redirect the headers may be missing ((c) records it), never doubled.
    const least = isRedirect(res) ? 0 : 1;
    expect.soft(csp.length, `${path}: CSP headers`).toBeGreaterThanOrEqual(least);
    expect.soft(csp.length, `${path}: CSP headers`).toBeLessThanOrEqual(1);
    expect.soft(cc.length, `${path}: Cache-Control headers`).toBeGreaterThanOrEqual(least);
    expect.soft(cc.length, `${path}: Cache-Control headers`).toBeLessThanOrEqual(1);
    if (csp.length) expect.soft(cspKind(csp[0]), `${path}: the policy`).toBe(want);
    if (cc.length) expect.soft(cc[0], `${path}: Cache-Control`).toBe(cache);
  }
  // Percent-encoded: nginx decoded the path before matching; Hosting may match it as sent.
  const encoded = await fetchRaw(base, '/%61dmin');
  const csp = values(encoded, 'content-security-policy');
  observed(`/%61dmin → ${encoded.status}: CSP ${shown(csp.map((c) => cspKind(c)))}`);
  expect.soft(csp, '/%61dmin: CSP headers').toHaveLength(1);
});

test('the public guide is served directly as UTF-8 text', async ({ baseURL }) => {
  const res = await fetchRaw(origin(baseURL), '/llms.txt');
  expect(res.status).toBe(200);
  expect(values(res, 'content-type')[0]).toMatch(/^text\/plain(?:; ?charset=utf-8)?$/i);
  expect(values(res, 'x-robots-tag')).toEqual([]);
  expect(res.body.equals(readFileSync('public/llms.txt'))).toBe(true);
});

// Browsers ask for /favicon.ico without a link (Safari keeps an old icon while it 404s), and the tab links the SVG.
test('the tab icons: /favicon.ico and /favicon.svg are served as images for a day', async ({ baseURL }) => {
  for (const [path, type] of [
    ['/favicon.ico', /^image\/(?:x-icon|vnd\.microsoft\.icon)$/],
    ['/favicon.svg', /^image\/svg\+xml(?:; ?charset=utf-8)?$/i],
  ] as const) {
    const res = await fetchRaw(origin(baseURL), path);
    observed(`${path} → ${res.status}, Content-Type ${shown(values(res, 'content-type'))}`);
    expect.soft(res.status, path).toBe(200);
    expect.soft(values(res, 'content-type')[0], path).toMatch(type);
    expect.soft(values(res, 'cache-control'), path).toEqual(['public, max-age=86400']);
    expect.soft(res.body.equals(readFileSync(`public${path}`)), path).toBe(true);
  }
});

test('(b) the AASA: 200, no redirect, application/json from a headers rule', async ({ baseURL }) => {
  const res = await fetchRaw(origin(baseURL), '/.well-known/apple-app-site-association');
  const type = values(res, 'content-type');
  observed(`AASA → ${res.status}, Content-Type ${shown(type)}`);
  expect.soft(res.status).toBe(200);
  expect.soft(values(res, 'location')).toEqual([]);
  // The file has no extension, so no type of its own: the type is the rule's.
  expect.soft(type).toHaveLength(1);
  expect.soft(type[0]).toMatch(/^application\/json(?:; ?charset=utf-8)?$/i);
  expect.soft(res.body.equals(readFileSync('public/.well-known/apple-app-site-association'))).toBe(true);
});

test('(c) /preview → /, /preview/de → /de, /de/ → /de, /de/science → /science', async ({ baseURL }) => {
  const base = origin(baseURL);
  for (const [from, to] of [
    ['/preview', '/'],
    ['/preview/privacy', '/privacy'],
    ['/preview/de', '/de'],
    ['/preview/about', '/about'],
    ['/preview/de/about', '/de/about'],
    ['/preview/de/beta', '/de/beta'],
    ['/de/', '/de'],
    ['/de/privacy/', '/de/privacy'],
    ['/de/science', '/science'],
    ['/de/privacy/2026-10-20', '/privacy/2026-10-20'],
    ...germanDraftAliases.map((alias): [string, string] => [`/de${alias}`, alias]),
  ]) {
    const res = await fetchRaw(base, from);
    const location = values(res, 'location');
    const cache = shown(values(res, 'cache-control'));
    observed(`${from} → ${res.status} ${shown(location)}; Cache-Control ${cache}`);
    expect.soft(res.status, from).toBe(301);
    expect.soft(location, from).toHaveLength(1);
    expect.soft(sitePath(base, location[0]), from).toBe(to);
  }
});

test('(d) /privacy/ → /privacy; //, /\\ and %5C never become a Location', async ({ baseURL }) => {
  const base = origin(baseURL);
  const slash = await fetchRaw(base, '/privacy/');
  expect.soft(slash.status, '/privacy/').toBe(301);
  expect.soft(sitePath(base, values(slash, 'location')[0]), '/privacy/').toBe('/privacy');
  // path → the Locations allowed instead of a 404: what the trailing-slash or /de rule makes of the
  // path as sent, or with "//" merged into "/" (if the emulator merges before the rules run).
  const CASES: [string, string[]][] = [
    // These two pin the emulator; live, Google's front end answers them first, with a 307 (web D21).
    ['/x//', ['/x/', '/x']],
    ['//evil.example/', ['/evil.example']],
    ['/de//evil.example', ['/evil.example']],
    ['/%2F%2Fevil.example/', ['/evil.example']],
    ['/%5Cevil.example/', []],
    ['/de/%5Cevil.example', []],
    ['/a/%5Cevil.example/', []],
  ];
  for (const [path, allowed] of CASES) {
    const res = await fetchRaw(base, path);
    const location = values(res, 'location');
    observed(`${path} → ${res.status} ${shown(location)}`);
    for (const l of location) {
      expect.soft(sitePath(base, l), `${path}: Location ${l} leaves the site`).not.toBeNull();
    }
    if (res.status === 404) {
      expect.soft(location, path).toEqual([]);
      expect.soft(res.body.toString('utf8'), path).toContain('Page not found');
    } else {
      expect.soft(res.status, `${path}: a 404 or a redirect on the site`).toBe(301);
      expect.soft(allowed, `${path}: Location`).toContain(sitePath(base, location[0]));
    }
  }
});

test('(e) query strings on the redirects', async ({ baseURL }) => {
  const base = origin(baseURL);
  for (const [from, to] of [
    ['/preview?x=1', '/'],
    ['/de/science?x=1&y=2', '/science'],
    ['/de/?x=1', '/de'],
    ['/privacy/?x=1', '/privacy'],
    ['/admin.html?x=1', '/admin'],
  ]) {
    const res = await fetchRaw(base, from);
    const location = sitePath(base, values(res, 'location')[0]);
    const query = from.slice(from.indexOf('?'));
    const kept = location === `${to}${query}` ? 'kept' : location === to ? 'dropped' : 'changed';
    observed(`${from} → ${res.status} ${location}: the query ${kept}`);
    expect.soft(res.status, from).toBe(301);
    expect.soft([to, `${to}${query}`], from).toContain(location);
  }
});

// Replay the emulator response under a synthetic HTTPS origin. Intercept
// every request before navigating, including the native cross-origin POST.
for (const [path, locale] of [
  ['/beta', 'en'],
  ['/de/beta', 'de'],
]) {
  test(`${path} can POST under the served policy without disclosing the path`, async ({ page, baseURL }) => {
    test.skip(!WAITLIST_OPEN, 'only a collecting export has a form');
    const res = await fetchRaw(origin(baseURL), path);
    const site = 'https://site.example.test';
    const action = 'https://api.ryftlab.de/waitlist/subscribe';
    await page.route('**/*', (route) => {
      const request = route.request();
      if (request.url() === site + path + '?preview=1') {
        return route.fulfill({
          body: res.body,
          contentType: 'text/html',
          headers: {
            'Content-Security-Policy': values(res, 'content-security-policy')[0],
            'Referrer-Policy': values(res, 'referrer-policy')[0],
          },
        });
      }
      if (request.url() === action) return route.fulfill({ status: 204 });
      return route.abort();
    });
    await page.goto(site + path + '?preview=1');
    await page.locator('input[type=email]').fill('preview@example.invalid');
    const [post] = await Promise.all([
      page.waitForRequest(action),
      page.locator('button[type=submit]').click(),
    ]);
    expect(post.method()).toBe('POST');
    expect(post.headers().origin).toBe(site);
    expect(post.headers().referer).toBe(site + '/');
    expect(Object.fromEntries(new URLSearchParams(post.postData() ?? ''))).toEqual({
      email: 'preview@example.invalid',
      locale,
      notice: 'wl-2026-12-21',
      website: '',
    });
  });
}
