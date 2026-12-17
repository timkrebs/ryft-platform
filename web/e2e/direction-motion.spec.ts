import { expect, test } from '@playwright/test';
for (const reducedMotion of ['reduce', 'no-preference'] as const) {
  test('score selection with ' + reducedMotion, async ({ page }) => {
    await page.emulateMedia({ reducedMotion });
    await page.goto('/preview');
    const active = reducedMotion === 'no-preference';
    await expect(page.locator('html.direction')).toHaveCSS('scroll-behavior', active ? 'smooth' : 'auto');
    for (const selector of ['.dl-intro h1', '.dl-stage > picture img', '.dl-device picture']) {
      const target = page.locator(selector);
      expect(await target.evaluate((el) => getComputedStyle(el).animationName !== 'none')).toBe(active);
      await expect(target).toHaveCSS('opacity', '1');
    }
    if (!active)
      expect(await page.locator('main').evaluate((el) => el.getAnimations({ subtree: true }).length)).toBe(0);
    await page.locator('.dl-options label').last().click();
    const panel = page.locator('.dl-score-panel').last();
    await expect(panel).toBeVisible();
    await expect(panel).toHaveCSS('animation-name', reducedMotion === 'reduce' ? 'none' : 'dl-score-reveal');
    await expect(panel).toHaveCSS('opacity', '1');
    await panel.locator('a').focus();
    await expect(panel).toHaveCSS('animation-name', 'none');
  });
}

for (const reducedMotion of ['reduce', 'no-preference'] as const) {
  test('Recovery fills with ' + reducedMotion, async ({ page }) => {
    await page.emulateMedia({ reducedMotion });
    await page.goto('/preview');
    const bars = page.locator('.dl-science dl rect');
    await expect(bars).toHaveCount(4);
    const widths = () =>
      bars.evaluateAll((rects) =>
        rects.map((rect) =>
          Math.round(
            (100 * rect.getBoundingClientRect().width) / rect.parentElement!.getBoundingClientRect().width,
          ),
        ),
      );
    const enabled =
      reducedMotion === 'no-preference' &&
      (await page.evaluate(
        () =>
          CSS.supports('animation-timeline: view()') && CSS.supports('animation-range: cover 10% cover 35%'),
      ));
    const height = await page.locator('.dl-science').evaluate((el) => el.clientHeight);
    if (enabled) await expect.poll(widths).toEqual([0, 0, 0, 0]);
    else await expect.poll(widths).toEqual([45, 25, 25, 5]);
    await bars.last().evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await expect.poll(widths).toEqual([45, 25, 25, 5]);
    expect(await page.locator('.dl-science').evaluate((el) => el.clientHeight)).toBe(height);
  });
}
