import { WAITLIST_OPEN } from '../src/lib/site';
import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

const PAGES = [
  { path: '/beta', lang: 'en', skip: 'Skip to content' },
  { path: '/de/beta', lang: 'de', skip: 'Zum Inhalt springen' },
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
        await expect(page.locator('meta[name="robots"]')).toHaveCount(0);
        await expect(page.locator('script')).toHaveCount(0);
        await expect(page.locator('form')).toHaveCount(WAITLIST_OPEN ? 1 : 0);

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

  for (const width of [320, 1440]) {
    test(`${path} waitlist entry at ${width}px`, async ({ page }) => {
      test.skip(!WAITLIST_OPEN, 'Only the opt-in preview has the form');
      await page.setViewportSize({ width, height: width === 320 ? 640 : 900 });
      await page.goto(lang === 'de' ? '/de' : '/');
      const action = lang === 'de' ? 'Zur Warteliste' : 'Join waitlist';
      const target = path + '#waitlist';
      const links = page.getByRole('link', { name: action, exact: true });
      await expect(links).toHaveCount(2);
      for (const link of await links.all()) await expect(link).toHaveAttribute('href', target);
      await links.first().click();
      await expect(page).toHaveURL(target);
      const form = page.locator('#waitlist form');
      await expect(form).toBeInViewport({ ratio: 1 });
      const heading = await page.locator('h1').boundingBox();
      const nav = await page.locator('.dx-nav').boundingBox();
      expect(heading!.y).toBeGreaterThan(nav!.y + nav!.height);

      const field = form.getByLabel(lang === 'de' ? 'E-Mail-Adresse' : 'Email address');
      await expect(form.locator('input:visible')).toHaveCount(1);
      await page.keyboard.press('Tab');
      await expect(field).toBeFocused();
      await expect(field).toHaveCSS('outline-style', 'solid');
      await expect(field).toHaveCSS('font-size', '16px');
      expect(await form.evaluate((el: HTMLFormElement) => el.checkValidity())).toBe(false);
      await field.fill('preview@example.invalid');
      // Inspect native serialization locally. No network submission.
      expect(await form.evaluate((el: HTMLFormElement) => Object.fromEntries(new FormData(el)))).toEqual({
        email: 'preview@example.invalid',
        locale: lang,
        notice: 'wl-2026-12-21',
        website: '',
      });
      await page.keyboard.press('Tab');
      const submit = form.getByRole('button', {
        name: lang === 'de' ? 'Bestätigungsmail anfordern' : 'Send confirmation email',
      });
      await expect(submit).toBeFocused();
      const emailBox = (await field.boundingBox())!;
      const submitBox = (await submit.boundingBox())!;
      if (width === 320) {
        expect(submitBox.y).toBeGreaterThan(emailBox.y + emailBox.height);
        expect(submitBox.width).toBe(emailBox.width);
      } else {
        expect(submitBox.y).toBe(emailBox.y);
        expect(submitBox.x).toBeGreaterThan(emailBox.x + emailBox.width);
      }
      await page.keyboard.press('Tab');
      await expect(form.locator('summary')).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(form.locator('details a[href="/privacy"]')).toHaveCount(2);
      await expect(form.locator('details p').last()).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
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
