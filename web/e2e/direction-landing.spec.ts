import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

test.skip(({ isMobile }) => isMobile, 'Viewports are set explicitly.');
test.use({ reducedMotion: 'reduce' });

for (const path of ['/preview', '/preview/de']) {
  for (const width of [320, 390, 768, 1024, 1440]) {
    test(path + ' at ' + width, async ({ page, context }, info) => {
      await page.setViewportSize({ width, height: width === 1024 ? 768 : 844 });
      const requests: string[] = [];
      page.on('request', (req) => requests.push(req.url()));
      const response = await page.goto(path);
      expect(response?.headers()['content-security-policy']).toContain("script-src 'none'");
      await expect(page.locator('script,form,iframe')).toHaveCount(0);
      await expect(page.locator('.dl-today,.dl-brief,.dl-recovery,.dl-target')).toHaveCount(0);
      const phone = page.locator('.dl-device img');
      await expect(phone).toHaveAttribute('src', '/studio/today-pro-640.webp');
      await expect(phone).toHaveAttribute('fetchpriority', 'low');
      await expect(phone).toHaveAttribute('width', '960');
      await expect(phone).toHaveAttribute('height', '1963');
      await phone.evaluate((el: HTMLImageElement) => el.decode());
      const box = await phone.boundingBox();
      if (!box) throw new Error('Missing Today picture');
      expect(Math.abs(box.height - (box.width * 2760) / 1350)).toBeLessThan(1);
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(width);
      if (width === 390) {
        expect(box.width).toBeGreaterThanOrEqual(268);
        expect(box.width).toBeLessThanOrEqual(305);
      }
      const hero = await page.locator('.dl-hero').boundingBox();
      expect(hero!.x).toBeCloseTo(0, 0);
      expect(hero!.width).toBeCloseTo(width, 0);
      expect(hero!.y).toBeCloseTo(0, 0);
      if (width >= 760) {
        expect(box.x).toBeGreaterThan(width * 0.66);
        expect(box.y + box.height).toBeLessThanOrEqual(hero!.height);
      }
      const track = page.locator('.dl-track');
      await expect(track.locator('a')).toHaveCount(4);
      const closing = await page.locator('#beta').boundingBox();
      expect(closing!.width).toBeCloseTo(width, 0);
      await expect(page.locator('.dl-detail')).toHaveCount(0);
      const caption = await page.locator('.dl-device figcaption').boundingBox();
      expect(caption!.y).toBeGreaterThanOrEqual(box.y + box.height - 1);
      await expect(page.locator('.dl-stage > picture img')).toHaveAttribute('fetchpriority', 'high');
      await expect(page.locator('.dl-stage > picture img')).toHaveJSProperty('complete', true);
      await expect(page.locator('main img[fetchpriority="high"]')).toHaveCount(1);
      expect(
        await page.locator('.dl-stage > picture img').evaluate((img: HTMLImageElement) => img.currentSrc),
      ).toContain(width < 760 ? '/studio/dawn-portrait-' : '/studio/dawn-');
      await page.keyboard.press('Tab');
      await expect(page.locator('.dx-skip')).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(page).toHaveURL(/#main$/);
      await page.locator('.dl-hero a[href="#scores"]').click();
      await expect(page).toHaveURL(/#scores$/);
      const radios = page.getByRole('radio');
      await expect(radios.first()).toBeChecked();
      await radios.first().focus();
      // WebKit stops at the last radio. Exercise both directions without relying on wraparound.
      for (const [key, i] of [
        ['ArrowRight', 1],
        ['ArrowRight', 2],
        ['ArrowLeft', 1],
        ['ArrowLeft', 0],
      ] as const) {
        await page.keyboard.press(key);
        await expect(radios.nth(i)).toBeFocused();
        await expect(radios.nth(i)).toBeChecked();
        await expect(page.locator('.dl-score-panel:visible')).toHaveCount(1);
        await expect(page.locator('.dl-score-panel').nth(i)).toBeVisible();
        await expect(page.locator('.dl-options input:focus-visible + label')).toHaveCSS(
          'outline-style',
          'solid',
        );
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      }
      for (const id of ['how', 'journal', 'workout', 'night']) {
        await track.locator('a[href="#' + id + '"]').click();
        await expect(page).toHaveURL(new RegExp('#' + id + '$'));
        await expect(page.locator('#' + id)).toBeInViewport();
      }
      const strength = await page.locator('.dl-training .dl-photo').boundingBox();
      expect(strength!.height).toBeGreaterThan(180);
      const formula = page.locator('.dl-science a');
      const lines = await formula.evaluate(
        (el) => el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight),
      );
      expect(lines).toBeLessThanOrEqual(2.1);
      await expect(formula.locator('svg')).toHaveCSS('width', '20px');
      const faq = page.locator('#privacy');
      await faq.locator('summary').click();
      await expect(faq.locator('a')).toBeVisible();
      await faq.locator('summary').click();
      await expect(faq.locator('a')).toBeHidden();
      for (const img of await page.locator('main img').all()) {
        await img.scrollIntoViewIfNeeded();
        await img.evaluate((el: HTMLImageElement) => el.decode());
      }
      expect(await context.cookies()).toEqual([]);
      expect(requests.filter((url) => new URL(url).origin !== new URL(page.url()).origin)).toEqual([]);
      expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
      const violations = (
        await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
          .analyze()
      ).violations;
      expect(
        violations
          .filter((v) => v.impact === 'serious' || v.impact === 'critical')
          .map((v) => [v.id, v.nodes.map((n) => n.target)]),
      ).toEqual([]);
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.screenshot({ path: info.outputPath('landing.png'), fullPage: true });
    });
  }
}

test.describe('mobile LCP image', () => {
  test.use({ viewport: { width: 412, height: 823 }, deviceScaleFactor: 1.75 });
  test('selects the intermediate runner at Lighthouse density', async ({ page }) => {
    await page.goto('/preview');
    await expect(page.locator('.dl-device img')).toHaveJSProperty(
      'currentSrc',
      new URL('/studio/today-pro-640.avif', page.url()).href,
    );
    await expect(page.locator('.dl-stage > picture img')).toHaveJSProperty(
      'currentSrc',
      new URL('/studio/dawn-portrait-800.avif', page.url()).href,
    );
  });
});
