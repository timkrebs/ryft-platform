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

test('keyboard focus stays visible while a gallery image is enlarged', async ({ page }) => {
  await page.goto('/');
  const enlarge = page.getByRole('button', { name: 'Enlarge Journal' });
  for (let i = 0; i < 80 && !(await enlarge.evaluate((el) => el === document.activeElement)); i++) {
    await page.keyboard.press('Tab');
  }
  await expect(enlarge).toBeFocused();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Journal' });
  const close = dialog.getByRole('button', { name: 'Close image' });
  await expect(dialog).toBeVisible();
  if (!(await close.evaluate((el) => el === document.activeElement))) await page.keyboard.press('Tab');
  await expect(close).toBeFocused();
  for (let i = 0; i < 5; i++) {
    await page.keyboard.press('Tab');
    const visible = await page.evaluate(() => {
      const el = document.activeElement;
      if (!el || el === document.body) return !!document.querySelector('.gallery-dialog:modal');
      const { x, y, width, height } = el.getBoundingClientRect();
      return el.contains(document.elementFromPoint(x + width / 2, y + height / 2));
    });
    expect(visible).toBe(true);
  }
  // A native modal can hand Tab to browser chrome between trips through its controls.
  if (!(await close.evaluate((el) => el === document.activeElement))) await page.keyboard.press('Tab');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(enlarge).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog).toBeVisible();
  if (!(await close.evaluate((el) => el === document.activeElement))) await page.keyboard.press('Tab');
  await expect(close).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog).toBeHidden();
  await expect(enlarge).toBeFocused();
});
