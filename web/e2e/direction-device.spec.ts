import { expect, test, type Page } from '@playwright/test';

test.skip(({ isMobile }) => isMobile, 'Explicit viewport sizes.');

async function at(page: Page, progress: number) {
  return page.locator('.dl-rail').evaluate(async (rail, p) => {
    const bounds = rail.getBoundingClientRect();
    const top = bounds.top + scrollY + p * (bounds.height - innerHeight);
    window.scrollTo({ top, behavior: 'instant' });
    for (let i = 0; i < 3; i++) await new Promise((done) => requestAnimationFrame(done));
    const box = (selector: string) => {
      const el = document.querySelector(selector)!;
      const { x, y, width, height } = el.getBoundingClientRect();
      return { x, y, width, height, opacity: Number(getComputedStyle(el).opacity) };
    };
    return {
      phone: box('.dl-device img'),
      sheet: box('.dl-sheet'),
      card: box('.dl-card'),
      face: box('.dl-face'),
      callout: box('.dl-callout'),
      label: box('.dl-callout figcaption'),
      times: box('.dl-times'),
      balance: box('.dl-balance'),
      scrollWidth: document.documentElement.scrollWidth,
    };
  }, progress);
}

for (const [width, height, path] of [
  [320, 568, '/de'],
  [390, 844, '/'],
  [402, 800, '/de'],
  [760, 920, '/de'],
  [768, 1024, '/de'],
  [820, 1180, '/de'],
  [1024, 768, '/de'],
  [1440, 780, '/de'],
  [1440, 900, '/'],
] as const) {
  test(`one reversible Today phone at ${width} on ${path}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await page.goto(path);
    await expect(page.locator('.dl-pin')).toHaveCSS('position', 'sticky');
    await page.locator('.dl-device img').evaluate((image: HTMLImageElement) => image.decode());
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.timeline === document.timeline)
          .map((a) => a.finished),
      ),
    );
    const opening = (await page.locator('.dl-device img').boundingBox())!;
    if (width >= 760) expect(opening.x).toBeGreaterThan(width * 0.66);
    else expect(opening.y).toBeLessThan(658);
    const start = await at(page, 0);
    expect(start.phone.y).toBeGreaterThan(68);
    const middle = await at(page, 0.46);
    const peak = await at(page, 0.68);
    const { phone, card } = peak;
    expect(peak.scrollWidth).toBe(width);
    expect(phone.x + phone.width / 2).toBeCloseTo(width / 2, 0);
    expect(phone.y).toBeGreaterThan(68);
    expect(phone.y + phone.height).toBeLessThan(height);
    expect(phone.y).toBeCloseTo(middle.phone.y, 0);
    expect(peak.sheet.y - phone.y).toBeCloseTo(-phone.height * 0.111, 0);
    expect(start.sheet.y - start.phone.y).toBeCloseTo(0, 0);
    expect(card.width).toBeGreaterThan(phone.width * 1.18);
    expect(card.x).toBeGreaterThan(0);
    expect(card.x + card.width).toBeLessThan(width);
    expect(card.y + card.height / 2).toBeCloseTo(phone.y + phone.height / 2, 0);
    expect(card.opacity).toBe(1);
    expect(peak.callout.opacity).toBe(1);
    expect(peak.face.opacity).toBe(1);
    expect(peak.face.x).toBeCloseTo(card.x, 0);
    expect(Math.abs(peak.face.y - card.y)).toBeLessThan(1);
    expect(peak.face.width).toBeCloseTo(card.width, 0);
    if (width >= 760) {
      expect(peak.label.x + peak.label.width).toBeLessThan(card.x);
      expect(peak.times.x).toBeGreaterThan(card.x + card.width);
    } else {
      expect(peak.label.y).toBeGreaterThan(phone.y + phone.height);
    }
    const bar = page.locator('.dl-balance');
    const fill = await bar.evaluate((el) => parseFloat(getComputedStyle(el, '::before').width));
    expect(fill / peak.balance.width).toBeCloseTo(0.91, 2);
    const lines = await page
      .locator('.dl-times :is(dt,dd), .dl-face .dl-timeline span')
      .evaluateAll((nodes) =>
        nodes.map((el) => {
          const range = document.createRange();
          range.selectNodeContents(el);
          return range.getClientRects().length;
        }),
      );
    expect(lines).toEqual(Array(8).fill(1));
    const end = await at(page, 1);
    expect(end.face.opacity).toBe(0);
    expect(end.card.opacity).toBe(0);
    expect(end.sheet.y - end.phone.y).toBeCloseTo(0, 0);
    const back = await at(page, 0.68);
    expect(back.face.opacity).toBe(1);
    expect(back.card.width).toBeCloseTo(card.width, 0);
    expect(back.card.y).toBeCloseTo(card.y, 0);
  });
}

test('keyboard focus brings the faded time links back above the phone', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  await at(page, 0.68);
  const track = page.locator('.dl-track');
  await expect(track).toHaveCSS('opacity', '0');
  await page.keyboard.press('Tab');
  await at(page, 0.68);
  const morning = track.locator('a[href="#how"]');
  await morning.focus();
  await expect(track).toHaveCSS('opacity', '1');
  await expect(morning).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#how$/);
  await expect(page.locator('#how h2').first()).toBeInViewport();
  await expect(page.locator('.dl-time time').first()).toHaveCSS('opacity', '1');
  await expect(page.locator('.dl-sky')).toHaveCSS('opacity', '0');
  await expect(page.locator('.dl-ring-strain .dl-ring-arc')).toHaveCSS('stroke-dashoffset', '41px');
  await expect(page.locator('#scores legend')).toBeInViewport();
});

test('reduced motion, short screens and print leave no rail before morning', async ({ page }) => {
  await page.goto('/de');
  for (const [height, media, reducedMotion] of [
    [844, 'screen', 'reduce'],
    [480, 'screen', 'no-preference'],
    [844, 'print', 'no-preference'],
  ] as const) {
    await page.setViewportSize({ width: 390, height });
    await page.emulateMedia({ media, reducedMotion });
    await expect(page.locator('.dl-rail')).toHaveCSS('display', 'contents');
    await expect(page.locator('.dl-layers')).toBeHidden();
    await expect(page.locator('.dl-face')).toBeHidden();
    await expect(page.locator('.dl-callout')).toBeVisible();
    await expect(page.locator('.dl-callout')).toContainText('45 Minuten fehlen');
    const gap = await page.evaluate(
      () =>
        document.querySelector('#how')!.getBoundingClientRect().top -
        document.querySelector('.dl-callout')!.getBoundingClientRect().bottom,
    );
    expect(gap).toBeLessThan(90);
  }
});

test('the chapter links stay reachable when the runner is taller than a wide screen', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  for (const [width, height] of [
    [1920, 650],
    [1440, 780],
    [1536, 800],
    [1920, 900],
    [1920, 960],
    [2560, 1080],
  ] as const) {
    await page.setViewportSize({ width, height });
    await page.goto('/');
    const track = page.locator('.dl-track');
    if (height < 690) {
      await expect(page.locator('.dl-rail')).toHaveCSS('display', 'contents');
      await track.evaluate((el) => el.scrollIntoView({ block: 'nearest', behavior: 'instant' }));
    } else {
      await expect(page.locator('.dl-pin')).toHaveCSS('position', 'sticky');
    }
    await expect(track).toBeInViewport({ ratio: 1 });
    await expect(track).toHaveCSS('opacity', '1');
    for (const link of await track.locator('a').all()) await link.click({ trial: true, timeout: 2000 });
  }
});

test('missing close-up leaves the original screen and no floating shadow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  // At 1x the original uses 320px and the larger crop uses 640px.
  const failed = page.waitForEvent('requestfailed', (req) => req.url().includes('/studio/today-pro-640.'));
  await page.route('**/studio/today-pro-640.*', (route) => route.abort());
  await page.goto('/');
  await failed;
  const phone = page.locator('.dl-device img');
  await phone.evaluate((image: HTMLImageElement) => image.decode());
  await expect(page.locator('.dl-window')).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((a) => a.timeline === document.timeline)
        .map((a) => a.finished),
    ),
  );
  await at(page, 0.68);
  const closeUp = await phone.screenshot();
  await at(page, 0.99);
  expect((await phone.screenshot()).equals(closeUp)).toBe(true);
});
