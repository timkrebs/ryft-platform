import { expect, test, type Page } from '@playwright/test';

// Screenshots of the morning stage for the pull request (web D33): a deliverable, not a guard, so CI skips it.
// Each file is named locale-size-step, for example en-desktop-050.jpg, de-phone-top.jpg and
// en-desktop-reduced-stage.jpg: viewport shots at p = 0, 25, 50, 75 and 100 %, the top of the page, the page's
// end, and the static stage with reduced motion. The Direction palette has no dark scheme, so there is one set.
test.skip(!!process.env.CI, 'A deliverable for the pull request, not a guard.');
test.skip(({ browserName }) => browserName !== 'chromium', 'Scroll timelines: Chromium.');
test.skip(({ isMobile }) => isMobile, 'Viewports are set explicitly.');

const sizes = {
  desktop: { width: 1440, height: 900 },
  phone: { width: 390, height: 844 },
} as const;
const steps = [0, 25, 50, 75, 100];
const pad = (n: number) => String(n).padStart(3, '0');

async function open(page: Page, path: string, size: keyof typeof sizes) {
  await page.setViewportSize(sizes[size]);
  await page.goto(path);
  await expect(page.locator('.dl-stage > picture img')).toHaveJSProperty('complete', true);
}

/** Jumps to a scroll position (html is smooth) and waits two frames. */
async function jump(page: Page, top: number | 'end') {
  await page.evaluate(async (y) => {
    window.scrollTo({ top: y === 'end' ? document.documentElement.scrollHeight : y, behavior: 'instant' });
    for (let i = 0; i < 2; i++) await new Promise((done) => requestAnimationFrame(done));
  }, top);
}

const runnerBox = (page: Page) =>
  page.evaluate(() => {
    const rect = document.querySelector('.dl-runner')!.getBoundingClientRect();
    return { top: rect.top + window.scrollY, height: rect.height, view: window.innerHeight };
  });

const shoot = (page: Page, path: string) => page.screenshot({ path, type: 'jpeg', quality: 82 });

for (const locale of ['en', 'de'] as const) {
  const path = locale === 'en' ? '/' : '/de';
  for (const size of Object.keys(sizes) as (keyof typeof sizes)[]) {
    test(`${locale} ${size}, motion on`, async ({ page }, info) => {
      await page.emulateMedia({ reducedMotion: 'no-preference' });
      await open(page, path, size);
      const shot = (name: string) => shoot(page, info.outputPath(`${locale}-${size}-${name}.jpg`));
      await jump(page, 0);
      await shot('top');
      const { top, view } = await runnerBox(page);
      // Capture the enlarged Sleep card before the morning enters.
      const rail = (await page.locator('.dl-rail').boundingBox())!;
      await jump(page, rail.y + (rail.height - view) * 0.68);
      await shot('entry');
      for (const step of steps) {
        await jump(page, top - (1 - step / 100) * view);
        await shot(pad(step));
      }
      await jump(page, 'end');
      await shot('end');
    });

    test(`${locale} ${size}, reduced motion`, async ({ page }, info) => {
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await open(page, path, size);
      const shot = (name: string) => shoot(page, info.outputPath(`${locale}-${size}-reduced-${name}.jpg`));
      const { top } = await runnerBox(page);
      await jump(page, top - 96);
      await shot('stage');
    });
  }
}
