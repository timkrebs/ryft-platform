import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

test.skip(({ isMobile }) => isMobile, 'Viewports are set explicitly.');
test.use({ reducedMotion: 'reduce' });

for (const path of ['/', '/de']) {
  for (const width of [320, 390, 768, 1024, 1440]) {
    test(path + ' at ' + width, async ({ page, context }, info) => {
      await page.setViewportSize({ width, height: width === 1024 ? 768 : 844 });
      const requests: string[] = [];
      page.on('request', (req) => requests.push(req.url()));
      const response = await page.goto(path);
      expect(response?.headers()['content-security-policy']).toContain("script-src 'none'");
      await expect(page.locator('script,form,iframe')).toHaveCount(0);
      await expect(page.locator('.dl-today,.dl-brief,.dl-recovery,.dl-target')).toHaveCount(0);
      const phone = page.locator('.dl-device img');
      await expect(phone).toHaveAttribute('src', '/studio/today-pro-640.webp');
      await expect(phone).toHaveAttribute('fetchpriority', 'low');
      await expect(phone).toHaveAttribute('width', '960');
      await expect(phone).toHaveAttribute('height', '1963');
      await phone.evaluate((el: HTMLImageElement) => el.decode());
      const box = await phone.boundingBox();
      if (!box) throw new Error('Missing Today picture');
      expect(Math.abs(box.height - (box.width * 2760) / 1350)).toBeLessThan(1);
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(width);
      if (width === 390) {
        expect(box.width).toBeGreaterThanOrEqual(268);
        expect(box.width).toBeLessThanOrEqual(305);
      }
      const hero = await page.locator('.dl-hero').boundingBox();
      expect(hero!.x).toBeCloseTo(0, 0);
      expect(hero!.width).toBeCloseTo(width, 0);
      expect(hero!.y).toBeCloseTo(0, 0);
      if (width >= 760) {
        expect(box.x).toBeGreaterThan(width * 0.66);
        expect(box.y + box.height).toBeLessThanOrEqual(hero!.height);
      }
      const track = page.locator('.dl-track');
      await expect(track.locator('a')).toHaveCount(4);
      const closing = await page.locator('#beta').boundingBox();
      expect(closing!.width).toBeCloseTo(width, 0);
      await expect(page.locator('.dl-detail')).toHaveCount(0);
      const caption = await page.locator('.dl-device figcaption').boundingBox();
      expect(caption!.y).toBeGreaterThanOrEqual(box.y + box.height - 1);
      await expect(page.locator('.dl-stage > picture img')).toHaveAttribute('fetchpriority', 'high');
      await expect(page.locator('.dl-stage > picture img')).toHaveJSProperty('complete', true);
      await expect(page.locator('main img[fetchpriority="high"]')).toHaveCount(1);
      expect(
        await page.locator('.dl-stage > picture img').evaluate((img: HTMLImageElement) => img.currentSrc),
      ).toContain(width < 760 ? '/studio/dawn-portrait-' : '/studio/dawn-');
      await page.keyboard.press('Tab');
      await expect(page.locator('.dx-skip')).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(page).toHaveURL(/#main$/);
      await page.locator('.dl-hero a[href="#scores"]').click();
      await expect(page).toHaveURL(/#scores$/);
      const radios = page.getByRole('radio');
      await expect(radios.first()).toBeChecked();
      await radios.first().focus();
      // WebKit stops at the last radio. Exercise both directions without relying on wraparound.
      for (const [key, i] of [
        ['ArrowRight', 1],
        ['ArrowRight', 2],
        ['ArrowLeft', 1],
        ['ArrowLeft', 0],
      ] as const) {
        await page.keyboard.press(key);
        await expect(radios.nth(i)).toBeFocused();
        await expect(radios.nth(i)).toBeChecked();
        await expect(page.locator('.dl-score-panel:visible')).toHaveCount(1);
        await expect(page.locator('.dl-score-panel').nth(i)).toBeVisible();
        await expect(page.locator('.dl-options input:focus-visible + label')).toHaveCSS(
          'outline-style',
          'solid',
        );
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      }
      for (const id of ['how', 'journal', 'workout', 'night']) {
        await track.locator('a[href="#' + id + '"]').click();
        await expect(page).toHaveURL(new RegExp('#' + id + '$'));
        await expect(page.locator('#' + id)).toBeInViewport();
      }
      const axis = await page.locator('.dl-scale').evaluate((el) => {
        const { left, width } = el.getBoundingClientRect();
        const band = el.querySelector('span')!.getBoundingClientRect();
        const dot = el.querySelector('i')!.getBoundingClientRect();
        return [band.left, dot.left + dot.width / 2, band.right].map((x) => ((x - left) * 21) / width);
      });
      [12.2, 12.4, 16.2].forEach((value, i) => expect(axis[i]).toBeCloseTo(value, 2));
      await expect(page.locator('.dl-days')).toHaveCount(2);
      for (const row of await page.locator('.dl-days').all()) {
        await expect(row.locator('i:visible')).toHaveCount(5);
      }
      const strength = await page.locator('.dl-training .dl-photo').boundingBox();
      expect(strength!.height).toBeGreaterThan(180);
      const formula = page.locator('.dl-science a');
      const lines = await formula.evaluate(
        (el) => el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight),
      );
      expect(lines).toBeLessThanOrEqual(2.1);
      await expect(formula.locator('svg')).toHaveCSS('width', '20px');
      const faq = page.locator('#privacy');
      await faq.locator('summary').click();
      await expect(faq.locator('a')).toBeVisible();
      await faq.locator('summary').click();
      await expect(faq.locator('a')).toBeHidden();
      for (const img of await page.locator('main img').all()) {
        await img.scrollIntoViewIfNeeded();
        await img.evaluate((el: HTMLImageElement) => el.decode());
      }
      expect(await context.cookies()).toEqual([]);
      expect(requests.filter((url) => new URL(url).origin !== new URL(page.url()).origin)).toEqual([]);
      expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
      const violations = (
        await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
          .analyze()
      ).violations;
      expect(
        violations
          .filter((v) => v.impact === 'serious' || v.impact === 'critical')
          .map((v) => [v.id, v.nodes.map((n) => n.target)]),
      ).toEqual([]);
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.screenshot({ path: info.outputPath('landing.png'), fullPage: true });
    });
  }
}

test.describe('mobile LCP image', () => {
  test.use({ viewport: { width: 412, height: 823 }, deviceScaleFactor: 1.75 });
  test('selects a single Today variant at Lighthouse density', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    const files = new Set<string>();
    page.on('request', (request) => {
      const file = new URL(request.url()).pathname;
      if (file.startsWith('/studio/today-pro-')) files.add(file);
    });
    await page.goto('/');
    await expect(page.locator('.dl-pin')).toHaveCSS('position', 'sticky');
    await expect(page.locator('.dl-sheet')).toHaveCSS('background-image', /today-pro-640\.avif/);
    expect([...files]).toEqual(['/studio/today-pro-640.avif']);
  });

  test('selects the intermediate runner at Lighthouse density', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('.dl-device img')).toHaveJSProperty(
      'currentSrc',
      new URL('/studio/today-pro-640.avif', page.url()).href,
    );
    await expect(page.locator('.dl-stage > picture img')).toHaveJSProperty(
      'currentSrc',
      new URL('/studio/dawn-portrait-800.avif', page.url()).href,
    );
  });
});

