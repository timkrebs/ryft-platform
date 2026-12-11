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
        return (
          css.translate !== 'none' &&
          parseFloat(css.translate.split(' ')[1]) > 4 &&
          Number(css.opacity) < 0.95
        );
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
