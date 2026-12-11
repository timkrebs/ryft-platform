import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false });

const samples = [
  '.statement p',
  '#scores-title',
  '.explorer',
  '#app-title',
  '.app-cards:visible .gallery-frame',
  '.app-cards:visible .app-copy',
  '.reading-grid a',
  '#start-title',
  '.steps li',
  '#privacy-title',
  '.privacy-items > div',
  '.footer-grid h3',
];

test('homepage headings, cards and media slide up and settle as they enter', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  for (const selector of samples) {
    const item = page.locator(selector).first();
    const start = await item.evaluate((el) => {
      const css = getComputedStyle(el);
      const offset = css.translate === 'none' ? 0 : parseFloat(css.translate.split(' ')[1] || '0');
      return scrollY + el.getBoundingClientRect().top - offset - innerHeight;
    });
    const incoming = () =>
      item.evaluate((el) => {
        const css = getComputedStyle(el);
        return css.translate !== 'none' && parseFloat(css.translate.split(' ')[1]) > 4;
      });
    await page.evaluate((top) => scrollTo({ top, behavior: 'instant' }), start + 8);
    await expect.poll(incoming, { message: selector }).toBe(true);
    await page.evaluate((top) => scrollTo({ top, behavior: 'instant' }), start + 250);
    await expect(item).toHaveCSS('opacity', '1');
    await expect.poll(incoming).toBe(false);
  }
});

test('reduced motion presents each section fully visible', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  for (const selector of samples) {
    const item = page.locator(selector).first();
    await expect(item).toHaveCSS('animation-name', 'none');
    await expect(item).toHaveCSS('opacity', '1');
  }
});

test('section headings and score choices stay fully opaque throughout their entrances', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const items = page.locator('main :is(h1, h2):visible, .score-switch label, .score-card:visible h3');
  await expect(page.locator('#scores-title')).toBeVisible();
  expect(await page.locator('.score-switch label').count()).toBe(4);
  for (const item of await items.all()) {
    const start = await item.evaluate((el) => scrollY + el.getBoundingClientRect().top - innerHeight);
    for (const offset of [16, 48, 96]) {
      await page.evaluate(
        (top) =>
          new Promise<void>((done) => {
            scrollTo({ top, behavior: 'instant' });
            requestAnimationFrame(() => requestAnimationFrame(() => done()));
          }),
        start + offset,
      );
      const faded = await item.evaluate((el) => {
        for (let node: Element | null = el; node; node = node.parentElement) {
          if (getComputedStyle(node).opacity !== '1') return node.outerHTML.split('>')[0];
        }
        return null;
      });
      expect(faded, (await item.textContent()) ?? '').toBeNull();
    }
  }
});
