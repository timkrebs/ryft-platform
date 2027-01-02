import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';
import { frontOf } from '../scripts/lib/german-paths.mjs';

const germanSupport = frontOf('content/legal/de/support.mdx');
const PAGES = [
  { path: '/preview/privacy/2026-12-08', locale: 'en' as const },
  ...['privacy', 'terms', 'impressum', 'support', 'website-privacy', 'licenses'].map((doc) => ({
    path: `/preview/${doc}`,
    locale: 'en' as const,
  })),
  { path: '/preview/de/privacy/2026-12-17', locale: 'de' as const },
  { path: '/preview/de/website-privacy/2026-12-23', locale: 'de' as const },
  { path: `/preview/de/support/${germanSupport.version}`, locale: 'de' as const },
];
const VIEWPORTS = [
  { width: 390, height: 844 },
  { width: 768, height: 1024 },
  { width: 1024, height: 768 },
  { width: 1440, height: 900 },
];

test.skip(({ browserName, isMobile }) => browserName !== 'chromium' || isMobile, 'uses desktop Chromium');
test.use({ reducedMotion: 'reduce' });

async function expectStill(page: Page) {
  const hiddenOrMoving = await page
    .locator('.dd-page :is(.dx-page-header > *, .dd-rise, .dd-rise .dx-tile, .dd-topic, [data-legal-text])')
    .evaluateAll((nodes) =>
      nodes.flatMap((node) => {
        const styles = [getComputedStyle(node)];
        if (node.matches('.dd-topic')) styles.push(getComputedStyle(node, '::before'));
        return node.getBoundingClientRect().height === 0 ||
          styles.some(
            (css) =>
              css.opacity !== '1' ||
              css.transform !== 'none' ||
              css.visibility !== 'visible' ||
              css.animationName !== 'none',
          )
          ? [node.className]
          : [];
      }),
    );
  expect(hiddenOrMoving).toEqual([]);
}

async function expectNoOverflow(page: Page) {
  expect(
    await page.evaluate(
      () => Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) - innerWidth,
    ),
  ).toBeLessThanOrEqual(0);
}

for (const { path, locale } of PAGES) {
  for (const viewport of VIEWPORTS) {
    test.describe(`${path} at ${viewport.width}`, () => {
      test.use({ viewport });

      test('serves an accessible static layout', async ({ page, context, baseURL }, info) => {
        const foreign: string[] = [];
        const origin = new URL(baseURL!).origin;
        page.on('request', (request) => {
          if (new URL(request.url()).origin !== origin) foreign.push(request.url());
        });
        const response = await page.goto(path);
        expect(response?.status()).toBe(200);
        const headers = response!.headers();
        expect(headers['content-security-policy']).toContain("script-src 'none';");
        expect(headers['content-security-policy']).toContain("connect-src 'none';");
        expect(headers['content-security-policy']).not.toContain('unsafe-inline');
        expect(headers['set-cookie']).toBeUndefined();
        await expect(page.locator('html')).toHaveAttribute('lang', locale);
        // Drafts and superseded versions stay out of search.
        const robots = page.locator('meta[name="robots"]');
        if (await page.locator('.dd-draft, .dd-archived').count())
          await expect(robots).toHaveAttribute('content', /noindex/);
        else await expect(robots).toHaveCount(0);
        await expect(page.locator('script, form')).toHaveCount(0);

        await page.keyboard.press('Tab');
        const skip = page.getByRole('link', {
          name: locale === 'de' ? 'Zum Inhalt springen' : 'Skip to content',
        });
        await expect(skip).toBeFocused();
        await expect(skip).toBeInViewport();
        await page.keyboard.press('Enter');
        await expect(page.locator('main')).toBeFocused();
        await expectStill(page);
        await expectNoOverflow(page);

        const columns = viewport.width >= 1024 ? 2 : 1;
        expect(
          await page
            .locator('.dd-layout')
            .evaluate((node) => getComputedStyle(node).gridTemplateColumns.split(' ').length),
        ).toBe(columns);

        const axe = new AxeBuilder({ page }).withTags([
          'wcag2a',
          'wcag2aa',
          'wcag21a',
          'wcag21aa',
          'wcag22aa',
        ]);
        expect((await axe.analyze()).violations).toEqual([]);
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.screenshot({
          path: info.outputPath(
            `documents-${path.replace(/^\/preview\//, '').replace(/\//g, '-')}-${viewport.width}.png`,
          ),
          fullPage: true,
        });

        for (const control of await page
          .locator('.dd-page .dx-button:visible, .dd-page summary:visible')
          .all()) {
          const target = await control.boundingBox();
          expect(target?.height).toBeGreaterThanOrEqual(44);
          expect(target?.width).toBeGreaterThanOrEqual(44);
        }
        for (const details of ['.dx-toc-row:visible', '.dd-licence']) {
          const disclosure = page.locator(details).first();
          if (!(await disclosure.count())) continue;
          const summary = disclosure.locator('summary');
          await summary.focus();
          await expect(summary).toHaveCSS('outline-style', 'solid');
          await page.keyboard.press('Enter');
          await expect(disclosure).toHaveAttribute('open', '');
          await expectNoOverflow(page);
        }
        expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
        expect(await context.cookies()).toEqual([]);
        expect(foreign).toEqual([]);
      });
    });
  }

  test(`${path} shows its content at rest without scroll timelines`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    let rewrites = 0;
    await page.route('**/*.css', async (route) => {
      const response = await route.fetch();
      const body = (await response.text()).replace(
        /@supports\s*\(\s*animation-timeline\s*:\s*view\(\)\s*\)(?:\s*and\s*\((?:[^()]|\([^()]*\))*\))*/gi,
        () => {
          rewrites += 1;
          return '@supports (not-a-real-property: 1)';
        },
      );
      await route.fulfill({ response, body });
    });
    expect((await page.goto(path))?.status()).toBe(200);
    expect(rewrites).toBeGreaterThan(0);
    await expectStill(page);
  });

  test(`${path} links to available same-origin pages`, async ({ page, baseURL }) => {
    expect((await page.goto(path))?.status()).toBe(200);
    const origin = new URL(baseURL!).origin;
    const hrefs = await page
      .locator('a[href]')
      .evaluateAll((nodes) => nodes.map((node) => node.getAttribute('href')!));
    const links = new Set(
      hrefs
        .filter((href) => !href.startsWith('#'))
        .map((href) => new URL(href, new URL(path, origin)))
        .filter((url) => url.origin === origin)
        .map((url) => url.pathname + url.search),
    );
    for (const link of links) expect((await page.request.get(link)).status(), link).toBe(200);
  });
}

test('the document title is visible immediately even with motion enabled', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/privacy');
  const title = page.locator('.dd-page h1');
  expect(await title.evaluate((node) => getComputedStyle(node).animationName)).toBe('none');
});
