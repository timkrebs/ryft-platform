import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false });

test('hero photos cycle in order and the pause control freezes both fades', async ({ page, isMobile }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const slides = page.locator('.cover-slide');
  await expect(slides).toHaveCount(2, { timeout: 1500 });
  const pause = page.getByRole('checkbox', { name: 'Pause cover slideshow' });
  await pause.focus();
  await page.keyboard.press('Space');
  await expect(pause).toBeChecked();
  const states = await slides.evaluateAll((elements) => {
    const animations = elements.flatMap((e) => e.getAnimations());
    const paused = animations.every((a) => a.playState === 'paused');
    const opacity = [0, 9000, 16000, 22000].map((time) => {
      for (const a of animations) a.currentTime = time;
      return elements.map((el) => Number(getComputedStyle(el).opacity));
    });
    return { paused, opacity };
  });
  expect(states).toEqual({
    paused: true,
    opacity: [
      [0, 0],
      [1, 0],
      [0, 1],
      [0, 0],
    ],
  });
  for (const [index, name] of ['swim', 'ride'].entries()) {
    await expect(slides.nth(index)).toHaveCSS(
      'background-image',
      new RegExp(name + '-' + (isMobile ? 'mobile' : 'wide')),
    );
  }
  await page.keyboard.press('Space');
  await expect(slides.first()).toHaveCSS('animation-play-state', 'running, running');
});

test('reduced motion presents the runner without loading rotating photographs', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const urls: string[] = [];
  page.on('request', (request) => urls.push(request.url()));
  await page.goto('/');
  await expect(page.getByRole('img', { name: /Runner on a curved/ })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'Pause cover slideshow' })).toHaveCount(0);
  expect(urls.filter((url) => /\/art\/(ride|swim)-/.test(url))).toEqual([]);
});
