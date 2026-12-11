import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false });
test('the existing score link works with ordinary scrolling and reduced motion', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  await page.getByRole('link', { name: 'Explore scores' }).click();
  await expect(page).toHaveURL(/#scores$/);
  await expect(page.locator('#scores-title')).toBeInViewport();
  await expect(page.locator('.opening')).not.toHaveCSS('position', 'sticky');
  await expect(page.locator('.hero-field')).toHaveCSS('animation-name', 'none');
});
test('the cover folds, the scene rises, and the cover releases before the app section', async ({
  page,
  isMobile,
}) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const field = page.locator('.hero-field');
  await expect(field).toHaveCSS('animation-name', 'field-arrive');
  await page
    .locator('#scores-title')
    .evaluate((e) => e.scrollIntoView({ block: 'start', behavior: 'instant' }));
  const cover = page.locator('.opening');
  if (!isMobile) {
    await expect(cover).toHaveCSS('position', 'sticky');
    const bottom = await cover.evaluate((e) => e.getBoundingClientRect().bottom);
    expect(bottom).toBeGreaterThan(20);
    expect(bottom).toBeLessThan(90);
    await expect
      .poll(() => page.locator('#scores-title').evaluate((e) => e.getBoundingClientRect().top))
      .toBeGreaterThanOrEqual(bottom);
    await expect(page.locator('.cover-copy')).toHaveCSS('opacity', '0');
  }
  await page.locator('#features').evaluate((e) => e.scrollIntoView({ block: 'start', behavior: 'instant' }));
  await expect(cover).not.toBeInViewport();
});
