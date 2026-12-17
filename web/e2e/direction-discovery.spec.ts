import { expect, test } from '@playwright/test';

for (const [path, alternate] of [
  ['/preview', '/preview/de'],
  ['/preview/de', '/preview'],
]) {
  test(`switch languages and reach beta without scripts at ${path}`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    await page.goto(path);
    await page.keyboard.press('Tab');
    await expect(page.locator('.dx-skip')).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('main')).toBeFocused();
    const language = page.locator('.dx-nav a[hreflang]');
    await expect(language).toBeInViewport({ ratio: 1 });
    await expect(language).toHaveAttribute('href', alternate);
    await expect(language).toHaveAccessibleName(
      alternate === '/preview/de' ? 'DE – Deutsch' : 'EN – English',
    );
    await language.click();
    await expect(page.locator('.dx-nav-home')).toHaveAttribute('href', alternate);
    const beta = page.locator('.dx-nav .dx-button');
    await expect(beta).toBeInViewport({ ratio: 1 });
    await beta.click();
    await expect(page).toHaveURL(alternate + '/beta');
    await expect(page.locator('.dx-nav a[hreflang]')).toHaveAttribute('href', path + '/beta');
  });
}

for (const path of ['/preview', '/preview/de']) {
  for (const width of [320, 390, 768, 1024, 1440]) {
    test(`photo navigation at ${path}, ${width}px`, async ({ page, isMobile }, info) => {
      test.skip(isMobile, 'Explicit sizes cover narrow and wide layouts.');
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await page.goto(path);
      const header = page.locator('.dx-nav-wrap');
      const nav = page.locator('.dx-nav');
      const hero = page.locator('.dl-hero');
      const home = nav.locator('.dx-nav-home');
      const beta = nav.locator('.dx-button');
      const language = nav.locator('[hreflang]');
      await expect(header).toHaveCSS('position', 'absolute');
      await expect(nav).toHaveCSS('box-shadow', 'none');
      await expect(nav).toHaveCSS('backdrop-filter', 'none');
      await expect(nav).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      expect(await nav.evaluate((el) => getComputedStyle(el, '::before').content)).toBe('none');
      expect(await header.evaluate((el) => el.getAnimations({ subtree: true }).length)).toBe(0);
      const bounds = (await hero.boundingBox())!;
      expect(bounds.x).toBe(0);
      expect(bounds.y).toBe(0);
      expect(bounds.width).toBe(width);
      const gutter = Math.max(20, width * 0.05, (width - 1280) / 2);
      const logoBox = (await home.boundingBox())!;
      const betaBox = (await beta.boundingBox())!;
      expect(logoBox.x).toBeCloseTo(gutter, 0);
      expect(width - betaBox.x - betaBox.width).toBeCloseTo(gutter, 0);
      expect(logoBox.x + logoBox.width).toBeLessThan((await language.boundingBox())!.x);
      expect(betaBox.height).toBeGreaterThanOrEqual(44);
      await expect(language).toBeInViewport({ ratio: 1 });
      for (const link of [home, language, ...(await nav.locator('.dx-nav-links a:visible').all())]) {
        await expect(link).toHaveCSS('color', 'rgb(255, 255, 255)');
      }
      await expect(beta).toHaveCSS('background-color', 'rgb(209, 250, 56)');
      await page.screenshot({ path: info.outputPath('navigation.png') });
      await page.keyboard.press('Tab');
      await expect(page.locator('.dx-skip')).toBeFocused();
      for (const link of await nav.locator('a:visible').all()) {
        await page.keyboard.press('Tab');
        await expect(link).toBeFocused();
        await expect(link).toHaveCSS('outline-style', 'solid');
        await expect(link).toBeInViewport({ ratio: 1 });
      }
      // A solid outline alone can still disappear on Carbon if the shared
      // :is(..., [tabindex]) rule wins the cascade. Check the rendered colors.
      await page.keyboard.press('Tab');
      const action = hero.locator('a[href="#scores"]');
      await expect(action).toBeFocused();
      await expect(action).toHaveCSS('outline-style', 'solid');
      await expect(action).toHaveCSS('outline-color', 'rgb(255, 255, 255)');
      await page.keyboard.press('Tab');
      await expect(page.getByRole('radio').first()).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(page.locator('.dl-score-panel:visible a')).toBeFocused();
      await page.keyboard.press('Tab');
      const science = page.locator('.dl-science a');
      await expect(science).toBeFocused();
      await expect(science).toHaveCSS('outline-style', 'solid');
      await expect(science).toHaveCSS('outline-color', 'rgb(209, 250, 56)');
      await page.locator('#how').evaluate((el) => el.scrollIntoView());
      await expect(header).not.toBeInViewport();
      const training = page.locator('.dl-training');
      const photo = training.locator('.dl-photo img');
      const bench = training.locator('.dl-bench');
      await training.scrollIntoViewIfNeeded();
      for (const image of [photo, bench]) await image.evaluate((img: HTMLImageElement) => img.decode());
      const strength = await photo.boundingBox();
      expect(strength!.height).toBeGreaterThan(180);
      expect(strength!.width).toBeGreaterThan(180);

      // Every score has different copy and reflows the next section. Check the
      // actual image boxes, including the absolutely positioned workout card.
      for (const label of await page.locator('.dl-options label').all()) {
        await label.click();
        const score = (await page.locator('#scores').boundingBox())!;
        for (const image of [photo, bench]) {
          const rect = (await image.boundingBox())!;
          expect(rect.y).toBeGreaterThanOrEqual(score.y + score.height);
        }
        const panel = page.locator('.dl-score-panel:visible');
        for (const el of [panel.locator('.dl-art'), panel.locator('a'), page.locator('#scores small')]) {
          const clear = await el.evaluate((node) => {
            node.scrollIntoView({ block: 'center' });
            const r = node.getBoundingClientRect();
            return node.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
          });
          expect(clear).toBe(true);
        }
      }
      await training.scrollIntoViewIfNeeded();
      await page.screenshot({ path: info.outputPath('training.png') });
    });
  }
}