// Morning advances from viewport bottom to top in one continuous scroll. The arcs' final offsets are
// 100 minus Recovery 82 %, Sleep 91 % and Strain 12.4 of 21.
const stageSizes = [
  [1440, 900],
  [390, 844],
] as const;
const finalOffsets = [18, 9, 41];

async function openStage(page: Page, path: string, width: number, height: number) {
  await page.setViewportSize({ width, height });
  await page.goto(path);
  await expect(page.locator('.dl-runner')).toHaveCount(1);
}

const runnerBox = (page: Page) =>
  page.evaluate(() => {
    const rect = document.querySelector('.dl-runner')!.getBoundingClientRect();
    return { top: rect.top + window.scrollY, height: rect.height, view: window.innerHeight };
  });

/** Jump past smooth scrolling and wait two frames for scroll-linked styles. */
async function scrollToY(page: Page, y: number) {
  await page.evaluate(async (top) => {
    window.scrollTo({ top, behavior: 'instant' });
    for (let i = 0; i < 2; i++) await new Promise((done) => requestAnimationFrame(done));
  }, y);
}

async function scrollToStage(page: Page, p: number) {
  const { top, view } = await runnerBox(page);
  await scrollToY(page, top - (1 - p) * view);
}

/** The first Tab stops from the top of the page, as tag, link or id, and text. */
async function focusOrder(page: Page, path: string, reducedMotion: 'reduce' | 'no-preference') {
  await page.emulateMedia({ reducedMotion });
  await page.goto(path);
  const seen: string[] = [];
  for (let i = 0; i < 15; i++) {
    await page.keyboard.press('Tab');
    const stop = await page.evaluate(() => {
      const el = document.activeElement!;
      const text = el.textContent?.trim().slice(0, 24);
      return [el.tagName, el.getAttribute('href') ?? el.id, text].join('|');
    });
    seen.push(stop);
  }
  return seen;
}

