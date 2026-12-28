import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { BETA_OPEN, TESTFLIGHT_URL } from '../src/lib/site';

// The 404 page is the document of any unknown path (web D38): a 404, never indexed but followed.
const pages = [
  { name: 'faq', path: '/faq', status: 200, robots: undefined },
  { name: 'open', path: '/open', status: 200, robots: 'noindex, nofollow' },
  { name: 'sticker', path: '/sticker', status: 200, robots: 'noindex, nofollow' },
  { name: 'not-found', path: '/no-such-page', status: 404, robots: 'noindex, follow' },
] as const;
const viewports = [
  { width: 390, height: 844 },
  { width: 1440, height: 900 },
];

test.skip(
  ({ browserName, isMobile }) => browserName !== 'chromium' || isMobile,
  'uses both design widths in Chromium',
);
test.use({ reducedMotion: 'reduce' });

for (const viewport of viewports) {
  test.describe(`at ${viewport.width}px`, () => {
    test.use({ viewport });

    for (const { name, path, status, robots } of pages) {
      test(`${path} renders, stays still and is accessible`, async ({ page }, info) => {
        const response = await page.goto(path);
        expect(response?.status()).toBe(status);
        await expect(page.locator('html')).toHaveAttribute('lang', 'en');
        // On the real 404 Next adds its own `noindex` tag next to the page's (global-not-found, web D38).
        if (robots) await expect(page.locator(`meta[name="robots"][content="${robots}"]`)).toHaveCount(1);
        else await expect(page.locator('meta[name="robots"]')).toHaveCount(0);
        await expect(page.locator('script')).toHaveCount(0);
        const overflow = await page.locator('html').evaluate((el) => el.scrollWidth - el.clientWidth);
        expect(overflow).toBeLessThanOrEqual(0);

        if (name !== 'faq') {
          const card = page.locator('.dp-message-card');
          await expect(card).toBeVisible();
          expect((await card.boundingBox())!.width).toBe(viewport.width === 390 ? 358 : 560);
        }

        const moving = await page
          .locator(
            'main :is(.dx-card, .dp-faq-item, .dp-faq-topic, .dx-toc, .dx-toc-row, .dx-tile, .dx-page-title, .dx-pill)',
          )
          .evaluateAll((nodes) =>
            nodes.flatMap((node) => {
              const { opacity, transform, animationName } = getComputedStyle(node);
              return opacity !== '1' || transform !== 'none' || animationName !== 'none'
                ? [node.className]
                : [];
            }),
          );
        expect(moving).toEqual([]);

        const short = await page
          // The page's own controls; the navigation's small button is the shared shell's (step 3).
          .locator('main summary:visible, main .dx-button:visible')
          .evaluateAll((nodes) =>
            nodes.filter((node) => node.getBoundingClientRect().height < 44).map((node) => node.textContent),
          );
        expect(short).toEqual([]);
        const axe = await new AxeBuilder({ page }).analyze();
        expect(
          axe.violations.map(({ id, nodes }) => ({ id, targets: nodes.map((node) => node.target) })),
        ).toEqual([]);
        await page.screenshot({ path: info.outputPath(`${name}-${viewport.width}.png`), fullPage: true });

        await page.keyboard.press('Tab');
        const skip = page.getByRole('link', { name: 'Skip to content' });
        await expect(skip).toBeFocused();
        await expect(skip).toHaveAttribute('href', '#main');

        if (name === 'open' || name === 'sticker') {
          await expect(page.locator('meta[name="referrer"]')).toHaveAttribute('content', 'no-referrer');
          await expect(page.getByRole('link', { name: 'Go to the homepage' })).toHaveAttribute('href', '/');
        }
        if (name === 'open') {
          const testflight = page.getByRole('link', { name: /TestFlight/i });
          await expect(testflight).toHaveCount(BETA_OPEN ? 1 : 0);
          if (BETA_OPEN) await expect(testflight).toHaveAttribute('href', TESTFLIGHT_URL!);
        }
        if (name === 'sticker') await expect(page.locator('section[lang="de"]')).toBeVisible();

        // Expand disclosures so the tab walk also covers the links in their closed content.
        await page.locator('details').evaluateAll((nodes) => {
          for (const node of nodes) (node as HTMLDetailsElement).open = true;
        });
        // Again with every answer open: the answers' text on white is checked too.
        const open = await new AxeBuilder({ page }).analyze();
        expect(
          open.violations.map(({ id, nodes }) => ({ id, targets: nodes.map((node) => node.target) })),
        ).toEqual([]);
        const controls = page.locator('a[href]:visible, button:visible, summary:visible');
        const seen = new Set<number>();
        const count = await controls.count();
        const missing = [];
        for (let i = 0; i < count; i++) {
          if (i > 0) await page.keyboard.press('Tab');
          const focused = await controls.evaluateAll((nodes) => {
            const index = nodes.findIndex((node) => node === document.activeElement);
            if (index < 0) return { index, outlined: false };
            const { outlineStyle, outlineWidth } = getComputedStyle(nodes[index]);
            return {
              index,
              outlined: outlineStyle !== 'none' && Number.parseFloat(outlineWidth) >= 2,
              label: nodes[index].textContent,
            };
          });
          seen.add(focused.index);
          if (!focused.outlined) missing.push(focused.label ?? focused.index);
        }
        expect(seen.size).toBe(count);
        expect(missing).toEqual([]);
        await skip.press('Enter');
        await expect(page).toHaveURL(/#main$/);
        await expect(page.locator('#main')).toBeFocused();
      });
    }

    for (const name of ['open', 'sticker']) {
      test(`/${name} omits the referrer when following a link`, async ({ page }) => {
        await page.goto(`/${name}?source=referrer-check`);
        const [request] = await Promise.all([
          page.waitForRequest(
            (request) => request.isNavigationRequest() && new URL(request.url()).pathname === '/',
          ),
          page.getByRole('link', { name: 'Go to the homepage' }).click(),
        ]);
        expect(await request.headerValue('referer')).toBeNull();
      });
    }

    test.describe('with motion', () => {
      test.use({ reducedMotion: 'no-preference' });

      for (const { path } of pages) {
        test(`${path}: every entrance comes to rest`, async ({ page }) => {
          await page.goto(path);
          // Pass every scroll range in steps, then rest at the bottom: a finished view() entrance holds its end.
          const height = await page.evaluate(() => document.documentElement.scrollHeight);
          for (let top = 0; top <= height; top += 200) {
            await page.evaluate((y) => window.scrollTo(0, y), top);
          }
          await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
          const moving = () =>
            page
              .locator('main :is(.dx-card, .dp-faq-item, .dp-faq-topic, .dx-tile, .dx-page-title, .dx-pill)')
              .evaluateAll((nodes) =>
                nodes.flatMap((node) => {
                  const { opacity, transform } = getComputedStyle(node);
                  const still = transform === 'none' || transform === 'matrix(1, 0, 0, 1, 0, 0)';
                  return opacity === '1' && still ? [] : [`${node.className}: ${opacity} ${transform}`];
                }),
              );
          await expect.poll(moving, { timeout: 5000 }).toEqual([]);
        });
      }
    });

    test('FAQ questions toggle with Enter and contents links jump to the topic headings', async ({
      page,
    }) => {
      await page.goto('/faq');
      const items = page.locator('details.dp-faq-item');
      await expect(items).toHaveCount(10);
      await expect(items.first()).toHaveAttribute('open', '');
      await expect(page.locator('details.dp-faq-item[open]')).toHaveCount(1);

      await items.nth(1).locator('summary').press('Enter');
      await expect(items.nth(1)).toHaveAttribute('open', '');

      const tocRow = page.locator('.dx-toc-row');
      if (viewport.width === 390) {
        await expect(tocRow).not.toHaveAttribute('open', '');
        await tocRow.locator('summary').press('Enter');
      }
      const toc = page.getByRole('navigation', { name: 'On this page' });
      await expect(toc.locator('a .dx-dot')).toHaveCount(1);
      for (const [id, label] of [
        ['getting-started', 'Getting started'],
        ['scores-and-signals', 'Scores and signals'],
        ['privacy-and-data', 'Privacy and data'],
      ]) {
        const link = toc.getByRole('link', { name: label });
        const heading = page.getByRole('heading', { name: label, level: 2 });
        await expect(link).toHaveAttribute('href', `#${id}`);
        await expect(heading).toHaveAttribute('id', id);
        await link.click();
        await expect(page).toHaveURL(new RegExp(`#${id}$`));
        await expect(heading).toBeInViewport();
      }
    });
  });
}
