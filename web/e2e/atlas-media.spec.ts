import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false, reducedMotion: 'reduce' });

test('each app view shows its local media with reduced motion and no scripting', async ({ page }) => {
  await page.goto('/#features');
  const choices = page.getByRole('group', { name: 'Explore app views' });
  for (const name of ['Journal', 'Training', 'Insights']) {
    await choices.locator('label').filter({ hasText: name }).click();
    const image = page.locator('.app-cards:visible img');
    await expect(image).toBeInViewport();
    await expect(image).toHaveAccessibleName(/\S/);
    await expect
      .poll(() => image.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0))
      .toBe(true);
    await expect(page.locator('.app-cards:visible .gallery-frame > :is(img, picture)')).toHaveCSS(
      'animation-name',
      'none',
    );
  }
});

test('the opening photograph and gallery enlargement are usable without scripts', async ({ page }) => {
  await page.goto('/');
  const hero = page.getByRole('img', { name: 'Runner on a curved green track in the morning sun.' });
  await expect(hero).toBeInViewport();
  await expect
    .poll(() => hero.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0))
    .toBe(true);
  for (const name of ['Journal', 'Training', 'Insights']) {
    await page.getByRole('group', { name: 'Explore app views' }).getByText(name, { exact: true }).click();
    const open = page.getByRole('button', { name: 'Enlarge ' + name });
    await open.click();
    const dialog = page.getByRole('dialog', { name: name });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: 'Close image' }).click();
    await expect(dialog).toBeHidden();
  }
});
