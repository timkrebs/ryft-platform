import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import matter from 'gray-matter';
import { sitePath } from '../scripts/check-hosting.mjs';
import { germanDraftAliases, germanPublished, germanServed } from '../scripts/lib/hosting.mjs';

// The URLs the app links to, the AASA, and how Firebase Hosting answers around them (its emulator:
// npm run e2e:hosting, web D19). What Hosting's docs leave open (header merging, headers on
// redirects, query strings, "//") is settled in e2e/hosting.spec.ts. A Location is compared as a
// path of the site: relative, or absolute on this origin.
test.describe('routes the app depends on', () => {
  test('the science reference keeps its anchors and the guide has its own host', async ({
    page,
    request,
  }) => {
    expect((await request.get('/science', { maxRedirects: 0 })).status()).toBe(200);
    await page.goto('/science#sources');
    await expect(page.locator('#sources')).toBeVisible();
    expect((await request.get('/science/docs/overview', { maxRedirects: 0 })).status()).toBe(404);
  });

  for (const path of ['/privacy', '/terms', '/support', '/impressum', '/website-privacy']) {
    test(`${path} is 200`, async ({ request }) => {
      const res = await request.get(path, { maxRedirects: 0 });
      expect(res.status()).toBe(200);
      expect(res.headers()['content-type']).toContain('text/html');
    });
  }

  // Served: /beta, every permalink, the aliases of published texts (web D27, #312 r1). The English
  // page of a German path: the same path, but the alias for a single document's permalink.
  // A privacy version whose English text is still a draft is linked from nowhere: its German
  // translation's language switch goes to the policy in force, /privacy (web D29).
  const englishPrivacyDraft = (path: string) => {
    const match = /^\/privacy\/(\d{4}-\d{2}-\d{2})$/.exec(path);
    if (!match) return false;
    const file = join(process.cwd(), 'content', 'legal', 'en', 'privacy', `${match[1]}.mdx`);
    return !existsSync(file) || matter(readFileSync(file, 'utf8')).data.status !== 'published';
  };
  const english = (path: string) => {
    if (path === '') return '/'; // the German home's English page (web D38)
    if (englishPrivacyDraft(path)) return '/privacy';
    return /^\/(?:privacy|terms)\//.test(path) ? path : `/${path.split('/')[1]}`;
  };
  for (const path of germanServed) {
    test(`/de${path} is a German page with a language link`, async ({ page }) => {
      const res = await page.goto(`/de${path}`);
      expect(res?.status()).toBe(200);
      expect(res?.headers()['cache-control']).toBe('public, max-age=300');
      expect(res?.headers()['content-security-policy']).toContain("script-src 'none';");
      await expect(page.locator('html')).toHaveAttribute('lang', 'de');
      // Every German page links to its English page, a draft included (the navigation's EN link).
      const menu = page.locator('.dx-menu-toggle:visible');
      if (await menu.count()) await menu.click();
      const other = page.getByRole('link', { name: 'EN – English', exact: true });
      await expect(other).toHaveAttribute('href', english(path));
      await expect(other).toHaveAttribute('hreflang', 'en');
      await expect(other).toHaveAttribute('lang', 'en');
      await other.click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      if (await menu.count()) await menu.click();
      // The way back exists only for a published German page; a draft is not linked.
      const german = page.getByRole('link', { name: 'DE – Deutsch', exact: true });
      // The English home `/` pairs with the German home ('' below /de).
      const back = english(path) === '/' ? '' : english(path);
      if (germanPublished.includes(back)) {
        await expect(german).toHaveAttribute('href', `/de${back}`);
        await expect(german).toHaveAttribute('hreflang', 'de');
        await expect(german).toHaveAttribute('lang', 'de');
      } else {
        await expect(german).toHaveCount(0);
      }
    });
  }
  // A draft's permalink is the only way to it: noindex, and its alias is a 301 to English.
  for (const path of germanServed.filter((p) => /^\/[^/]+\/[^/]+$/.test(p) && !germanPublished.includes(p))) {
    test(`/de${path} is a draft: noindex, no consent note`, async ({ page }) => {
      await page.goto(`/de${path}`);
      await expect(page.locator('.dd-draft')).toContainText('Entwurf – noch nicht in Kraft');
      await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/);
      await expect(page.locator('link[rel="alternate"]')).toHaveCount(0);
      await expect(page.getByText('die App bittet dich um deine Einwilligung in diese Version')).toHaveCount(
        0,
      );
    });
  }
  test('the old German URLs redirect to the English page', async ({ request, baseURL }) => {
    for (const [from, to] of [
      ['/de/science', '/science'],
      ['/de/licenses', '/licenses'],
      ['/de/privacy/2026-10-20', '/privacy/2026-10-20'],
      ['/de/terms/2026-10-20', '/terms/2026-10-20'],
      // The trailing slash goes first (to /de…), then the language: two hops.
      ['/de/', '/de'],
      ['/de/privacy/', '/de/privacy'],
      // The alias of a German text that is still a draft (web D27, #312 r1).
      ...germanDraftAliases.map((alias): [string, string] => [`/de${alias}`, alias]),
    ]) {
      const res = await request.get(from, { maxRedirects: 0 });
      expect.soft(res.status(), from).toBe(301);
      expect.soft(sitePath(baseURL!, res.headers()['location']), from).toBe(to);
    }
    // Followed to the end, every old link lands on an English page; /de/ lands on the German home.
    for (const from of ['/de/science/', '/de/licenses']) {
      const res = await request.get(from);
      expect(res.status(), from).toBe(200);
      expect(new URL(res.url()).pathname, from).not.toMatch(/^\/de/);
    }
    const home = await request.get('/de/');
    expect(home.status()).toBe(200);
    expect(new URL(home.url()).pathname).toBe('/de');
  });

  // The /de rule builds Location from a capture, like the trailing-slash rule: nothing under /de/
  // may turn into "//host", "/\host" or a header with a control character.
  test('a /de/… path never redirects off the site', async ({ request, baseURL }) => {
    for (const path of [
      '/de/%5Cevil.com',
      '/de/%09/evil.com',
      '/de/%0d/evil.com',
      '/de/%0a/evil.com',
      '/de/%20x',
      '/de//evil.com',
      '/de/%2F%2Fevil.com',
      '/de/a/%5Cb',
    ]) {
      const res = await request.get(path, { maxRedirects: 0 });
      const location = res.headers()['location'];
      if (res.status() === 404) {
        expect(location, path).toBeUndefined();
        continue;
      }
      expect(res.status(), path).toBe(301);
      expect(sitePath(baseURL!, location), path).toMatch(/^\/[A-Za-z0-9]/);
    }
  });

  test('apple-app-site-association is JSON, no redirect, no extension', async ({ request }) => {
    const res = await request.get('/.well-known/apple-app-site-association', { maxRedirects: 0 });
    expect(res.status()).toBe(200);
    // Set by firebase.json's headers rule (the file has no extension); Hosting may add the charset.
    expect(res.headers()['content-type']).toMatch(/^application\/json(?:; ?charset=utf-8)?$/i);
    const body = await res.json();
    expect(body.applinks.details[0].appIDs[0]).toMatch(/\.dev\.timkrebs\.ryft$/);
  });

  for (const path of [
    '/day/2026-10-19',
    '/sleep/2026-10-19',
    '/sleep/plan',
    '/insights/behaviors',
    '/insights/hrv',
    '/journal/2026-10-19',
    '/train/sessions/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33',
    '/train/session/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33',
    '/train/exercises/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33',
    '/train/plan/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33',
    '/train/history',
    '/invite/RYFT7Q2K',
    '/auth/callback',
  ]) {
    test(`${path} shows "Open this in RYFT"`, async ({ request }) => {
      const res = await request.get(path, { maxRedirects: 0 });
      expect(res.status()).toBe(200);
      expect(await res.text()).toContain('Open this in RYFT');
      expect(res.headers()['cache-control']).toBe('no-store');
    });
  }

  test('a hydration link serves the bilingual sticker fallback', async ({ page }) => {
    const id = '3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33';
    const res = await page.goto(`/h/${id}`);
    expect(res?.status()).toBe(200);
    expect(res?.headers()['cache-control']).toBe('no-store');
    expect(res?.headers()['referrer-policy']).toBe('no-referrer');
    await expect(page.getByText('This is a RYFT hydration sticker.', { exact: false })).toBeVisible();
    await expect(page.locator('section[lang="de"]')).toContainText('Das ist ein RYFT-Trink-Sticker.');
    await expect(page.locator('nav a[hreflang="de"]')).toHaveAttribute(
      'href',
      'https://www.ryftlab.de/de/sticker',
    );
    expect(await page.locator('script').count()).toBe(0);
    expect(await page.content()).not.toContain(id);
  });

  test('an auth callback with tokens runs no script that reads them', async ({ page }) => {
    await page.goto('/auth/callback?code=abc#access_token=secret&refresh_token=secret');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Open this in RYFT');
    // No script at all (web D20), so nothing on the page can read them.
    expect(await page.locator('script').count()).toBe(0);
    expect(await page.locator('a[href*="secret"]').count()).toBe(0);
  });

  // Query strings and "//" on these redirects: e2e/hosting.spec.ts, (d) and (e).
  test('trailing slashes redirect to the canonical path', async ({ request, baseURL }) => {
    for (const [from, to] of [
      ['/privacy/', '/privacy'],
      ['/science/', '/science'],
      ['/terms/2026-10-20/', '/terms/2026-10-20'],
      ['/privacy/2026-10-26/', '/privacy/2026-10-26'],
      ['/licenses/', '/licenses'],
      ['/de/', '/de'],
      ['/de/science/', '/de/science'],
      ['/de/privacy/', '/de/privacy'],
    ]) {
      const res = await request.get(from, { maxRedirects: 0 });
      expect.soft(res.status(), from).toBe(301);
      expect.soft(sitePath(baseURL!, res.headers()['location']), from).toBe(to);
    }
  });

  // The capture must never reach Location with a backslash, space or control character: "/\evil.com"
  // is another host to a browser, and a tab or CR in the header is worse. These are 404s with the
  // site's 404 page, no redirect.
  test('a trailing-slash path with a backslash, space or control character is a 404, not a redirect', async ({
    request,
  }) => {
    for (const path of [
      '/%5Cevil.com/',
      '/%5Cevil.com',
      '/%09/evil.com/',
      '/%0d/evil.com/',
      '/%0a/evil.com/',
      '/%20/evil.com/',
      '/a/%5Cevil.com/',
      '/_next/static/',
    ]) {
      const res = await request.get(path, { maxRedirects: 0 });
      expect.soft(res.status(), path).toBe(404);
      expect.soft(res.headers()['location'], path).toBeUndefined();
      expect.soft(await res.text(), path).toContain('Page not found');
    }
  });

  test('no redirect points off the site', async ({ request, baseURL }) => {
    for (const path of ['/%2F%2Fevil.com/', '/a//', '/x//y/', '/de/']) {
      const res = await request.get(path, { maxRedirects: 0 });
      const location = res.headers()['location'];
      if (location === undefined) continue;
      expect(sitePath(baseURL!, location), path).toMatch(/^\/[A-Za-z0-9]/);
    }
  });

  test('unknown paths are 404 with the site’s 404 page', async ({ request }) => {
    for (const path of [
      '/nope',
      '/privacy/1999-01-01',
      '/privacy/website-privacy',
      '/website-privacy/2026-12-23',
    ]) {
      const res = await request.get(path);
      expect(res.status(), path).toBe(404);
      expect(await res.text(), path).toContain('Page not found');
    }
  });

  // Header rules match the request path on every status, so a 404 and a rewrite carry them too.
  test('security headers and the CSP on pages and errors', async ({ request }) => {
    for (const path of ['/', '/privacy', '/nope', '/auth/callback']) {
      const h = (await request.get(path)).headers();
      // No page but /admin runs a script (web D20).
      expect(h['content-security-policy'], path).toContain("script-src 'none';");
      expect(h['content-security-policy'], path).not.toContain('unsafe-inline');
      expect(h['strict-transport-security'], path).toContain('max-age=31536000');
      expect(h['x-content-type-options'], path).toBe('nosniff');
      expect(h['referrer-policy'], path).toBe('no-referrer');
      expect(h['x-frame-options'], path).toBe('DENY');
      expect(h['set-cookie'], path).toBeUndefined();
    }
  });

  test('hashed assets are immutable, HTML is short-lived', async ({ request, page }) => {
    await page.goto('/');
    const css = await page.locator('link[rel="stylesheet"]').first().getAttribute('href');
    expect((await request.get(css!)).headers()['cache-control']).toContain('immutable');
    expect((await request.get('/')).headers()['cache-control']).toBe('public, max-age=300');
    // The text in force is revalidated; a versioned text is fixed and may be cached.
    expect((await request.get('/privacy')).headers()['cache-control']).toBe('no-cache');
    expect((await request.get('/privacy/2026-10-20')).headers()['cache-control']).toBe('public, max-age=300');
  });
});
