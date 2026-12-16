import { expect, test, type Page } from '@playwright/test';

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
    await expect(page.locator('.app-cards:visible .gallery-frame a > :is(img, picture)')).toHaveCSS(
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

async function checkFullSizeLinks(page: Page, fallback: boolean) {
  // Serve the test stylesheet from the same origin to honour the site's style-src policy.
  const sheet = '/test/gallery-fallback.css';
  if (fallback) {
    await page.route(sheet, (route) =>
      route.fulfill({
        contentType: 'text/css',
        body: '.gallery-frame .enlarge { display: none !important }',
      }),
    );
  }
  for (const [view, path] of [
    ['Journal', '/art/journal.webp'],
    ['Training', '/screenshots/train-session-dark.png'],
    ['Insights', '/screenshots/insights-cards-dark.png'],
  ]) {
    await page.goto('/#features');
    if (fallback) await page.addStyleTag({ url: sheet });
    await page.getByRole('group', { name: 'Explore app views' }).getByText(view, { exact: true }).click();
    const frame = page.locator('.app-cards:visible .gallery-frame');
    const enlarge = frame.locator('.enlarge');
    if (fallback) await expect(enlarge).toBeHidden();
    else await expect(enlarge).toBeVisible();

    const link = frame.getByRole('link');
    await expect(link).toBeVisible();
    await expect(link).toHaveAttribute('href', path);
    expect(await link.getAttribute('target')).toBeNull();
    const alt = await link.locator('img').getAttribute('alt');
    expect(alt).toBeTruthy();
    await expect(link).toHaveAccessibleName(`${alt} (full-size image)`);
    const bounds = await link.boundingBox();
    expect(bounds?.width).toBeGreaterThanOrEqual(44);
    expect(bounds?.height).toBeGreaterThanOrEqual(44);
    await link.focus();
    await expect(link).toBeFocused();
    const [response] = await Promise.all([
      page.waitForResponse(
        (response) => response.request().isNavigationRequest() && new URL(response.url()).pathname === path,
      ),
      page.keyboard.press('Enter'),
    ]);
    expect(response.status()).toBe(200);
    expect(response.headers()['content-type']).toMatch(/^image\//);
    await expect(page).toHaveURL(new URL(path, response.url()).href);
  }
}

test.describe('full-size gallery links', () => {
  test.use({ javaScriptEnabled: false });

  test('gallery image links open in the same tab with commandfor', async ({ page }) => {
    await checkFullSizeLinks(page, false);
  });
});

test.describe('a browser without commandfor', () => {
  // Let addStyleTag receive its load event. Hosting still blocks public page scripts via CSP.
  test.use({ javaScriptEnabled: true });

  test('gallery image links open in the same tab without commandfor', async ({ page }) => {
    await checkFullSizeLinks(page, true);
  });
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
