import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false, reducedMotion: 'no-preference' });

test('Tab enters the selected topic, arrows select and restore rotation, and Space pauses it', async ({
  baseURL,
  browserName,
  page,
}) => {
  // macOS keyboard navigation is off by default, so Option+Tab moves through every control in Safari.
  const tabKey = browserName === 'webkit' && process.platform === 'darwin' ? 'Alt+Tab' : 'Tab';
  const emulator = new URL('/', baseURL);
  if (
    browserName === 'webkit' &&
    emulator.protocol === 'http:' &&
    ['localhost', '127.0.0.1', '[::1]'].includes(emulator.hostname)
  ) {
    // WebKit applies upgrade-insecure-requests to localhost.
    // The Hosting emulator serves HTTP only, so fetch its upgraded requests over HTTP.
    await page.route(`https://${emulator.host}/**`, async (route) => {
      const url = route
        .request()
        .url()
        .replace(/^https:/, 'http:');
      await route.fulfill({ response: await route.fetch({ url }) });
    });
  }
  await page.goto('/');
  await expect(page.locator('.skip')).toHaveCSS('position', 'absolute');
  await expect(page.locator('.atlas-caption:visible')).toHaveCount(1);
  await test.step('the first keyboard stop puts the skip link above the header', async () => {
    await page.keyboard.press(tabKey);
    const skip = page.getByRole('link', { name: 'Skip to content' });
    await expect(skip).toBeFocused();
    expect(
      await skip.evaluate((link) => {
        const { x, y, width, height } = link.getBoundingClientRect();
        return link.contains(document.elementFromPoint(x + width / 2, y + height / 2));
      }),
    ).toBe(true);
  });

  const preceding = page.getByRole('link', { name: 'Explore scores' });
  const links = await page.getByRole('link').count();
  for (let i = 0; i < links && !(await preceding.evaluate((a) => a === document.activeElement)); i++) {
    await page.keyboard.press(tabKey);
  }
  await expect(preceding).toBeFocused();
  await page.keyboard.press(tabKey);
  const rotate = page.getByRole('radio', { name: 'Rotate through all topics' });
  await expect(rotate).toHaveAttribute('name', 'atlas-topic');
  await expect(rotate).toBeChecked();
  await expect(rotate).toBeVisible();
  await expect(rotate).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(
    page.locator('.atlas-controls').getByRole('radio', { name: 'Sleep', exact: true }),
  ).toBeChecked();
  await expect(page.locator('.atlas-caption:visible strong')).toHaveText(['Sleep']);
  await page.keyboard.press('ArrowRight');
  await expect(page.locator('.atlas-caption:visible strong')).toHaveText(['Recovery']);
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('ArrowLeft');
  await expect(rotate).toBeChecked();
  const caption = page.locator('.atlas-caption').first();
  await expect(caption).toHaveCSS('animation-name', 'topic-window');
  await expect(caption).toHaveCSS('animation-play-state', 'running');
  await page.keyboard.press(tabKey);
  const pause = page.getByRole('checkbox', { name: 'Pause topic rotation' });
  await expect(pause).toBeFocused();
  await page.keyboard.press('Space');
  await expect(pause).toBeChecked();
  await expect(caption).toHaveCSS('animation-play-state', 'paused');
});
