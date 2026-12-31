import { readdirSync } from 'node:fs';
import { expect, test } from '@playwright/test';
import { sitePath } from '../scripts/check-hosting.mjs';
import { frontOf, isBuilt } from '../scripts/lib/german-paths.mjs';
import { germanDraftAliases, germanServed } from '../scripts/lib/hosting.mjs';

// The Direction switch (web D33 step 10, D38): every row of the path table, as Hosting serves it. The
// Direction pages at the paths the app and the old site used; the /preview paths as 301s; the app links
// and the sticker as the Direction fallback pages; the AASA unchanged; an unknown path as the Direction 404.
// Requests carry no browser: the status, the Location and the headers are what is asserted.
test.skip(({ browserName, isMobile }) => browserName !== 'chromium' || isMobile, 'HTTP only');

const PAGES = 'public, max-age=300';
const NO_STORE = 'no-store';
const STICKER_ID = '3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33';
// The Direction document: its root layouts set this class on <html>, each page its <main id="main">.
const direction = (lang: string) => `<html lang="${lang}" class="direction"`;

// Playwright runs from web/. A text in review is not built (D478).
const versions = (doc: 'privacy' | 'terms') =>
  readdirSync(`content/legal/en/${doc}`)
    .filter((name) => name.endsWith('.mdx') && isBuilt(frontOf(`content/legal/en/${doc}/${name}`)))
    .map((name) => name.slice(0, -4))
    .sort()
    .reverse();

const pages: [path: string, lang: 'en' | 'de', cache: string][] = [
  ['/', 'en', PAGES],
  ['/website-privacy', 'en', PAGES],
  ...['/about', '/beta', '/faq', '/science', '/open', '/support', '/impressum', '/licenses', '/terms'].map(
    (path): [string, 'en', string] => [path, 'en', PAGES],
  ),
  // /privacy shows the text in force: revalidated; the app-link fallbacks are never stored.
  ['/privacy', 'en', 'no-cache'],
  ['/sticker', 'en', NO_STORE],
  ...versions('privacy').map((v): [string, 'en', string] => [`/privacy/${v}`, 'en', PAGES]),
  ...versions('terms').map((v): [string, 'en', string] => [`/terms/${v}`, 'en', PAGES]),
  // The German home ('' = /de), /beta and every permalink.
  ...germanServed.map((path): [string, 'de', string] => [`/de${path}`, 'de', PAGES]),
];

for (const [path, lang, cache] of pages) {
  test(`${path} is a 200 Direction page (${lang})`, async ({ request }) => {
    const res = await request.get(path, { maxRedirects: 0 });
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toContain('text/html');
    expect(res.headers()['cache-control']).toBe(cache);
    expect(res.headers()['content-security-policy']).toContain("script-src 'none';");
    const html = await res.text();
    expect(html).toContain(direction(lang));
    expect(html).toMatch(/<main\b[^>]*\bid="main"/);
    expect(html).not.toMatch(/<script\b/i);
  });
}

const redirects: [from: string, to: string][] = [
  ['/preview', '/'],
  ['/preview/beta', '/beta'],
  ['/preview/faq', '/faq'],
  ['/preview/science', '/science'],
  ['/preview/support', '/support'],
  ['/preview/privacy', '/privacy'],
  ['/preview/privacy/' + versions('privacy')[0], '/privacy/' + versions('privacy')[0]],
  ['/preview/parts', '/parts'],
  ['/preview/de', '/de'],
  ['/preview/about', '/about'],
  ['/preview/de/about', '/de/about'],
  ['/preview/de/beta', '/de/beta'],
  // Bare /de is a page now (its former 301 to / is gone); /de/<other> stays a 301 to English.
  ['/de/', '/de'],
  ['/de/science', '/science'],
  ['/de/licenses', '/licenses'],
  ['/privacy/', '/privacy'],
  // The alias of a German text that is still a draft (web D27).
  ...germanDraftAliases.map((alias): [string, string] => [`/de${alias}`, alias]),
];

for (const [from, to] of redirects) {
  test(`${from} is a 301 to ${to}, which is a page`, async ({ request, baseURL }) => {
    const res = await request.get(from, { maxRedirects: 0 });
    expect(res.status()).toBe(301);
    expect(sitePath(baseURL!, res.headers()['location'])).toBe(to);
    const followed = await request.get(from);
    expect(followed.status()).toBe(200);
    expect(new URL(followed.url()).pathname).toBe(to);
  });
}

test('the AASA is unchanged: 200, JSON, no redirect', async ({ request }) => {
  const res = await request.get('/.well-known/apple-app-site-association', { maxRedirects: 0 });
  expect(res.status()).toBe(200);
  expect(res.headers()['location']).toBeUndefined();
  expect(res.headers()['content-type']).toMatch(/^application\/json(?:; ?charset=utf-8)?$/i);
  expect((await res.json()).applinks).toBeDefined();
});

for (const path of [
  '/day/x',
  '/day/2026-10-19',
  '/sleep/plan',
  '/insights/behaviors',
  '/journal/2026-10-19',
  '/train/history',
  '/auth/callback',
  '/invite/RYFT7Q2K',
]) {
  test(`${path} is the Direction open page, never stored`, async ({ request }) => {
    const res = await request.get(path, { maxRedirects: 0 });
    expect(res.status()).toBe(200);
    expect(res.headers()['cache-control']).toBe(NO_STORE);
    const html = await res.text();
    expect(html).toContain(direction('en'));
    expect(html).toContain('Open this in RYFT');
    expect(html).toMatch(/<meta name="robots" content="noindex, nofollow"/);
  });
}

test('/h/<id> is the Direction sticker page, never stored, English and German', async ({ request }) => {
  const res = await request.get(`/h/${STICKER_ID}`, { maxRedirects: 0 });
  expect(res.status()).toBe(200);
  expect(res.headers()['cache-control']).toBe(NO_STORE);
  const html = await res.text();
  expect(html).toContain(direction('en'));
  expect(html).toContain('Hydration stickers are not part of this beta');
  expect(html).toContain('Trink-Sticker sind nicht Teil dieser Beta');
  expect(html).toContain('<meta name="referrer" content="no-referrer"');
  expect(html).not.toContain(STICKER_ID);
});

for (const path of ['/no-such-page', '/privacy/1999-01-01', '/previews']) {
  test(`${path} is a 404 with the Direction 404 page`, async ({ request }) => {
    const res = await request.get(path, { maxRedirects: 0 });
    expect(res.status()).toBe(404);
    const html = await res.text();
    expect(html).toContain(direction('en'));
    expect(html).toContain('Page not found');
    expect(html).toContain('dp-message-card');
    expect(html).toMatch(/<meta name="robots" content="noindex, follow"/);
  });
}

test('/admin and /styleguide are unchanged: the console, and the kept dev page', async ({ request }) => {
  const admin = await request.get('/admin', { maxRedirects: 0 });
  expect(admin.status()).toBe(200);
  expect(await admin.text()).toContain('data-ryft="admin"');
  const guide = await request.get('/styleguide', { maxRedirects: 0 });
  expect(guide.status()).toBe(200);
  expect(await guide.text()).toMatch(/<meta name="robots" content="noindex/);
});
