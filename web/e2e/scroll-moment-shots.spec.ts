import { expect, test, type Page } from '@playwright/test';

// Screenshots of the morning stage for the pull request (web D33): a deliverable, not a guard, so CI skips it.
// Each file is named locale-size-scheme-step, for example en-desktop-light-045.png, de-phone-dark-end.png and
// en-desktop-reduced-stage.png. They are viewport shots, not full pages.
test.skip(!!process.env.CI, 'A deliverable for the pull request, not a guard.');
test.skip(({ browserName }) => browserName !== 'chromium', 'Scroll timelines: Chromium.');
test.skip(({ isMobile }) => isMobile, 'Viewports are set explicitly.');

const sizes = {
  desktop: { width: 1440, height: 900 },
  phone: { width: 390, height: 844 },
} as const;
const steps = [0, 15, 30, 45, 60, 80, 100];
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

for (const locale of ['en', 'de'] as const) {
  const path = locale === 'en' ? '/' : '/de';
  for (const size of Object.keys(sizes) as (keyof typeof sizes)[]) {
    for (const scheme of ['light', 'dark'] as const) {
      test(`${locale} ${size} ${scheme}, motion on`, async ({ page }, info) => {
        await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'no-preference' });
        await open(page, path, size);
        const shot = (name: string) =>
          page.screenshot({ path: info.outputPath(`${locale}-${size}-${scheme}-${name}.png`) });
        await jump(page, 0);
        await shot('top');
        const { top, height, view } = await runnerBox(page);
        for (const step of steps) {
          await jump(page, top + (step / 100) * (height - view));
          await shot(pad(step));
        }
        await jump(page, 'end');
        await shot('end');
      });
    }

    test(`${locale} ${size}, reduced motion`, async ({ page }, info) => {
      await page.emulateMedia({ colorScheme: 'light', reducedMotion: 'reduce' });
      await open(page, path, size);
      const shot = (name: string) =>
        page.screenshot({ path: info.outputPath(`${locale}-${size}-reduced-${name}.png`) });
      await jump(page, 0);
      await shot('top');
      const { top } = await runnerBox(page);
      await jump(page, top - 96);
      await shot('stage');
      await jump(page, 'end');
      await shot('end');
    });
  }
}