const stageState = (page: Page) =>
  page.evaluate(() => {
    const morning = document.querySelector('.dl-morning')!;
    const opacity = (css: string) => +getComputedStyle(document.querySelector(css)!).opacity;
    const text = morning.querySelectorAll(
      'h2, :scope > p, .dl-ring-text span, .dl-ring-text b, .dl-rings > small, ' +
        '.dl-time > time, .dl-time > span:not(.dl-hours), .dl-hours > span',
    );
    const ink = [...text].map((el) => {
      let alpha = +getComputedStyle(el).opacity;
      for (let parent = el.parentElement; parent; parent = parent.parentElement) {
        alpha *= +getComputedStyle(parent).opacity;
        if (parent === morning) break;
      }
      const { top, bottom } = el.getBoundingClientRect();
      return {
        tag: el.localName,
        label: el.textContent,
        rgb: getComputedStyle(el).color.match(/\d+/g)!.map(Number),
        opacity: alpha,
        inView: top >= 0 && bottom > top && bottom <= window.innerHeight,
      };
    });
    const offset = (arc: Element) => parseFloat(getComputedStyle(arc).strokeDashoffset);
    return {
      arcs: [...document.querySelectorAll('.dl-ring-arc')].map(offset),
      sky: opacity('.dl-sky'),
      hours: Math.max(
        ...[...document.querySelectorAll('.dl-hours > span')].map((s) => +getComputedStyle(s).opacity),
      ),
      heading: opacity('.dl-morning h2'),
      ink,
      top: morning.getBoundingClientRect().top,
    };
  });

