import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

const PATH = '/preview';
// Keep in sync with the elements animated by direction-motion.css, including the SVG shapes.
const LOAD_AND_PARALLAX = [
  '.dx-nav-wrap',
  '.dl-display .dl-word',
  '.dl-hero-text > .dx-pill',
  '.dl-hero-lead',
  '.dl-hero-actions',
  '.dl-facts',
  '.dl-stage .dl-shot',
  '.dl-glow',
];
const ENTRANCES = [
  '.dl-h2 .dl-word',
  '.dl-h2-dark .dl-word',
  '.dl-cta .dl-word',
  '.dl-head .dx-pill',
  '.dl-head .dx-lead',
  '.dl-note',
  '.dl-science-text > .dx-pill',
  '.dl-science-lead',
  '.dl-science-note',
  '.dl-beta-text > .dx-pill',
  '.dl-beta-lead',
  '.dl-score',
  '.dl-ring',
  '.dl-score-value',
  '.dl-train',
  '.dl-feature',
  '.dl-bar-fill',
  '.dl-trend-reveal',
  '.dl-trend-area',
  '.dl-step',
  '.dl-step .dx-tile',
  '.dl-science',
  '.dl-faq-item',
  '.dl-beta',
  '.dl-beta-art .dl-phone',
  '.dx-footer',
];
const scroll = (page: Page, top: number) =>
  page.evaluate(async (y) => {
    window.scrollTo({ top: y, behavior: 'instant' });
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }, top);

const readRest = (elements: Element[], strict: boolean) =>
  elements.flatMap((element) => {
    // Skip elements without a layout box, such as the hidden Sleep phone.
    if (element.getClientRects().length === 0) return [];
    const css = getComputedStyle(element);
    const identity = css.transform === 'none' || (!strict && new DOMMatrixReadOnly(css.transform).isIdentity);
    const isNeutral = (value: string, neutral: string) => value === 'none' || (!strict && value === neutral);
    const atRest =
      css.opacity === '1' &&
      identity &&
      isNeutral(css.translate, '0px') &&
      isNeutral(css.scale, '1') &&
      isNeutral(css.rotate, '0deg') &&
      (!strict || css.animationName === 'none');
    return [
      atRest
        ? null
        : `${element.getAttribute('class')}: ${[
            css.opacity,
            css.transform,
            css.translate,
            css.scale,
            css.rotate,
            css.animationName,
          ].join(' / ')}`,
    ];
  });

async function expectStill(page: Page) {
  const targets = page.locator(['.dl-main > section', ...LOAD_AND_PARALLAX, ...ENTRANCES].join(', '));
  const bottom = await page.evaluate(() => document.documentElement.scrollHeight - innerHeight);
  const step = await page.evaluate(() => Math.floor(innerHeight / 2));
  for (let y = 0; y <= bottom + step; y += step) {
    await scroll(page, y);
    const styles = await targets.evaluateAll(readRest, true);
    expect(styles.length).toBeGreaterThan(50);
    expect(styles.filter(Boolean), `scroll position ${y}`).toEqual([]);
  }
}

async function requireScrollTimelines(page: Page) {
  test.skip(
    !(await page.evaluate(() => CSS.supports('animation-timeline', 'view()'))),
    'No view timeline support',
  );
}

test.skip(({ isMobile }) => isMobile, 'the viewports are set here');

