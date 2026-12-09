import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false, reducedMotion: 'reduce' });

test('all five health topics can be selected without a script', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Read the shape of your day.' })).toBeVisible();
  for (const topic of ['Sleep', 'Recovery', 'Strain', 'Workouts', 'Nutrition']) {
    await page
      .locator('.topic-key')
      .filter({ has: page.getByRole('radio', { name: topic, exact: true }) })
      .click();
    await expect(
      page.locator('.atlas-controls').getByRole('radio', { name: topic, exact: true }),
    ).toBeChecked();
    await expect(page.locator('.atlas-caption:visible strong')).toHaveText(topic);
  }
  await page.locator('.atlas-controls').getByRole('radio', { name: 'Sleep', exact: true }).first().focus();
  await page.keyboard.press('ArrowRight');
  await expect(
    page.locator('.atlas-controls').getByRole('radio', { name: 'Recovery', exact: true }).first(),
  ).toBeChecked();
});

test('rotation can resume after pausing and choosing a topic', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const scene = page.locator('.atlas-caption').first();
  await expect(scene).toHaveCSS('animation-name', 'topic-window');
  await page.locator('.pause-choice').click();
  await expect(scene).toHaveCSS('animation-play-state', 'paused');
  await page.locator('.topic-key.theme-strain').click();
  await expect(page.locator('.atlas-caption:visible strong')).toHaveText('Strain');
  await page.locator('.auto-choice').click();
  await expect(scene).toHaveCSS('animation-name', 'topic-window');
  await expect(scene).toHaveCSS('animation-play-state', 'running');
});
