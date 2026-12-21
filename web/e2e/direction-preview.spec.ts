import { mkdirSync } from 'node:fs';
import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { BETA_OPEN, WAITLIST_OPEN } from '../src/lib/site';

// /parts at the two widths of the design (1440 and 390), as Hosting serves it (web D33 step 3, D36, D38):
// renders under the marketing CSP, no script, request or storage, no serious axe finding, a visible focus
// outline on everything a keyboard reaches, the navigation as drawn at each width. Screenshots for the
// review go to test-results/direction/ (git-ignored). The widths are set here, so the phone project (a
// third run of the same widths) is skipped.
const PATH = '/parts';
const WIDTHS = [
  { width: 1440, height: 900, desktop: true },
  { width: 390, height: 844, desktop: false },
] as const;

test.skip(({ isMobile }) => isMobile, 'the widths are set here; the phone project would repeat them');

for (const { width, height, desktop } of WIDTHS) {
  test.describe(`/parts at ${width}`, () => {
    test.use({ viewport: { width, height } });

    test('renders under the marketing CSP with no script, request, cookie or storage', async ({
      page,
      context,
      baseURL,
    }, info) => {
      const errors: string[] = [];
      const foreign: string[] = [];
      page.on('console', (m) => m.type() === 'error' && errors.push(m.text()));
      page.on('pageerror', (e) => errors.push(String(e)));
      page.on('request', (r) => {
        if (!r.url().startsWith(baseURL!)) foreign.push(r.url());
      });
      const res = await page.goto(PATH, { waitUntil: 'networkidle' });
      expect(res?.status()).toBe(200);
      const headers = res!.headers();
      expect(headers['content-security-policy']).toContain("script-src 'none';");
      expect(headers['content-security-policy']).not.toContain('unsafe-inline');
      expect(headers['set-cookie']).toBeUndefined();
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/);
      await expect(page.locator('h1')).toHaveText('Direction parts');
      expect(await page.locator('script').count()).toBe(0);
      expect(await page.locator('html').evaluate((e) => getComputedStyle(e).colorScheme)).toBe('light');
      expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
      expect(await context.cookies()).toEqual([]);
      expect(foreign).toEqual([]);
      expect(errors).toEqual([]);
      // No horizontal scroll at this width.
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
      ).toBeLessThanOrEqual(0);

      mkdirSync('test-results/direction', { recursive: true });
      await page.screenshot({ path: `test-results/direction/parts-${width}.png`, fullPage: true });
      await info.attach(`parts-${width}`, { path: `test-results/direction/parts-${width}.png` });
    });

    test('has no serious or critical axe finding (WCAG 2.2 AA)', async ({ page }) => {
      await page.goto(PATH, { waitUntil: 'networkidle' });
      const axe = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
      const serious = axe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
      expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([]);
    });

    test(
      desktop ? 'shows the wordmark, two links and the button' : 'keeps links behind the native menu',
      async ({ page }) => {
        await page.goto(PATH);
        const nav = page.getByRole('navigation', { name: 'Main' });
        await expect(nav.getByRole('link', { name: 'RYFT' })).toBeVisible();
        await expect(
          nav.getByRole('link', {
            name: WAITLIST_OPEN ? 'Join waitlist' : BETA_OPEN ? 'Join the beta' : 'Beta details',
          }),
        ).toBeVisible();
        for (const name of ['How it works', 'Science']) {
          const link = nav.getByRole('link', { name, exact: true });
          if (desktop) await expect(link).toBeVisible();
          else await expect(link).toBeHidden();
        }
        const toggle = nav.getByRole('button', { name: 'Menu' });
        if (desktop) await expect(toggle).toBeHidden();
        else {
          await toggle.focus();
          await page.keyboard.press('Enter');
          const first = nav.getByRole('link', { name: 'How it works' });
          await expect(first).toBeVisible();
          await page.keyboard.press('Tab');
          await expect(first).toBeFocused();
          await page.keyboard.press('Escape');
          await expect(first).toBeHidden();
          await expect(toggle).toBeFocused();
          await toggle.click();
          await page.mouse.click(8, 320);
          await expect(first).toBeHidden();
        }
        // The bar: a pill (radius is half its height), 1200 wide at 1440 and 358 at 390, 64 / 56 high.
        const box = (await nav.boundingBox())!;
        expect(Math.round(box.width)).toBe(desktop ? 1200 : 358);
        expect(Math.round(box.height)).toBe(desktop ? 64 : 56);
        expect(await nav.evaluate((e) => getComputedStyle(e).borderRadius)).toBe(desktop ? '32px' : '28px');
      },
    );

    test('keeps the navigation at the top while the page scrolls, glass where it can be', async ({
      page,
    }) => {
      await page.goto(PATH);
      const nav = page.getByRole('navigation', { name: 'Main' });
      const top = desktop ? 24 : 12;
      expect(Math.round((await nav.boundingBox())!.y)).toBe(top);
      await page.mouse.wheel(0, 1200);
      await expect.poll(async () => page.evaluate(() => scrollY)).toBeGreaterThan(600);
      expect(Math.round((await nav.boundingBox())!.y)).toBe(top);
      const glass = await nav.evaluate((e) => {
        const style = getComputedStyle(e);
        return {
          filter: style.backdropFilter || style.getPropertyValue('-webkit-backdrop-filter'),
          layer: getComputedStyle(e, '::before').opacity,
        };
      });
      expect(glass.filter).toContain('blur');
      expect(glass.layer).toBe('0.7');
    });

    test(
      desktop
        ? '"On this page" is a card 280 wide, with no row to open'
        : '"On this page" is a closed row that opens with no script',
      async ({ page }) => {
        await page.goto(PATH);
        const card = page.locator('nav.dx-toc');
        const row = page.locator('details.dx-toc-row');
        if (desktop) {
          await expect(card).toBeVisible();
          expect(Math.round((await card.boundingBox())!.width)).toBe(280);
          await expect(row).toBeHidden();
        } else {
          await expect(card).toBeHidden();
          await expect(row).toBeVisible();
          await expect(row).not.toHaveAttribute('open', '');
          const link = row.getByRole('link', { name: 'Table cards' });
          await expect(link).toBeHidden();
          await row.locator('summary').click();
          await expect(link).toBeVisible();
        }
      },
    );

    test('shows the page header at the drawn size', async ({ page }) => {
      await page.goto(PATH);
      const h1 = page.locator('h1');
      expect(await h1.evaluate((e) => getComputedStyle(e).fontSize)).toBe(desktop ? '64px' : '44px');
      expect(await h1.evaluate((e) => getComputedStyle(e).lineHeight)).toBe(desktop ? '68px' : '46px');
    });

    test('gives every element a keyboard reaches a visible focus outline', async ({ page }) => {
      await page.goto(PATH);
      const seen: string[] = [];
      const bad: string[] = [];
      for (let i = 0; i < 90; i++) {
        await page.keyboard.press('Tab');
        const info = await page.evaluate(() => {
          const e = document.activeElement as HTMLElement;
          if (!e || e === document.body) return null;
          const s = getComputedStyle(e);
          const r = e.getBoundingClientRect();
          return {
            name: `${e.tagName.toLowerCase()}${e.className ? '.' + String(e.className).split(' ')[0] : ''} ${(e.textContent ?? '').trim().slice(0, 24)}`,
            style: s.outlineStyle,
            width: Number.parseFloat(s.outlineWidth),
            visible: r.width > 0 && r.height > 0,
          };
        });
        if (!info) break;
        seen.push(info.name);
        if (info.style === 'none' || info.width < 2 || !info.visible)
          bad.push(`${info.name}: ${info.style} ${info.width}`);
      }
      expect(bad).toEqual([]);
      // The skip link, the wordmark, the button, the page's links and buttons: more than a handful.
      expect(seen.length).toBeGreaterThan(desktop ? 25 : 18);
      expect(seen[0]).toMatch(/^a\.dx-skip/);
    });

    test('the skip link moves into view and leads to the main content', async ({ page }) => {
      await page.goto(PATH);
      await page.keyboard.press('Tab');
      const skip = page.getByRole('link', { name: 'Skip to content' });
      await expect(skip).toBeFocused();
      const box = (await skip.boundingBox())!;
      expect(box.y).toBeGreaterThanOrEqual(0);
      await page.keyboard.press('Enter');
      await expect(page).toHaveURL(/#main$/);
    });
  });
}

test('/parts is not in robots.txt or the sitemap', async ({ request }) => {
  expect(await (await request.get('/robots.txt')).text()).not.toMatch(/parts|disallow/i);
  expect(await (await request.get('/sitemap.xml')).text()).not.toContain('/parts');
});