for (const viewport of [
  { width: 390, height: 844 },
  { width: 768, height: 1024 },
  { width: 1024, height: 768 },
  { width: 1440, height: 900 },
]) {
  test.describe(`/preview motion at ${viewport.width}`, () => {
    test.use({ viewport, reducedMotion: 'no-preference' });

    test('reduced motion shows the complete landing page at rest', async ({ page }) => {
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await page.goto(PATH);
      await expectStill(page);
      await expect(
        page.getByRole('heading', { level: 1, name: 'Your whole health.', exact: true }),
      ).toBeVisible();
    });

    test('the complete landing page is still without scroll timelines', async ({ page }) => {
      let rewrites = 0;
      const supportsView =
        /@supports\s*\(\s*animation-timeline\s*:\s*view\(\)\s*\)(?:\s*and\s*\((?:[^()]|\([^()]*\))*\))*/gi;
      await page.route('**/*.css', async (route) => {
        const response = await route.fetch();
        const body = (await response.text()).replace(supportsView, () => {
          rewrites += 1;
          return '@supports (not-a-real-property: 1)';
        });
        await route.fulfill({ response, body });
      });
      await page.goto(PATH);
      expect(rewrites).toBeGreaterThan(0);
      await expectStill(page);
    });

    test('entrances reach rest, including the beta and footer, with zero layout shift', async ({ page }) => {
      await page.addInitScript(() => {
        const shifts: number[] = [];
        Object.defineProperty(window, 'directionLayoutShifts', { value: shifts });
        new PerformanceObserver((list) => {
          for (const entry of list.getEntries() as (PerformanceEntry & {
            value: number;
            hadRecentInput: boolean;
          })[]) {
            if (!entry.hadRecentInput) shifts.push(entry.value);
          }
        }).observe({ type: 'layout-shift', buffered: true });
      });
      await page.goto(PATH);
      await requireScrollTimelines(page);
      expect(await page.evaluate(() => PerformanceObserver.supportedEntryTypes)).toContain('layout-shift');

      // Root parallax intentionally holds its endpoint. Check load entrances at the top and travel separately.
      const hero = page.locator(LOAD_AND_PARALLAX.join(', '));
      await expect.poll(async () => (await hero.evaluateAll(readRest, false)).filter(Boolean)).toEqual([]);
      await scroll(page, 820);
      const shots = await page
        .locator('.dl-stage .dl-shot')
        .evaluateAll((images) =>
          images
            .filter((image) => image.getClientRects().length > 0)
            .map((image) => new DOMMatrixReadOnly(getComputedStyle(image).transform).m42),
        );
      const todayTravel = viewport.width < 960 ? -70 : -170;
      expect(shots).toEqual(viewport.width < 1180 ? [todayTravel] : [todayTravel, -120]);
      const glow = await page
        .locator('.dl-glow')
        .evaluate((element) => new DOMMatrixReadOnly(getComputedStyle(element).transform).m42);
      expect(glow).toBe(viewport.width < 960 ? 90 : 160);

      // The row really advances on vertical page scroll, including inside the mobile horizontal scroller.
      const row = page.locator('.dl-scores-scroll');
      const firstCard = page.locator('.dl-score').first();
      const scoreTop = await (viewport.width === 390 ? row : firstCard).evaluate(
        (element) => element.getBoundingClientRect().top + scrollY,
      );
      await scroll(page, scoreTop - viewport.height + 130);
      const opacity = Number(await firstCard.evaluate((element) => getComputedStyle(element).opacity));
      expect(opacity).toBeGreaterThan(0);
      expect(opacity).toBeLessThan(1);

      const entries = page.locator(ENTRANCES.join(', '));
      const count = await entries.count();
      expect(count).toBeGreaterThan(40);
      for (let index = 0; index < count; index += 1) {
        const entry = entries.nth(index);
        const top = await entry.evaluate((element) => {
          // The mask follows the chart's timeline and has no independent visible position.
          const subject = element.closest('.dl-trend') ?? element;
          return subject.getBoundingClientRect().top + scrollY - innerHeight / 3;
        });
        await scroll(page, top);
        expect((await entry.evaluateAll(readRest, false)).filter(Boolean)).toEqual([]);
      }

      const bottom = await page.evaluate(() => document.documentElement.scrollHeight - innerHeight);
      const step = 100;
      for (let y = 0; y < bottom + step; y += step) {
        const top = Math.min(y, bottom);
        await scroll(page, top);
        const overflow = await page.evaluate(() => {
          const { scrollWidth, clientWidth } = document.documentElement;
          return scrollWidth - clientWidth;
        });
        expect(overflow, `horizontal overflow at scroll position ${top}`).toBeLessThanOrEqual(0);
      }

      expect(
        await page
          .locator('#beta, .dl-beta, .dl-beta-art .dl-phone, .dx-footer')
          .evaluateAll(readRest, false),
      ).toEqual([null, null, null, null]);
      expect((await entries.evaluateAll(readRest, false)).filter(Boolean)).toEqual([]);
      const shifts = await page.evaluate(
        () => (window as Window & { directionLayoutShifts?: number[] }).directionLayoutShifts,
      );
      expect(shifts).toEqual([]);

      const axe = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
      const serious = axe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
      expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([]);
    });

    test('keyboard focus reveals score, FAQ and beta cards before their entrances', async ({ page }) => {
      await page.goto(PATH);
      await requireScrollTimelines(page);
      await page.keyboard.press('Tab');
      for (const [cardSelector, controlSelector] of [
        ['.dl-score', '.dl-score-link'],
        ['.dl-faq-item', 'summary'],
        ['.dl-beta', 'a'],
      ] as const) {
        const card = page.locator(cardSelector).first();
        await expect(card).toHaveCSS('opacity', '0');
        const control = card.locator(controlSelector);
        await control.evaluate((element) => element.focus({ preventScroll: true }));
        await expect(control).toBeFocused();
        expect(await page.evaluate(() => scrollY)).toBe(0);
        expect(await card.evaluateAll(readRest, true)).toEqual([null]);
      }
    });

    if (viewport.width === 390 || viewport.width === 1440) {
      test('the complete trend at rest shows the same picture as reduced motion', async ({
        page,
        context,
      }) => {
        await page.goto(PATH);
        await requireScrollTimelines(page);
        await page.evaluate(async () => {
          await document.fonts.ready;
        });
        const trend = page.locator('.dl-trend');
        const top = await trend.evaluate(
          (element) => element.getBoundingClientRect().top + scrollY - innerHeight / 3,
        );
        await scroll(page, top);
        const { stroke, atRest, clearance } = await trend.evaluate((svg) => {
          if (!(svg instanceof SVGSVGElement)) throw new Error('Trend SVG is missing');
          const line = svg.querySelector<SVGPolylineElement>('.dl-trend-line');
          const reveal = svg.querySelector<SVGRectElement>('.dl-trend-reveal');
          if (!line || !reveal) throw new Error('Trend line or reveal mask is missing');
          const screen = svg.getScreenCTM();
          if (!screen) throw new Error('Trend SVG has no screen transform');

          const { stroke, strokeWidth } = getComputedStyle(line);
          const { transform } = getComputedStyle(reveal);
          // Both boxes use SVG user units. The non-scaling stroke is measured in screen pixels.
          const halfStroke = Number.parseFloat(strokeWidth) / 2;
          const paddingX = halfStroke / screen.a;
          const paddingY = halfStroke / screen.d;
          const lineBox = line.getBBox();
          const maskBox = reveal.getBBox();
          return {
            stroke,
            atRest: transform === 'none' || new DOMMatrixReadOnly(transform).isIdentity,
            clearance: {
              left: lineBox.x - paddingX - maskBox.x,
              right: maskBox.x + maskBox.width - (lineBox.x + lineBox.width + paddingX),
              top: lineBox.y - paddingY - maskBox.y,
              bottom: maskBox.y + maskBox.height - (lineBox.y + lineBox.height + paddingY),
            },
          };
        });
        expect(atRest, 'the reveal mask has an identity transform at rest').toBe(true);
        for (const [edge, gap] of Object.entries(clearance)) {
          expect(gap, `the mask contains the stroke at the ${edge} edge`).toBeGreaterThanOrEqual(0);
        }
        const animated = await trend.screenshot({ caret: 'hide' });

        const reducedPage = await context.newPage();
        await reducedPage.emulateMedia({ reducedMotion: 'reduce' });
        await reducedPage.goto(PATH);
        await reducedPage.evaluate(async () => {
          await document.fonts.ready;
        });
        await scroll(reducedPage, top);
        const reduced = await reducedPage.locator('.dl-trend').screenshot({ caret: 'hide' });
        await reducedPage.close();

        // Decode on a blank page because /preview's CSP blocks data: images.
        const comparisonPage = await context.newPage();
        const comparison = await comparisonPage.evaluate(
          async ({ animatedPng, reducedPng, stroke }) => {
            async function decode(png: string) {
              const image = new Image();
              image.src = `data:image/png;base64,${png}`;
              await image.decode();
              const { naturalWidth: width, naturalHeight: height } = image;
              const canvas = new OffscreenCanvas(width, height).getContext('2d');
              if (!canvas) throw new Error('Canvas 2D context is unavailable');
              canvas.drawImage(image, 0, 0);
              return canvas.getImageData(0, 0, width, height);
            }

            const [animated, reduced] = await Promise.all([decode(animatedPng), decode(reducedPng)]);
            const { width, height } = animated;
            if (width !== reduced.width || height !== reduced.height) {
              throw new Error(
                `Trend screenshot sizes differ (${width}×${height} vs. ${reduced.width}×${reduced.height})`,
              );
            }

            let differentPixels = 0;
            for (let offset = 0; offset < animated.data.length; offset += 4) {
              for (let channel = offset; channel < offset + 4; channel += 1) {
                if (Math.abs(animated.data[channel] - reduced.data[channel]) > 64) {
                  differentPixels += 1;
                  break;
                }
              }
            }

            const swatch = new OffscreenCanvas(1, 1).getContext('2d');
            if (!swatch) throw new Error('Canvas 2D context is unavailable');
            swatch.fillStyle = stroke;
            swatch.fillRect(0, 0, 1, 1);
            const strokeColor = swatch.getImageData(0, 0, 1, 1).data;

            function hasStrokeAtRight({ data }: ImageData) {
              for (let y = 0; y < height; y += 1) {
                for (let x = Math.floor(width * 0.92); x < width; x += 1) {
                  const offset = (y * width + x) * 4;
                  // A close match to the stroke excludes the faint area fill and the card ground.
                  if (strokeColor.every((value, channel) => Math.abs(value - data[offset + channel]) <= 32)) {
                    return true;
                  }
                }
              }
              return false;
            }

            return {
              differentFraction: differentPixels / (width * height),
              animatedReachesRight: hasStrokeAtRight(animated),
              reducedReachesRight: hasStrokeAtRight(reduced),
            };
          },
          { animatedPng: animated.toString('base64'), reducedPng: reduced.toString('base64'), stroke },
        );
        // A line cut halfway changes about 2% of the box at 1440px. Allow under 0.5% for antialiasing.
        expect(comparison.differentFraction).toBeLessThan(0.005);
        expect(comparison.animatedReachesRight, 'the animated stroke reaches the right edge').toBe(true);
        expect(comparison.reducedReachesRight, 'the reduced-motion stroke reaches the right edge').toBe(true);
      });
    }

    if (viewport.width === 1440) {
      test('tabbing through the navigation and hero keeps their load entrances at rest', async ({ page }) => {
        await page.goto(PATH);
        await requireScrollTimelines(page);
        const animated = page.locator('.dl-page > .dx-nav-wrap, .dl-hero-actions');
        const styles = () =>
          animated.evaluateAll((elements) =>
            elements.map((element) => {
              const { opacity, translate } = getComputedStyle(element);
              return { opacity, translate };
            }),
          );
        const rest = [
          { opacity: '1', translate: 'none' },
          { opacity: '1', translate: 'none' },
        ];
        const hero = page.locator(LOAD_AND_PARALLAX.join(', '));
        await expect.poll(async () => (await hero.evaluateAll(readRest, false)).filter(Boolean)).toEqual([]);

        const stops = page.locator('.dx-skip, .dx-nav a, .dl-hero-actions a, .dl-scores-scroll');
        await expect(stops).toHaveCount(9);
        for (const stop of await stops.all()) {
          await page.keyboard.press('Tab');
          expect(await styles()).toEqual(rest);
          await expect(stop).toBeFocused();
          await page.waitForTimeout(100);
          expect(await styles()).toEqual(rest);
        }
      });
    }
  });
}
