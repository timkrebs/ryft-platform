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

for (const viewport of [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
]) {
  // The score and app-view choices meet 44 by 44. The topic keys meet WCAG 2.2 AA's 24 by 24 (target size,
  // 2.5.8): 44 there needs a wider console than the approved layout has, an open owner decision.
  for (const [selector, min] of [
    ['.choice-list label', 44],
    ['.atlas-controls label', 24],
  ] as const) {
    test(`${selector} is at least ${min} by ${min} at ${viewport.width}px`, async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto('/');
      const controls = page.locator(selector);
      let measured = 0;
      for (let i = 0; i < (await controls.count()); i++) {
        const control = controls.nth(i);
        if (!(await control.isVisible())) continue;
        const box = await control.boundingBox();
        const name = (await control.getAttribute('title')) ?? (await control.innerText());
        expect(box, name).not.toBeNull();
        expect(box!.width, `${name} width`).toBeGreaterThanOrEqual(min);
        expect(box!.height, `${name} height`).toBeGreaterThanOrEqual(min);
        measured++;
      }
      expect(measured).toBeGreaterThan(0);
    });
  }
}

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