// WCAG relative luminance from sRGB channels in the range 0–255.
function luminance(rgb: number[]) {
  const [r, g, b] = rgb.map((channel) => {
    const c = channel / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

test.describe('the morning stage with scroll-driven motion', () => {
  test.use({ reducedMotion: 'no-preference' });
  test.skip(({ browserName }) => browserName !== 'chromium', 'Scroll timelines: Chromium.');

  for (const path of ['/', '/de']) {
    for (const [width, height] of stageSizes) {
      const where = `${path} at ${width}x${height}`;

      test(`hands off to the score selector in normal flow ${where}`, async ({ page }) => {
        await openStage(page, path, width, height);
        await page.evaluate(() => document.fonts.ready);
        const box = await runnerBox(page);
        expect(box.height).toBeLessThan(box.view);
        const scores = (await page.locator('#scores').boundingBox())!;
        expect(scores.y).toBeLessThanOrEqual((width >= 760 ? 2.45 : 3.05) * height);
        expect(scores.y - box.top - box.height).toBeLessThanOrEqual(49);
        for (const p of [0.2, 0.5, 0.8, 0.5, 0.2]) {
          await scrollToStage(page, p);
          expect(Math.abs((await stageState(page)).top - (1 - p) * height)).toBeLessThan(1);
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
        await scrollToY(page, 0);
        const filters = await page
          .locator('.dx-nav')
          .evaluate((nav) => [
            getComputedStyle(nav).backdropFilter,
            getComputedStyle(nav, '::before').backdropFilter,
          ]);
        expect(filters[width >= 960 ? 0 : 1]).not.toBe('none');
      });

      test(`draws the rings in order and lifts the night ${where}`, async ({ page }) => {
        await openStage(page, path, width, height);
        await scrollToStage(page, 0);
        const start = await stageState(page);
        for (const offset of start.arcs) expect(offset).toBeCloseTo(100, 0);
        expect(start.sky).toBeCloseTo(1, 1);
        const rings = (await page.locator('.dl-rings').boundingBox())!;
        const halfway = (await page.evaluate(() => scrollY)) + rings.y + rings.height * 0.52 - height;
        await scrollToY(page, halfway);
        const middle = await stageState(page);
        expect(middle.arcs[0]).toBeCloseTo(finalOffsets[0]!, 0);
        for (const i of [1, 2]) {
          expect(middle.arcs[i]).toBeGreaterThan(finalOffsets[i]!);
          expect(middle.arcs[i]).toBeLessThan(100);
        }
        const drawn = (i: number) => (100 - middle.arcs[i]!) / (100 - finalOffsets[i]!);
        expect(drawn(1)).toBeGreaterThan(drawn(2));
        await scrollToStage(page, 1);
        const end = await stageState(page);
        end.arcs.forEach((offset, i) => expect(offset).toBeCloseTo(finalOffsets[i]!, 0));
        expect(end.sky).toBeCloseTo(0, 1);
        expect(end.heading).toBeCloseTo(1, 1);
        expect(Math.abs(end.top)).toBeLessThan(1);
        await scrollToY(page, halfway);
        expect((await stageState(page)).arcs).toEqual(middle.arcs);
        await scrollToStage(page, 0);
        expect((await stageState(page)).sky).toBeCloseTo(1, 1);
      });

      test(`keeps the stage text legible as the sky fades ${where}`, async ({ page }) => {
        await openStage(page, path, width, height);
        const carbon = [21, 21, 21];
        const cloud = [242, 242, 244];
        for (let step = 0; step <= 40; step++) {
          const p = step / 40;
          await scrollToStage(page, p);
          const { ink, hours, sky } = await stageState(page);
          if (step >= 24) {
            for (const tag of ['h2', 'p']) {
              const copy = ink.find((el) => el.tag === tag);
              expect(copy, tag).toMatchObject({ opacity: 1, inView: true });
            }
          }
          // The glow only appears behind dark ink, where it increases contrast.
          const bg = luminance(carbon.map((c, i) => sky * c + (1 - sky) * cloud[i]!));
          for (const { label, rgb, opacity } of ink) {
            if (opacity < 0.5) continue;
            const fg = luminance(rgb);
            const contrast = (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
            expect(contrast, `${label} at p = ${p}`).toBeGreaterThanOrEqual(4.5);
          }
          if (hours > 0.5) expect(sky, `p = ${p}`).toBeGreaterThan(0.6);
        }
      });
    }
  }

  test('keeps the tab order and adds nothing focusable to the stage', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    for (const path of ['/', '/de']) {
      const withMotion = await focusOrder(page, path, 'no-preference');
      await expect(page.locator('.dl-runner :is(a, button, input, select, summary, [tabindex])')).toHaveCount(
        0,
      );
      expect(await focusOrder(page, path, 'reduce')).toEqual(withMotion);
    }
  });
});

test.describe('the morning stage without scroll-driven motion', () => {
  for (const path of ['/', '/de']) {
    for (const [width, height] of stageSizes) {
      test(`is the static final state ${path} at ${width}x${height}`, async ({ page }) => {
        await openStage(page, path, width, height);
        const box = await runnerBox(page);
        const morning = (await page.locator('.dl-morning').boundingBox())!;
        expect(box.height).toBeLessThanOrEqual(morning.height + 1);
        await expect(page.locator('.dl-morning')).toHaveCSS('position', 'static');
        const state = await stageState(page);
        state.arcs.forEach((offset, i) => expect(offset).toBeCloseTo(finalOffsets[i]!, 0));
        expect(state.heading).toBe(1);
        for (const hidden of ['.dl-sky', '.dl-glow', '.dl-hours'])
          await expect(page.locator(hidden)).toBeHidden();
        await expect(page.locator('.dl-ring-text').first()).toBeVisible();
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      });
    }
  }
});
