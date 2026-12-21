import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

test.use({ reducedMotion: 'reduce' });

for (const path of ['/about', '/de/about']) {
  test(
    path + ' keeps the menu legible on both sides of the mobile breakpoint',
    async ({ page, isMobile }) => {
      test.skip(isMobile, 'Sets its own viewport widths');
      await page.goto(path);
      for (const width of [320, 402, 759, 960, 1024, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        if (width < 960) await page.locator('button[popovertarget="menu"]').click();
        const panel = page.locator('#menu');
        await expect(panel.locator('.dx-language')).toBeVisible();
        await expect(page.locator('.dx-nav')).toHaveCSS('background-color', 'rgb(21, 21, 21)');
        // The popover's CanvasText can survive display: contents at desktop widths.
        for (const link of await panel.locator('a').all()) {
          await expect(link).toHaveCSS('color', 'rgb(255, 255, 255)');
        }
        if (width < 960) await page.keyboard.press('Escape');
      }
    },
  );

  test(
    path + ' serves a static, accessible story and reachable partnership contact',
    async ({ page, isMobile }) => {
      const response = await page.goto(path);
      expect(response?.status()).toBe(200);
      await expect(page.locator('html')).toHaveAttribute('lang', path.startsWith('/de') ? 'de' : 'en');
      await expect(page.locator('script')).toHaveCount(0);
      await page.keyboard.press('Tab');
      await expect(page.locator('.dx-skip')).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(page.locator('#main')).toBeFocused();
      if (isMobile) {
        const toggle = page.locator('button[popovertarget="menu"]');
        await toggle.press('Enter');
        await expect(page.locator('#menu')).toBeVisible();
        await page.keyboard.press('Escape');
        await expect(page.locator('#menu')).toBeHidden();
      }
      await expect(page.locator('main picture')).toHaveCount(2);
      for (const photo of await page.locator('main img').all()) {
        await photo.scrollIntoViewIfNeeded();
        await expect
          .poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth))
          .toBeGreaterThan(0);
      }
      expect(
        await page.locator('main').evaluate((node) => node.getAnimations({ subtree: true }).length),
      ).toBe(0);
      await page.goto(path + '#partnerships');
      const heading = page.locator('#partnerships h2');
      await expect(heading).toBeInViewport();
      expect((await heading.boundingBox())!.y).toBeGreaterThan(
        await page.locator('.dx-nav').evaluate((bar) => bar.getBoundingClientRect().bottom),
      );
      await page.keyboard.press('Tab');
      await expect(page.locator('#partnerships a[href^="mailto:"]')).toBeFocused();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        page.viewportSize()!.width,
      );
      expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
    },
  );
}
