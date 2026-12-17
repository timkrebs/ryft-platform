import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Locator, type Page } from '@playwright/test';

const PREVIEW = '/preview/science';
const VIEWPORTS = [
  { width: 390, height: 844 },
  { width: 1440, height: 900 },
];

test.skip(({ isMobile }) => isMobile, 'the specification sets each viewport width');
test.use({ reducedMotion: 'reduce' });

async function expectStill(page: Page) {
  const content = page.locator(
    '.ds-hero :is(.dx-pill, h1, .ds-meta, .ds-intro), .ds-article > *, .ds-toc > :visible, .ds-weight-fill',
  );
  const hiddenOrMoving = await content.evaluateAll((nodes) =>
    nodes
      .filter((node) => {
        const css = getComputedStyle(node);
        return (
          node.getBoundingClientRect().height === 0 ||
          css.opacity !== '1' ||
          css.visibility !== 'visible' ||
          css.transform !== 'none' ||
          css.animationName !== 'none'
        );
      })
      .map((node) => node.className || node.tagName),
  );
  expect(hiddenOrMoving).toEqual([]);
  await expect(page.locator('.ds-article h2')).toHaveCount(9);
  const bars = page.locator('.ds-weight-fill');
  await expect(bars).toHaveCount(4);
  for (const bar of await bars.all()) {
    expect(await bar.evaluate((node) => node.getBoundingClientRect().width)).toBeGreaterThan(0);
  }
}

async function expectFocusRing(target: Locator) {
  await expect(target).toBeFocused();
  await expect(target).toBeInViewport();
  await expect(target).toHaveCSS('outline-style', 'solid');
  await expect(target).toHaveCSS('outline-width', '3px');
}

for (const viewport of VIEWPORTS) {
  test.describe(`Science preview at ${viewport.width}`, () => {
    test.use({ viewport });

    test('keeps the complete page accessible and the contents links keyboard reachable', async ({
      page,
    }, info) => {
      const response = await page.goto(PREVIEW);
      expect(response?.status()).toBe(200);
      const csp = response!.headers()['content-security-policy'];
      expect(csp).toContain("script-src 'none';");
      expect(csp).toContain("connect-src 'none';");
      expect(csp).toContain("style-src 'self';");
      await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/);
      await expect(page.locator('script')).toHaveCount(0);
      await expectStill(page);
      // Check the accessibility tree as well as the markup, including with the cells stacked.
      await expect(page.getByRole('table')).toHaveCount(5);
      const weights = page.locator('.ds-weights');
      await expect(weights.getByRole('columnheader', { name: 'Weight' })).toHaveCount(1);
      await expect(weights.getByRole('rowheader')).toHaveCount(4);
      expect(
        await page.evaluate(
          () =>
            Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) -
            document.documentElement.clientWidth,
        ),
      ).toBeLessThanOrEqual(0);
      const axe = new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']);
      expect((await axe.analyze()).violations).toEqual([]);
      await page.screenshot({ path: info.outputPath(`science-${viewport.width}.png`), fullPage: true });

      const tabKey = 'Tab';
      await page.keyboard.press(tabKey);
      const skip = page.getByRole('link', { name: 'Skip to content' });
      await expect(skip).toBeFocused();
      await expect(skip).toBeInViewport();
      await page.keyboard.press('Enter');
      await expect(page.locator('main')).toBeFocused();

      // The intro has a model versions link and may also offer the separate science guide.
      for (const link of await page.locator('.ds-hero').getByRole('link').all()) {
        await page.keyboard.press(tabKey);
        await expectFocusRing(link);
      }
      const summary = page.locator('.ds-toc summary');
      if (await summary.isVisible()) {
        await page.keyboard.press(tabKey);
        await expectFocusRing(summary);
        await page.keyboard.press('Enter');
        await expect(page.locator('.ds-toc details')).toHaveAttribute('open', '');
      }

      const links = page.getByRole('navigation', { name: 'On this page' }).getByRole('link');
      await expect(links).toHaveCount(9);
      for (const link of await links.all()) {
        await page.keyboard.press(tabKey);
        await expectFocusRing(link);
      }
      const lastHref = await links.last().getAttribute('href');
      await page.keyboard.press('Enter');
      await expect(page).toHaveURL(new RegExp(`${lastHref}$`));
      await expect(page.locator(lastHref!)).toBeInViewport();
    });
  });
}

// Chromium only, like the other Direction specs: the marketing CSP's upgrade-insecure-requests makes WebKit fetch the
// stylesheets from https://localhost, so on the local emulator it renders every page unstyled.
test('shows every card and bar at rest without scroll timelines', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  if (await page.evaluate(() => CSS.supports('animation-timeline: view()'))) {
    await page.route('**/*.css', async (route) => {
      const response = await route.fetch();
      const body = (await response.text()).replace(
        /@supports\s*\(\s*animation-timeline\s*:\s*view\(\)\s*\)(?:\s*and\s*\((?:[^()]|\([^()]*\))*\))*/gi,
        '@supports (not-a-real-property: 1)',
      );
      await route.fulfill({ response, body });
    });
  }
  await page.goto(PREVIEW);
  await expectStill(page);
});

test('scales the decorative fill from the left as each weight enters', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto(PREVIEW);
  test.skip(!(await page.evaluate(() => CSS.supports('animation-timeline: view()'))), 'no scroll timelines');

  const weights = page.locator('.ds-weights');
  const bars = weights.locator('.ds-weight-fill');
  await expect(bars).toHaveCount(4);
  for (const bar of await bars.all()) {
    await expect(bar).toHaveCSS('animation-name', 'dx-reveal-from-left');
    expect(await bar.evaluate((node) => node.getBoundingClientRect().width)).toBe(0);
  }

  for (const bar of await bars.all()) {
    await bar.evaluate((node) => node.scrollIntoView({ block: 'start' }));
    await expect
      .poll(() =>
        bar.evaluate((node) => node.getBoundingClientRect().width / node.parentElement!.clientWidth),
      )
      .toBeCloseTo(1, 2);
  }
});

test('the live Science page keeps its own template', async ({ page }) => {
  expect((await page.goto('/science'))?.status()).toBe(200);
  await expect(page.locator('.direction, .ds-page, .dx-nav')).toHaveCount(0);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('How ryft calculates its scores');
});
