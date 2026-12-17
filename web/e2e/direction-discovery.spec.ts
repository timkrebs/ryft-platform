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
  for (const width of [320, 390, 759, 760, 768, 1024, 1440]) {
    test(`sticky photo navigation at ${path}, ${width}px`, async ({ page, isMobile }, info) => {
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
      const links = nav.locator('.dx-nav-links a');
      await expect(header).toHaveCSS('position', 'sticky');
      await expect(nav).toHaveCSS('backdrop-filter', /blur/);
      const glass = await nav.evaluate((el) => {
        const tint = getComputedStyle(el, '::before');
        const edge = getComputedStyle(el, '::after');
        return [tint.backgroundColor, tint.opacity, edge.borderTopStyle, edge.borderTopColor];
      });
      expect(glass).toEqual(['rgb(21, 21, 21)', '0.8', 'solid', 'rgb(255, 255, 255)']);
      await expect(links).toHaveText(
        path === '/preview'
          ? ['How it works', 'Science', 'FAQ']
          : ["So funktioniert's", 'Wissenschaft', 'FAQ'],
      );
      await expect(links.nth(1)).toHaveAttribute('href', '/preview/science');
      expect(await header.evaluate((el) => el.getAnimations({ subtree: true }).length)).toBe(0);
      const bounds = (await hero.boundingBox())!;
      expect(bounds.x).toBe(0);
      expect(bounds.y).toBe(0);
      expect(bounds.width).toBe(width);
      const bar = (await nav.boundingBox())!;
      expect(bar.x).toBeGreaterThanOrEqual(12);
      expect(bar.x + bar.width / 2).toBeCloseTo(width / 2, 0);
      expect(bar.y).toBe(width < 760 ? 12 : 20);
      expect(bar.height).toBe(width < 760 ? 100 : 68);
      const bottom = bar.y + bar.height;
      const logoBox = (await home.boundingBox())!;
      const betaBox = (await beta.boundingBox())!;
      const langBox = (await language.boundingBox())!;
      const first = (await links.first().boundingBox())!;
      const last = (await links.last().boundingBox())!;
      expect((first.x + last.x + last.width) / 2).toBeCloseTo(width / 2, 0);
      expect(logoBox.x + logoBox.width).toBeLessThan(langBox.x);
      expect(langBox.x + langBox.width).toBeLessThan(betaBox.x);
      if (width < 760) {
        expect(first.y).toBeGreaterThanOrEqual(betaBox.y + betaBox.height);
      } else {
        expect(first.x).toBeGreaterThan(logoBox.x + logoBox.width);
        expect(last.x + last.width).toBeLessThan(langBox.x);
      }
      for (const link of await nav.locator('a').all()) {
        await expect(link).toBeInViewport({ ratio: 1 });
        const rect = (await link.boundingBox())!;
        expect(rect.x).toBeGreaterThan(bar.x);
        expect(rect.x + rect.width).toBeLessThan(bar.x + bar.width);
        expect(rect.height).toBeGreaterThanOrEqual(44);
        expect(rect.y + rect.height).toBeLessThan(bottom);
      }
      for (const link of [home, language, ...(await links.all())]) {
        await expect(link).toHaveCSS('color', 'rgb(255, 255, 255)');
      }
      await expect(beta).toHaveCSS('background-color', 'rgb(209, 250, 56)');
      await page.screenshot({ path: info.outputPath('navigation.png') });
      await page.keyboard.press('Tab');
      await expect(page.locator('.dx-skip')).toBeFocused();
      for (const link of await nav.locator('a').all()) {
        await page.keyboard.press('Tab');
        await expect(link).toBeFocused();
        await expect(link).toHaveCSS('outline-style', 'solid');
        await expect(link).toHaveCSS('outline-color', 'rgb(255, 255, 255)');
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
      expect((await science.boundingBox())!.y).toBeGreaterThan(bottom);
      // A fragment updates the URL before smooth scrolling reaches its target.
      const smooth = width === 390 || width === 1440;
      if (smooth) await page.emulateMedia({ reducedMotion: 'no-preference' });
      await expect(page.locator('html')).toHaveCSS('scroll-behavior', smooth ? 'smooth' : 'auto');
      for (const id of ['faq', 'how']) {
        await nav.locator(`[href="#${id}"]`).click();
        await expect(page).toHaveURL(path + '#' + id);
        const section = page.locator('#' + id);
        await expect
          .poll(async () => Math.abs((await section.boundingBox())!.y - bottom - 16))
          .toBeLessThan(1);
        expect(await nav.boundingBox()).toEqual(bar);
        await page.screenshot({ path: info.outputPath(id + '-navigation.png') });
      }
      if (smooth) await page.emulateMedia({ reducedMotion: 'reduce' });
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
