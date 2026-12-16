import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

const PAGES = [
  { path: '/preview/beta', lang: 'en', skip: 'Skip to content' },
  { path: '/preview/de/beta', lang: 'de', skip: 'Zum Inhalt springen' },
];
const VIEWPORTS = [
  { width: 390, height: 844, columns: 1 },
  { width: 768, height: 1024, columns: 2 },
  { width: 1024, height: 768, columns: 2 },
  { width: 1440, height: 900, columns: 4 },
];

test.skip(({ isMobile }) => isMobile, 'the specification sets each viewport width');
test.use({ reducedMotion: 'reduce' });

async function expectStill(page: Page) {
  const hiddenOrMoving = await page
    .locator(
      '.db-hero :is(.dx-pill, h1, .dx-lead, .db-actions), .db-rise, .db-rise .dx-tile, .db-panel:visible',
    )
    .evaluateAll((nodes) =>
      nodes
        .filter((node) => {
          const css = getComputedStyle(node);
          return (
            node.getBoundingClientRect().height === 0 ||
            css.opacity !== '1' ||
            css.transform !== 'none' ||
            css.visibility !== 'visible' ||
            css.animationName !== 'none' ||
            css.transitionProperty !== 'all'
          );
        })
        .map((node) => node.className),
    );
  expect(hiddenOrMoving).toEqual([]);
}

for (const { path, lang, skip } of PAGES) {
  for (const { width, height, columns } of VIEWPORTS) {
    test.describe(`${path} at ${width}`, () => {
      test.use({ viewport: { width, height } });

      test('serves an accessible static layout and switches every table with the keyboard', async ({
        page,
        context,
        baseURL,
      }, info) => {
        const foreign: string[] = [];
        page.on('request', (request) => {
          if (new URL(request.url()).origin !== new URL(baseURL!).origin) foreign.push(request.url());
        });
        const response = await page.goto(path);
        expect(response?.status()).toBe(200);
        const headers = response!.headers();
        expect(headers['content-security-policy']).toContain("script-src 'none';");
        expect(headers['content-security-policy']).toContain("connect-src 'none';");
        expect(headers['content-security-policy']).not.toContain('unsafe-inline');
        expect(headers['set-cookie']).toBeUndefined();
        await expect(page.locator('html')).toHaveAttribute('lang', lang);
        await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/);
        await expect(page.locator('script, form')).toHaveCount(0);

        await page.keyboard.press('Tab');
        const skipLink = page.getByRole('link', { name: skip });
        await expect(skipLink).toBeFocused();
        await expect(skipLink).toBeInViewport();
        await page.keyboard.press('Enter');
        await expect(page.locator('main')).toBeFocused();
        await expectStill(page);

        const steps = page.locator('.db-steps');
        if (await steps.count()) {
          expect(
            await steps.evaluate((node) => getComputedStyle(node).gridTemplateColumns.split(' ').length),
          ).toBe(columns);
        }

        const axe = new AxeBuilder({ page }).withTags([
          'wcag2a',
          'wcag2aa',
          'wcag21a',
          'wcag21aa',
          'wcag22aa',
        ]);
        expect((await axe.analyze()).violations).toEqual([]);
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.screenshot({ path: info.outputPath(`beta-${lang}-${width}.png`), fullPage: true });

        const radios = page.getByRole('radio');
        const count = await radios.count();
        expect(count).toBeGreaterThan(1);
        for (
          let tab = 0;
          tab < 20 && !(await radios.first().evaluate((radio) => radio === document.activeElement));
          tab++
        ) {
          await page.keyboard.press('Tab');
        }
        for (let index = 0; index < count; index++) {
          const radio = radios.nth(index);
          const id = await radio.getAttribute('id');
          const label = page.locator(`label[for="${id}"]`);
          const panelId = await radio.getAttribute('aria-controls');
          await expect(radio).toBeChecked();
          await expect(radio).toBeFocused();
          const target = await label.boundingBox();
          expect(target?.height).toBeGreaterThanOrEqual(44);
          expect(target?.width).toBeGreaterThanOrEqual(44);
          await expect(label).toHaveCSS('outline-style', 'solid');
          await expect(label).toHaveCSS('outline-width', '3px');
          await expect(page.locator(`#${panelId} table`)).toBeVisible();
          await expect(page.locator('.db-panel:visible')).toHaveCount(1);
          await expectStill(page);
          expect(
            await page.evaluate(
              () => Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) - innerWidth,
            ),
          ).toBeLessThanOrEqual(0);
          await page.keyboard.press('ArrowRight');
        }
        await expect(radios.first()).toBeChecked();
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
    await page.goto(path);
    expect(rewrites).toBeGreaterThan(0);
    await expectStill(page);
    await expect(page.getByRole('table')).toHaveCount(1);
  });

  test(`${path} shows every source with CSS disabled`, async ({ page }) => {
    await page.route('**/*.css', (route) => route.abort());
    await page.goto(path);
    const tables = page.getByRole('table');
    const count = await page.getByRole('radio').count();
    expect(count).toBeGreaterThan(1);
    await expect(tables).toHaveCount(count);
    for (const table of await tables.all()) await expect(table).toBeVisible();
  });
}
