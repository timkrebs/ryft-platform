import { expect, type Page } from '@playwright/test';

export async function openHome(page: Page, baseURL: string | undefined, browserName: string) {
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
}
