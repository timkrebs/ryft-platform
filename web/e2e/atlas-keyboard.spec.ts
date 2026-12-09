import { expect, test, type Page } from '@playwright/test';

// macOS keyboard navigation is off by default, so Option+Tab moves through every control in Safari.
function tabKeyFor(browserName: string) {
  return browserName === 'webkit' && process.platform === 'darwin' ? 'Alt+Tab' : 'Tab';
}

async function openHome(page: Page, baseURL: string | undefined, browserName: string) {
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

async function tabToSkipLink(page: Page, tabKey: string) {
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
}

async function tabToExploreScores(page: Page, tabKey: string) {
  const preceding = page.getByRole('link', { name: 'Explore scores' });
  const links = await page.getByRole('link').count();
  for (let i = 0; i < links && !(await preceding.evaluate((a) => a === document.activeElement)); i++) {
    await page.keyboard.press(tabKey);
  }
  await expect(preceding).toBeFocused();
}

test.describe('with motion', () => {
  test.use({ javaScriptEnabled: false, reducedMotion: 'no-preference' });

  test('Tab enters the selected topic, arrows select and restore rotation, and Space pauses it', async ({
    baseURL,
    browserName,
    page,
  }) => {
    const tabKey = tabKeyFor(browserName);
    await openHome(page, baseURL, browserName);
    await tabToSkipLink(page, tabKey);
    await tabToExploreScores(page, tabKey);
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
});

test.describe('with reduced motion', () => {
  test.use({ javaScriptEnabled: false, reducedMotion: 'reduce' });

  test('Tab enters Sleep among exactly five topics, with no rotation or pause control', async ({
    baseURL,
    browserName,
    page,
  }) => {
    const tabKey = tabKeyFor(browserName);
    await openHome(page, baseURL, browserName);
    await tabToSkipLink(page, tabKey);
    await tabToExploreScores(page, tabKey);
    await page.keyboard.press(tabKey);
    const group = page.getByRole('radiogroup', { name: 'Choose a health topic' });
    await expect(group).toHaveCount(1);
    const sleep = group.getByRole('radio', { name: 'Sleep', exact: true });
    await expect(sleep).toBeFocused();
    await expect(sleep).toBeChecked();
    await expect(page.getByRole('radio', { name: 'Rotate through all topics' })).toHaveCount(0);
    await expect(page.getByRole('checkbox', { name: 'Pause topic rotation' })).toHaveCount(0);
    await expect(group.getByRole('radio')).toHaveCount(5);
    for (const name of ['Sleep', 'Recovery', 'Strain', 'Workouts', 'Nutrition']) {
      await expect(group.getByRole('radio', { name, exact: true })).toHaveCount(1);
    }
    await expect(page.locator('.atlas-caption:visible strong')).toHaveText(['Sleep']);
    await expect(page.locator('.atlas-caption').first()).toHaveCSS('animation-name', 'none');
    await page.keyboard.press('ArrowRight');
    await expect(group.getByRole('radio', { name: 'Recovery', exact: true })).toBeChecked();
    await expect(page.locator('.atlas-caption:visible strong')).toHaveText(['Recovery']);
    await page.keyboard.press('ArrowLeft');
    await expect(sleep).toBeChecked();
    await expect(page.locator('.atlas-caption:visible strong')).toHaveText(['Sleep']);
    await page.keyboard.press(tabKey);
    await expect(sleep).not.toBeFocused();
    expect(await page.evaluate(() => !!document.activeElement?.closest('.atlas-controls'))).toBe(false);
    await expect(page.locator('.pause-choice')).toBeHidden();
  });
});
